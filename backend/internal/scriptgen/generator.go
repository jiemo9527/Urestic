package scriptgen

import (
	"encoding/json"
	"strings"

	"github.com/urestic/urestic/backend/internal/repositories"
)

type Request struct {
	ScriptType string         `json:"scriptType"`
	SecretMode string         `json:"secretMode"`
	Mode       string         `json:"mode"`
	SourceDirs []string       `json:"sourceDirs"`
	Tags       []string       `json:"tags"`
	Cron       string         `json:"cron"`
	Options    BackupOptions  `json:"options"`
	Retention  Retention      `json:"retention"`
	Restore    RestoreOptions `json:"restore"`
	Notify     NotifySettings `json:"notify"`
	// ResticPassword is filled server-side only when the caller explicitly
	// requests an inline, ready-to-run script package.
	ResticPassword string `json:"-"`
}

type RestoreOptions struct {
	SnapshotID   string   `json:"snapshotId"`
	TargetDir    string   `json:"targetDir"`
	IncludePaths []string `json:"includePaths"`
}

type BackupOptions struct {
	InitIfMissing     bool     `json:"initIfMissing"`
	ExcludePatterns   []string `json:"excludePatterns"`
	ExcludeExtensions []string `json:"excludeExtensions"`
	ExcludeIfPresent  []string `json:"excludeIfPresent"`
	ExcludeLargerThan string   `json:"excludeLargerThan"`
	ExcludeCaches     bool     `json:"excludeCaches"`
	ExcludeCloudFiles bool     `json:"excludeCloudFiles"`
	OneFileSystem     bool     `json:"oneFileSystem"`
	UseFsSnapshot     bool     `json:"useFsSnapshot"`
	Compression       string   `json:"compression"`
	UploadLimitKB     int      `json:"uploadLimitKB"`
	DownloadLimitKB   int      `json:"downloadLimitKB"`
	ReadConcurrency   int      `json:"readConcurrency"`
	Host              string   `json:"host"`
	DryRun            bool     `json:"dryRun"`
	// RunCheck appends `restic check` after a successful backup/forget;
	// CheckReadDataSubset (e.g. "5%") additionally verifies that share of pack data.
	RunCheck            bool   `json:"runCheck"`
	CheckReadDataSubset string `json:"checkReadDataSubset"`
}

type Retention struct {
	KeepLast    int    `json:"keepLast"`
	KeepDaily   int    `json:"keepDaily"`
	KeepWeekly  int    `json:"keepWeekly"`
	KeepMonthly int    `json:"keepMonthly"`
	KeepYearly  int    `json:"keepYearly"`
	KeepWithin  string `json:"keepWithin"`
	Prune       bool   `json:"prune"`
}

type NotifySettings struct {
	Enabled    bool            `json:"enabled"`
	Channel    string          `json:"channel"`
	ChannelIDs []string        `json:"channelIds,omitempty"`
	Events     []string        `json:"events"`
	Channels   []NotifyChannel `json:"channels,omitempty"`
}

type NotifyChannel struct {
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Settings map[string]string `json:"settings"`
}

type File struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Content  string `json:"content"`
}

type Result struct {
	Files []File `json:"files"`
}

