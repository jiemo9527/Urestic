package scriptgen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const maxSourceDirLength = 4096

var (
	keepWithinPattern   = regexp.MustCompile(`^([0-9]+[ymdh])+$`)
	sizePattern         = regexp.MustCompile(`^[0-9]+[kKmMgGtT]?$`)
	checkSubsetPattern  = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?%|[0-9]+/[0-9]+|[0-9]+[kKmMgGtT])$`)
	snapshotIDPattern   = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
	cronMacros          = map[string]bool{"@yearly": true, "@annually": true, "@monthly": true, "@weekly": true, "@daily": true, "@midnight": true, "@hourly": true}
	cronMonthNames      = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
	cronWeekdayNames    = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
	cronFieldLimits     = [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	cronFieldLabels     = [5]string{"分钟", "小时", "日", "月", "星期"}
	allowedNotifyEvents = map[string]bool{
		"backup_success": true, "backup_failed": true, "forget_prune_success": true, "forget_prune_failed": true,
		"check_failed": true, "unlock_performed": true,
	}
)

// Normalize validates every user-supplied field that ends up in a generated
// script and returns a cleaned copy. Errors are user-facing Chinese messages.
func Normalize(request Request) (Request, error) {
	sources, err := NormalizeSourceDirs(request)
	if err != nil {
		return request, err
	}
	request.SourceDirs = sources

	if request.Tags, err = normalizeTags(request.Tags); err != nil {
		return request, err
	}
	if !restoreMode(request) && strings.TrimSpace(request.ScriptType) == "cron" {
		if request.Cron, err = NormalizeCron(request.Cron); err != nil {
			return request, err
		}
	} else {
		request.Cron = ""
	}

	retention := &request.Retention
	retention.KeepWithin = strings.TrimSpace(retention.KeepWithin)
	if retention.KeepWithin != "" && !keepWithinPattern.MatchString(retention.KeepWithin) {
		return request, fmt.Errorf("keepWithin 格式不正确，应为数字加单位 y/m/d/h 的组合，例如 30d 或 1y6m：%s", retention.KeepWithin)
	}
	for _, value := range []int{retention.KeepLast, retention.KeepDaily, retention.KeepWeekly, retention.KeepMonthly, retention.KeepYearly} {
		if value < 0 || value > 100000 {
			return request, fmt.Errorf("保留策略数量必须在 0 到 100000 之间。")
		}
	}

	options := &request.Options
	options.Host = strings.TrimSpace(options.Host)
	if err := plainValue("主机名", options.Host, 253); err != nil {
		return request, err
	}
	if strings.HasPrefix(options.Host, "-") || strings.ContainsAny(options.Host, " \t") {
		return request, fmt.Errorf("主机名不能以 - 开头或包含空格：%s", options.Host)
	}
	options.ExcludeLargerThan = strings.TrimSpace(options.ExcludeLargerThan)
	if options.ExcludeLargerThan != "" && !sizePattern.MatchString(options.ExcludeLargerThan) {
		return request, fmt.Errorf("排除大文件阈值格式不正确，例如 500M 或 2G：%s", options.ExcludeLargerThan)
	}
	for label, values := range map[string][]string{"排除规则": options.ExcludePatterns, "排除扩展名": options.ExcludeExtensions, "排除标记文件": options.ExcludeIfPresent} {
		for _, value := range values {
			if err := plainValue(label, strings.Trim(value, " "), 1024); err != nil {
				return request, err
			}
		}
	}
	if options.UploadLimitKB < 0 || options.DownloadLimitKB < 0 || options.ReadConcurrency < 0 || options.ReadConcurrency > 1024 {
		return request, fmt.Errorf("限速和读取并发不能为负数，读取并发最大 1024。")
	}
	options.CheckReadDataSubset = strings.TrimSpace(options.CheckReadDataSubset)
	if options.CheckReadDataSubset != "" {
		if !options.RunCheck {
			options.CheckReadDataSubset = ""
		} else if !checkSubsetPattern.MatchString(options.CheckReadDataSubset) {
			return request, fmt.Errorf("check 抽样读取格式不正确，例如 5%%、1/10 或 500M：%s", options.CheckReadDataSubset)
		}
	}

	events := []string{}
	for _, event := range cleanList(request.Notify.Events) {
		if !allowedNotifyEvents[event] {
			return request, fmt.Errorf("不支持的通知事件：%s", event)
		}
		events = append(events, event)
	}
	request.Notify.Events = events

	if restoreMode(request) {
		restore := &request.Restore
		restore.SnapshotID = strings.TrimSpace(restore.SnapshotID)
		if restore.SnapshotID != "" && restore.SnapshotID != "latest" && !snapshotIDPattern.MatchString(restore.SnapshotID) {
			return request, fmt.Errorf("快照 ID 应为 latest 或 8–64 位十六进制：%s", restore.SnapshotID)
		}
		restore.TargetDir = strings.TrimSpace(restore.TargetDir)
		if restore.TargetDir != "" {
			if err := validatePath("恢复目标目录", restore.TargetDir); err != nil {
				return request, err
			}
		}
		for _, value := range restore.IncludePaths {
			if err := plainValue("恢复包含路径", strings.Trim(value, " "), maxSourceDirLength); err != nil {
				return request, err
			}
		}
	}
	return request, nil
}

func normalizeTags(values []string) ([]string, error) {
	result := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		if err := plainValue("标签", strings.Trim(value, " "), 128); err != nil {
			return nil, err
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		// restic splits --tag values on commas, so a comma would silently become two
		// tags; Windows PowerShell 5.1 mangles embedded double quotes in native args.
		if strings.ContainsAny(value, `,"`) {
			return nil, fmt.Errorf("标签不能包含逗号或双引号：%s", value)
		}
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	if len(result) > 32 {
		return nil, fmt.Errorf("标签最多 32 个。")
	}
	return result, nil
}

