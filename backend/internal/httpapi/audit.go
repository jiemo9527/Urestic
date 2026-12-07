package httpapi

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/applog"
)

const (
	auditPath      = "/api/v1/settings/logs"
	auditErrorCode = "audit_error_code"
	auditTargetID  = "audit_target_id"
	auditTarget    = "audit_target_name"
)

// Use registered route patterns, never raw paths, queries, headers or errors.
func accessLog(p gin.LogFormatterParams) string {
	return fmt.Sprintf("[GIN] %s | %3d | %13v | %s | %s %q\n", p.TimeStamp.Format(time.RFC3339), p.StatusCode, p.Latency, p.Keys["client_ip"], p.Method, p.Keys["audit_route"])
}

func recoverRequest(c *gin.Context, _ any) {
	// The recovered value and Gin's request dump may contain credentials.
	log.Printf("http handler panicked: route=%q", c.FullPath())
	fail(c, http.StatusInternalServerError, "INTERNAL_PANIC", "服务处理请求时发生异常。")
	c.Abort()
}

type auditedRoute struct{ category, action string }

var auditedRoutes = map[string]auditedRoute{
	"POST /auth/login":                    {"security", "login"},
	"POST /settings/password":             {"security", "change_password"},
	"GET /repositories":                   {"repository", "list_repositories"},
	"POST /repositories":                  {"repository", "create_repository"},
	"PUT /repositories/:id":               {"repository", "update_repository"},
	"DELETE /repositories/:id":            {"repository", "delete_repository"},
	"POST /storages":                      {"storage", "create_storage"},
	"PUT /storages/:id":                   {"storage", "update_storage"},
	"DELETE /storages/:id":                {"storage", "delete_storage"},
	"GET /snapshots":                      {"repository", "query_snapshots"},
	"GET /insights":                       {"repository", "query_insights"},
	"POST /snapshots/delete":              {"snapshot", "delete_snapshots"},
	"DELETE /snapshots/:id":               {"snapshot", "delete_snapshots"},
	"POST /scripts/generate":              {"script", "generate_script"},
	"POST /scripts":                       {"script", "generate_script"},
	"PUT /scripts/:id":                    {"script", "regenerate_script"},
	"PUT /scripts/:id/file":               {"script", "edit_script_file"},
	"DELETE /scripts/:id":                 {"script", "delete_script"},
	"DELETE /scripts":                     {"script", "clear_scripts"},
	"POST /scripts/migrate":               {"script", "migrate_browser_scripts"},
	"GET /notifications":                  {"notification", "list_notifications"},
	"POST /notifications":                 {"notification", "create_notification"},
	"PUT /notifications/:id":              {"notification", "update_notification"},
	"DELETE /notifications/:id":           {"notification", "delete_notification"},
	"POST /notifications/:id/test":        {"notification", "test_notification"},
	"POST /settings/export":               {"settings", "export_config"},
	"POST /settings/import":               {"settings", "import_config"},
	"GET /settings/default-variables":     {"settings", "read_default_variables"},
	"PUT /settings/default-variables":     {"settings", "update_default_variables"},
	"PUT /settings/stale-hours":           {"settings", "update_stale_hours"},
	"POST /settings/rclone/update":        {"settings", "rclone_update"},
	"POST /settings/rclone/import-config": {"settings", "rclone_import_config"},
	"GET /settings/rclone/remotes":        {"settings", "list_rclone_remotes"},
}

func (s server) auditFailures(c *gin.Context) {
	c.Set("audit_route", c.FullPath())
	c.Set("client_ip", clientIP(c))
	c.Next()
	status := c.Writer.Status()
	code := c.GetString(auditErrorCode)
	if (status < 400 && code != "INTERNAL_PANIC") || code == "UNAUTHENTICATED" || c.FullPath() == auditPath {
		return
	}
	if code == "INTERNAL_PANIC" {
		status = http.StatusInternalServerError
	}
	route, tracked := auditedRoutes[c.Request.Method+" "+strings.TrimPrefix(c.FullPath(), "/api/v1")]
	if !tracked {
		if status < 500 {
			return
		}
		route = auditedRoute{"system", "http_error"}
	}
	if code == "" {
		code = "HTTP_ERROR"
	}
	fields := []string{"code", code, "http_status", strconv.Itoa(status)}
	if id := c.GetString(auditTargetID); id != "" {
		fields = append(fields, "id", id, "name", c.GetString(auditTarget))
	}
	s.recordRequest(c, route.category, route.action, "failed", fields...)
}

// recordRequest audits an event triggered by a web request, storing the
// resolved visitor address in its own column.
func (s server) recordRequest(c *gin.Context, category, action, status string, fields ...string) {
	s.audit.RecordFrom(clientIP(c), category, action, status, fields...)
}

func setAuditTarget(c *gin.Context, id, name string) {
	c.Set(auditTargetID, id)
	c.Set(auditTarget, name)
}

func (s server) listLogs(c *gin.Context) {
	if !s.auth.Enabled() {
		fail(c, http.StatusForbidden, "AUDIT_REQUIRES_AUTH", "启用管理员认证后才能查看操作日志。")
		return
	}
	filter := applog.Filter{Query: c.Query("query"), Category: c.Query("category"), Status: c.Query("status")}
	limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "50"))
	before, beforeErr := strconv.ParseInt(c.DefaultQuery("beforeId", "0"), 10, 64)
	switch filter.Category {
	case "", "security", "repository", "snapshot", "notification", "settings", "script", "system":
	default:
		fail(c, http.StatusBadRequest, "INVALID_AUDIT_FILTER", "日志类别无效。")
		return
	}
	if limitErr != nil || beforeErr != nil || limit < 1 || limit > 100 || before < 0 || len(filter.Query) > 800 ||
		(filter.Status != "" && filter.Status != "success" && filter.Status != "failed" && filter.Status != "started") {
		fail(c, http.StatusBadRequest, "INVALID_AUDIT_FILTER", "日志查询参数无效。")
		return
	}
	filter.Limit, filter.BeforeID = limit, before
	c.Header("Cache-Control", "no-store")
	page, err := s.audit.List(c.Request.Context(), filter)
	if err != nil {
		fail(c, http.StatusInternalServerError, "AUDIT_READ_FAILED", "操作日志读取失败。")
		return
	}
	ok(c, page)
}