func Generate(repository repositories.Repository, request Request) Result {
	scriptType := strings.TrimSpace(request.ScriptType)
	if scriptType == "" {
		scriptType = "python"
	}
	if restoreMode(request) && scriptType == "cron" {
		scriptType = "python"
	}
	nameBase := generatedFileBase(repository)
	configName := nameBase + "-config.json"
	scriptSuffix := "backup"
	if restoreMode(request) {
		configName = nameBase + "-restore-config.json"
		scriptSuffix = "restore"
	}

	switch scriptType {
	case "js":
		return Result{Files: []File{
			{Name: nameBase + "-" + scriptSuffix + ".js", Language: "javascript", Content: javaScript(configName)},
			{Name: configName, Language: "json", Content: pythonConfig(repository, request)},
		}}
	case "sh":
		return Result{Files: []File{
			{Name: nameBase + "-" + scriptSuffix + ".sh", Language: "bash", Content: shellScript(repository, request)},
			{Name: configName, Language: "json", Content: pythonConfig(repository, request)},
		}}
	case "ps1":
		return Result{Files: []File{
			{Name: nameBase + "-" + scriptSuffix + ".ps1", Language: "powershell", Content: utf8BOM + powershellScript(repository, request)},
			{Name: configName, Language: "json", Content: pythonConfig(repository, request)},
		}}
	case "cron":
		return Result{Files: []File{
			{Name: nameBase + "-crontab.txt", Language: "text", Content: cronLine(repository, request)},
		}}
	default:
		return Result{Files: []File{
			{Name: nameBase + "-" + scriptSuffix + ".py", Language: "python", Content: pythonScript(configName)},
			{Name: configName, Language: "json", Content: pythonConfig(repository, request)},
		}}
	}
}

func restoreMode(request Request) bool {
	return strings.EqualFold(strings.TrimSpace(request.Mode), "restore")
}

func generatedFileBase(repository repositories.Repository) string {
	name := slug(repository.Name)
	if name == "" {
		name = slug(repository.ID)
	}
	if name == "" {
		name = "repository"
	}
	return name
}

func slug(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	parts := make([]rune, 0, len(value))
	previousDash := false
	for _, item := range value {
		valid := (item >= 'a' && item <= 'z') || (item >= '0' && item <= '9') || item == '_'
		if valid {
			parts = append(parts, item)
			previousDash = false
			continue
		}
		if !previousDash {
			parts = append(parts, '-')
			previousDash = true
		}
	}
	return strings.Trim(string(parts), "-")
}

func pythonConfig(repository repositories.Repository, request Request) string {
	password := "<填写 restic 仓库密码>"
	if inlineSecrets(request) && strings.TrimSpace(request.ResticPassword) != "" {
		password = request.ResticPassword
	}
	config := map[string]any{
		"mode":              scriptMode(request),
		"restic_repository": repositoryURL(repository, request),
		"source_dirs":       request.SourceDirs,
		"tags":              request.Tags,
		"options":           request.Options,
		"retention":         request.Retention,
		"restore":           normalizedRestore(request.Restore),
		"notify":            request.Notify,
		"restic_password":   password,
	}
	for key, value := range visibleVariables(repository, request) {
		if value == "********" {
			config[key] = "<填写 " + key + ">"
			continue
		}
		config[key] = value
	}
	encoded, _ := json.MarshalIndent(config, "", "  ")
	return string(encoded) + "\n"
}

func scriptMode(request Request) string {
	if restoreMode(request) {
		return "restore"
	}
	return "backup"
}

func normalizedRestore(options RestoreOptions) RestoreOptions {
	snapshotID := strings.TrimSpace(options.SnapshotID)
	if snapshotID == "" {
		snapshotID = "latest"
	}
	targetDir := strings.TrimSpace(options.TargetDir)
	if targetDir == "" {
		targetDir = "/restore"
	}
	return RestoreOptions{
		SnapshotID:   snapshotID,
		TargetDir:    targetDir,
		IncludePaths: cleanList(options.IncludePaths),
	}
}

func cronLine(repository repositories.Repository, request Request) string {
	cron := strings.TrimSpace(request.Cron)
	if normalized, err := NormalizeCron(cron); err == nil {
		cron = normalized
	} else {
		cron = "0 2 * * *"
	}

	commands := []string{
		"set -eu",
		"export RESTIC_REPOSITORY=" + shellQuote(repositoryURL(repository, request)),
		"export RESTIC_PASSWORD=" + shellQuote(resticPassword(request)),
	}
	commands = append(commands, shellEnvExportCommands(repository, request)...)
	commands = append(commands,
		cronInitCommand(request.Options),
		"restic unlock",
		"restic "+render(backupCommand(request), shellQuote),
	)
	if hasRetention(request.Retention) {
		commands = append(commands, "restic "+render(forgetCommand(request), shellQuote))
	}
	if request.Options.RunCheck {
		commands = append(commands, "restic "+render(checkArgs(request.Options), shellQuote))
	}
	command := "/bin/sh -c " + shellQuote(strings.Join(nonEmpty(commands), "; ")) + " >> /var/log/urestic-backup.log 2>&1"
	return cron + " " + cronEscape(command) + "\n"
}