// NormalizeCron accepts a standard five-field crontab expression (with month
// and weekday names) or one of the @daily-style macros. Blank means 02:00 daily.
func NormalizeCron(value string) (string, error) {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return "0 2 * * *", nil
	}
	if strings.HasPrefix(value, "@") {
		if cronMacros[strings.ToLower(value)] {
			return strings.ToLower(value), nil
		}
		return "", fmt.Errorf("不支持的 Cron 宏：%s（可用 @hourly、@daily、@weekly、@monthly、@yearly）", value)
	}
	fields := strings.Split(value, " ")
	if len(fields) != 5 {
		return "", fmt.Errorf("Cron 表达式必须是 5 段（分 时 日 月 周），当前为 %d 段：%s", len(fields), value)
	}
	for index, field := range fields {
		if err := validateCronField(field, index); err != nil {
			return "", fmt.Errorf("Cron 第 %d 段（%s）不正确：%s", index+1, cronFieldLabels[index], err)
		}
	}
	return value, nil
}

func validateCronField(field string, index int) error {
	limits := cronFieldLimits[index]
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return fmt.Errorf("存在空的列表项")
		}
		base, step, hasStep := strings.Cut(part, "/")
		if hasStep {
			n, err := strconv.Atoi(step)
			if err != nil || n < 1 || n > limits[1] {
				return fmt.Errorf("步长 %q 无效", step)
			}
		}
		if base == "*" {
			continue
		}
		low, high, isRange := strings.Cut(base, "-")
		lowValue, err := cronValue(low, index)
		if err != nil {
			return err
		}
		if !isRange {
			continue
		}
		highValue, err := cronValue(high, index)
		if err != nil {
			return err
		}
		if lowValue > highValue {
			return fmt.Errorf("范围 %s 起点大于终点", base)
		}
	}
	return nil
}

func cronValue(value string, index int) (int, error) {
	limits := cronFieldLimits[index]
	names := map[int][]string{3: cronMonthNames, 4: cronWeekdayNames}[index]
	for position, name := range names {
		if strings.EqualFold(value, name) {
			if index == 3 {
				return position + 1, nil
			}
			return position, nil
		}
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < limits[0] || n > limits[1] {
		return 0, fmt.Errorf("%q 超出范围 %d-%d", value, limits[0], limits[1])
	}
	return n, nil
}

func plainValue(label, value string, maxLength int) error {
	if len(value) > maxLength {
		return fmt.Errorf("%s过长（最多 %d 字节）：%.60s…", label, maxLength, value)
	}
	for _, item := range value {
		if item < 0x20 || item == 0x7f {
			return fmt.Errorf("%s包含换行或控制字符：%q", label, value)
		}
	}
	return nil
}

// NormalizeSourceDirs validates backup source directories for backup-mode
// requests: at least one entry, each an absolute POSIX/Windows/UNC path
// without control characters or ".." segments ("~/x" and relative paths are
// rejected as non-absolute). Restore requests carry no sources. Entries are
// trimmed and de-duplicated in order.
func NormalizeSourceDirs(request Request) ([]string, error) {
	if restoreMode(request) {
		return []string{}, nil
	}
	result := []string{}
	seen := map[string]bool{}
	for _, value := range request.SourceDirs {
		if err := plainValue("备份源目录", strings.Trim(value, " "), maxSourceDirLength); err != nil {
			return nil, err
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if err := validatePath("备份源目录", value); err != nil {
			return nil, err
		}
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("备份源目录不能为空。")
	}
	return result, nil
}

func validatePath(label, value string) error {
	if len(value) > maxSourceDirLength {
		return fmt.Errorf("%s过长：%.60s…", label, value)
	}
	for _, item := range value {
		if item < 0x20 || item == 0x7f {
			return fmt.Errorf("%s包含换行或控制字符：%q", label, value)
		}
	}
	if !absoluteSourcePath(value) {
		return fmt.Errorf("%s必须是绝对路径（如 /var/www 或 D:\\data）：%s", label, value)
	}
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return fmt.Errorf("%s不能包含 .. 路径段：%s", label, value)
		}
	}
	return nil
}

func absoluteSourcePath(value string) bool {
	if strings.HasPrefix(value, "/") {
		return !strings.HasPrefix(value, "//")
	}
	if len(value) >= 3 && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		drive := value[0] | 0x20
		return drive >= 'a' && drive <= 'z'
	}
	// UNC share: \\server\share
	if strings.HasPrefix(value, `\\`) {
		parts := strings.Split(strings.TrimPrefix(value, `\\`), `\`)
		return len(parts) >= 2 && parts[0] != "" && parts[1] != "" && parts[0] != "?" && parts[0] != "."
	}
	return false
}
