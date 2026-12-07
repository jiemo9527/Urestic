package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// bootstrap returns everything the first screen needs in one request. Behind
// Cloudflare every request costs a few hundred milliseconds, so the page used
// to spend most of a reload waiting on three sequential batches of small calls.
// The overview is included only when already cached: this endpoint never waits
// for restic (the client falls back to /insights, which may).
func (s server) bootstrap(c *gin.Context) {
	ctx := c.Request.Context()
	repositoryItems, err := s.repos.List(ctx)
	if err != nil {
		fail(c, http.StatusInternalServerError, "REPOSITORY_LIST_FAILED", "仓库列表读取失败。")
		return
	}
	storageItems, err := s.storages.List(ctx)
	if err != nil {
		fail(c, http.StatusInternalServerError, "STORAGE_LIST_FAILED", "存储对象读取失败。")
		return
	}
	notificationItems, err := s.notify.List(ctx)
	if err != nil {
		fail(c, http.StatusInternalServerError, "NOTIFICATION_LIST_FAILED", "通知渠道读取失败。")
		return
	}
	var user any = gin.H{"username": s.auth.Username()}
	if value, exists := c.Get("user"); exists {
		user = value
	}
	c.Header("Cache-Control", "no-store")
	ok(c, gin.H{
		"user":                  user,
		"system":                s.systemInfoData(),
		"backends":              backendTemplateItems(),
		"notificationTemplates": notificationTemplateItems(),
		"repositories":          repositoryItems,
		"storages":              storageItems,
		"notifications":         notificationItems,
		"insights":              s.cachedInsights(s.insightBuilder(clientIP(c))),
	})
}