func shellEnvExportCommands(repository repositories.Repository, request Request) []string {
	env := strings.TrimSpace(shellEnvExports(repository, request))
	if env == "" {
		return nil
	}
	return strings.Split(env, "\n")
}

func cronInitCommand(options BackupOptions) string {
	if options.InitIfMissing {
		return "restic cat config >/dev/null 2>&1 || restic init"
	}
	return "restic cat config >/dev/null 2>&1"
}

func nonEmpty(values []string) []string {
	result := []string{}
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}

func cronEscape(value string) string {
	return strings.ReplaceAll(value, "%", `\%`)
}

func shellQuoteAll(values []string) string {
	quoted := []string{}
	for _, value := range values {
		quoted = append(quoted, shellQuote(value))
	}
	return strings.Join(quoted, " ")
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func visibleVariables(repository repositories.Repository, request Request) map[string]string {
	secretFields := map[string]struct{}{}
	for _, field := range repository.SecretFields {
		secretFields[field] = struct{}{}
	}

	variables := map[string]string{}
	for key, value := range repository.Variables {
		_, secret := secretFields[key]
		if (secret || secretVariable(key)) && !inlineSecrets(request) {
			if strings.TrimSpace(value) != "" {
				variables[key] = "<填写 " + key + ">"
			}
			continue
		}
		variables[key] = value
	}
	return variables
}

func inlineSecrets(request Request) bool {
	return strings.EqualFold(strings.TrimSpace(request.SecretMode), "inline")
}

func repositoryURL(repository repositories.Repository, request Request) string {
	return RepositoryURL(repository, visibleVariables(repository, request))
}

func RepositoryURL(repository repositories.Repository, variables map[string]string) string {
	url := strings.TrimSpace(repository.RepoURL)
	bucket := ""
	prefix := ""
	endpoint := ""
	switch repository.Backend {
	case "r2":
		bucket = variables["r2_bucket"]
		prefix = variables["r2_prefix"]
		endpoint = variables["r2_s3_api"]
	case "s3":
		bucket = variables["s3_bucket"]
		prefix = variables["s3_prefix"]
		endpoint = variables["s3_endpoint"]
	case "b2":
		bucket = variables["b2_bucket"]
		prefix = variables["b2_prefix"]
	}
	replacements := map[string]string{
		"<r2_s3_api>":   trimRightSlash(endpoint),
		"<accountid>":   variables["r2_account_id"],
		"<account_id>":  variables["r2_account_id"],
		"<s3_endpoint>": trimRightSlash(endpoint),
		"<endpoint>":    trimRightSlash(endpoint),
		"<bucket>":      strings.TrimSpace(bucket),
		"<prefix>":      trimSlash(prefix),
		"<remote>":      strings.TrimSpace(variables["rclone_remote"]),
		"<path>":        strings.TrimSpace(variables["rclone_path"]),
	}
	for placeholder, value := range replacements {
		if value != "" || placeholder == "<prefix>" {
			url = strings.ReplaceAll(url, placeholder, value)
		}
	}
	return strings.TrimRight(url, "/:")
}

func trimRightSlash(value string) string {
	return strings.TrimRight(strings.TrimSpace(value), "/")
}

func trimSlash(value string) string {
	return strings.Trim(strings.TrimSpace(value), "/")
}

func secretVariable(key string) bool {
	switch key {
	case "r2_secret_access_key", "s3_secret_access_key", "b2_account_key":
		return true
	default:
		return false
	}
}

func shellEnvExports(repository repositories.Repository, request Request) string {
	variables := visibleVariables(repository, request)
	lines := []string{}
	if variables["r2_access_key_id"] != "" {
		lines = append(lines, "export AWS_ACCESS_KEY_ID="+shellQuote(variables["r2_access_key_id"]))
	}
	if variables["r2_secret_access_key"] != "" {
		lines = append(lines, "export AWS_SECRET_ACCESS_KEY="+shellQuote(variables["r2_secret_access_key"]))
	}
	if variables["s3_access_key_id"] != "" {
		lines = append(lines, "export AWS_ACCESS_KEY_ID="+shellQuote(variables["s3_access_key_id"]))
	}
	if variables["s3_secret_access_key"] != "" {
		lines = append(lines, "export AWS_SECRET_ACCESS_KEY="+shellQuote(variables["s3_secret_access_key"]))
	}
	if variables["s3_region"] != "" {
		lines = append(lines, "export AWS_DEFAULT_REGION="+shellQuote(variables["s3_region"]))
	}
	if variables["b2_account_id"] != "" {
		lines = append(lines, "export B2_ACCOUNT_ID="+shellQuote(variables["b2_account_id"]))
	}
	if variables["b2_account_key"] != "" {
		lines = append(lines, "export B2_ACCOUNT_KEY="+shellQuote(variables["b2_account_key"]))
	}
	if len(lines) > 0 && variables["s3_region"] == "" {
		lines = append(lines, "export AWS_DEFAULT_REGION=auto")
	}
	return strings.Join(lines, "\n")
}

func powershellEnvExports(repository repositories.Repository, request Request) string {
	variables := visibleVariables(repository, request)
	lines := []string{}
	if variables["r2_access_key_id"] != "" {
		lines = append(lines, "$env:AWS_ACCESS_KEY_ID = "+psQuote(variables["r2_access_key_id"]))
	}
	if variables["r2_secret_access_key"] != "" {
		lines = append(lines, "$env:AWS_SECRET_ACCESS_KEY = "+psQuote(variables["r2_secret_access_key"]))
	}
	if variables["s3_access_key_id"] != "" {
		lines = append(lines, "$env:AWS_ACCESS_KEY_ID = "+psQuote(variables["s3_access_key_id"]))
	}
	if variables["s3_secret_access_key"] != "" {
		lines = append(lines, "$env:AWS_SECRET_ACCESS_KEY = "+psQuote(variables["s3_secret_access_key"]))
	}
	if variables["s3_region"] != "" {
		lines = append(lines, "$env:AWS_DEFAULT_REGION = "+psQuote(variables["s3_region"]))
	}
	if variables["b2_account_id"] != "" {
		lines = append(lines, "$env:B2_ACCOUNT_ID = "+psQuote(variables["b2_account_id"]))
	}
	if variables["b2_account_key"] != "" {
		lines = append(lines, "$env:B2_ACCOUNT_KEY = "+psQuote(variables["b2_account_key"]))
	}
	if len(lines) > 0 && variables["s3_region"] == "" {
		lines = append(lines, "$env:AWS_DEFAULT_REGION = 'auto'")
	}
	return strings.Join(lines, "\n")
}

func psQuoteAll(values []string) string {
	quoted := []string{}
	for _, value := range values {
		quoted = append(quoted, psQuote(value))
	}
	return strings.Join(quoted, " ")
}

func psQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func resticPassword(request Request) string {
	if inlineSecrets(request) && strings.TrimSpace(request.ResticPassword) != "" {
		return request.ResticPassword
	}
	return "<填写 restic 仓库密码>"
}

func cleanList(values []string) []string {
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func cleanExtensions(values []string) []string {
	result := []string{}
	for _, value := range values {
		value = strings.TrimPrefix(strings.TrimSpace(value), ".")
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func cleanCompression(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "auto", "off", "max":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}
