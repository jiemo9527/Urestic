package scriptgen

import (
	"fmt"
	"strings"
)

// arg is one command-line token. Flags and numbers are emitted verbatim;
// user-supplied values are quoted for the target shell.
type arg struct {
	value string
	raw   bool
}

func flag(value string) arg { return arg{value: value, raw: true} }
func value(text string) arg { return arg{value: text} }
func number(n int) arg      { return arg{value: fmt.Sprint(n), raw: true} }
func values(texts []string) []arg {
	result := make([]arg, 0, len(texts))
	for _, text := range texts {
		result = append(result, value(text))
	}
	return result
}

func render(args []arg, quote func(string) string) string {
	parts := make([]string, 0, len(args))
	for _, item := range args {
		if item.raw {
			parts = append(parts, item.value)
		} else {
			parts = append(parts, quote(item.value))
		}
	}
	return strings.Join(parts, " ")
}

const resticMissingMessage = "未找到 restic。请从 https://github.com/restic/restic/releases 下载官方版本（建议 0.17 及以上）放入 PATH 后重试。"

func tagArgs(tags []string) []arg {
	result := []arg{}
	for _, tag := range cleanList(tags) {
		result = append(result, flag("--tag"), value(tag))
	}
	return result
}

func backupOptionArgs(options BackupOptions) []arg {
	result := []arg{}
	for _, pattern := range cleanList(options.ExcludePatterns) {
		result = append(result, flag("--exclude"), value(pattern))
	}
	for _, extension := range cleanExtensions(options.ExcludeExtensions) {
		result = append(result, flag("--exclude"), value("*."+extension))
	}
	for _, marker := range cleanList(options.ExcludeIfPresent) {
		result = append(result, flag("--exclude-if-present"), value(marker))
	}
	if largerThan := strings.TrimSpace(options.ExcludeLargerThan); largerThan != "" {
		result = append(result, flag("--exclude-larger-than"), value(largerThan))
	}
	if options.ExcludeCaches {
		result = append(result, flag("--exclude-caches"))
	}
	if options.ExcludeCloudFiles {
		result = append(result, flag("--exclude-cloud-files"))
	}
	if options.OneFileSystem {
		result = append(result, flag("--one-file-system"))
	}
	if options.UseFsSnapshot {
		result = append(result, flag("--use-fs-snapshot"))
	}
	if compression := cleanCompression(options.Compression); compression != "" {
		result = append(result, flag("--compression"), value(compression))
	}
	if options.UploadLimitKB > 0 {
		result = append(result, flag("--limit-upload"), number(options.UploadLimitKB))
	}
	if options.DownloadLimitKB > 0 {
		result = append(result, flag("--limit-download"), number(options.DownloadLimitKB))
	}
	if options.ReadConcurrency > 0 {
		result = append(result, flag("--read-concurrency"), number(options.ReadConcurrency))
	}
	result = append(result, selectionArgs(options)...)
	return result
}

// selectionArgs limits forget to this host and carries --dry-run.
func selectionArgs(options BackupOptions) []arg {
	result := []arg{}
	if host := strings.TrimSpace(options.Host); host != "" {
		result = append(result, flag("--host"), value(host))
	}
	if options.DryRun {
		result = append(result, flag("--dry-run"))
	}
	return result
}

func retentionArgs(retention Retention) []arg {
	result := []arg{}
	for _, item := range []struct {
		name  string
		count int
	}{{"--keep-last", retention.KeepLast}, {"--keep-daily", retention.KeepDaily}, {"--keep-weekly", retention.KeepWeekly}, {"--keep-monthly", retention.KeepMonthly}, {"--keep-yearly", retention.KeepYearly}} {
		if item.count > 0 {
			result = append(result, flag(item.name), number(item.count))
		}
	}
	if within := strings.TrimSpace(retention.KeepWithin); within != "" {
		result = append(result, flag("--keep-within"), value(within))
	}
	if retention.Prune {
		result = append(result, flag("--prune"))
	}
	return result
}

// hasRetention reports whether forget would keep anything. restic refuses to
// run forget without a policy, so scripts skip the step instead of failing.
func hasRetention(retention Retention) bool {
	return retention.KeepLast > 0 || retention.KeepDaily > 0 || retention.KeepWeekly > 0 || retention.KeepMonthly > 0 ||
		retention.KeepYearly > 0 || strings.TrimSpace(retention.KeepWithin) != ""
}

func checkArgs(options BackupOptions) []arg {
	result := []arg{flag("check")}
	if subset := strings.TrimSpace(options.CheckReadDataSubset); subset != "" {
		result = append(result, flag("--read-data-subset"), value(subset))
	}
	return result
}

func backupCommand(request Request) []arg {
	result := []arg{flag("backup")}
	result = append(result, values(request.SourceDirs)...)
	result = append(result, tagArgs(request.Tags)...)
	return append(result, backupOptionArgs(request.Options)...)
}

func forgetCommand(request Request) []arg {
	result := []arg{flag("forget")}
	result = append(result, tagArgs(request.Tags)...)
	result = append(result, selectionArgs(request.Options)...)
	return append(result, retentionArgs(request.Retention)...)
}

func restoreCommand(request Request) []arg {
	restore := normalizedRestore(request.Restore)
	result := []arg{flag("restore"), value(restore.SnapshotID), flag("--target"), value(restore.TargetDir)}
	for _, include := range restore.IncludePaths {
		result = append(result, flag("--include"), value(include))
	}
	if restore.SnapshotID == "latest" {
		if host := strings.TrimSpace(request.Options.Host); host != "" {
			result = append(result, flag("--host"), value(host))
		}
		result = append(result, tagArgs(request.Tags)...)
	}
	return result
}
