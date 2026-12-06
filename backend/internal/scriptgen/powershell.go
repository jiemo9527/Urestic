package scriptgen

import (
	"strings"

	"github.com/urestic/urestic/backend/internal/repositories"
)

// powershellScript renders a Windows PowerShell 5.1+ backup script. External
// commands do not honour $ErrorActionPreference, so every restic call checks
// $LASTEXITCODE explicitly. Notifications use only built-in cmdlets/.NET.
func powershellScript(repository repositories.Repository, request Request) string {
	if restoreMode(request) {
		return powershellRestoreScript(repository, request)
	}
	forget := "@()"
	if hasRetention(request.Retention) {
		forget = psArray(forgetCommand(request))
	}
	check := "@()"
	if request.Options.RunCheck {
		check = psArray(checkArgs(request.Options))
	}
	replacer := strings.NewReplacer(
		"__REPOSITORY__", psQuote(repositoryURL(repository, request)),
		"__PASSWORD__", psQuote(resticPassword(request)),
		"__ENV_EXPORTS__", powershellEnvExports(repository, request),
		"__INIT_IF_MISSING__", psBool(request.Options.InitIfMissing),
		"__NOTIFY_ENABLED__", psBool(request.Notify.Enabled),
		"__HOST__", psQuote(strings.TrimSpace(request.Options.Host)),
		"__SOURCES_LABEL__", psQuote(labelList(request.SourceDirs)),
		"__TAGS_LABEL__", psQuote(labelList(request.Tags)),
		"__EVENTS__", psArray(values(cleanList(request.Notify.Events))),
		"__CHANNELS__", powershellChannels(request.Notify.Channels),
		"__RESTIC_MISSING__", psQuote(resticMissingMessage),
		"__BACKUP_ARGS__", psArray(append(backupCommand(request), flag("--json"))),
		"__FORGET_ARGS__", forget,
		"__CHECK_ARGS__", check,
	)
	return replacer.Replace(powershellTemplate)
}

func powershellRestoreScript(repository repositories.Repository, request Request) string {
	replacer := strings.NewReplacer(
		"__REPOSITORY__", psQuote(repositoryURL(repository, request)),
		"__PASSWORD__", psQuote(resticPassword(request)),
		"__ENV_EXPORTS__", powershellEnvExports(repository, request),
		"__RESTIC_MISSING__", psQuote(resticMissingMessage),
		"__RESTORE_ARGS__", psArray(restoreCommand(request)),
	)
	return replacer.Replace(`# Urestic 恢复脚本。依赖：PowerShell 5.1+、restic。
$ErrorActionPreference = 'Stop'
$env:RESTIC_REPOSITORY = __REPOSITORY__
$env:RESTIC_PASSWORD = __PASSWORD__
__ENV_EXPORTS__

if (-not (Get-Command restic -ErrorAction SilentlyContinue)) { throw __RESTIC_MISSING__ }
function Invoke-Native([string[]]$Arguments, [switch]$Quiet) {
  $ErrorActionPreference = 'Continue'
  if ($Quiet) { & restic @Arguments 2>&1 | Out-Null } else { & restic @Arguments }
  return $LASTEXITCODE
}
if ((Invoke-Native @('cat', 'config') -Quiet) -ne 0) { throw 'restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据。' }
$code = Invoke-Native @('unlock')
if ($code -ne 0) { throw "restic unlock 失败（退出码 $code）" }
$code = Invoke-Native __RESTORE_ARGS__
if ($code -ne 0) { throw "restic restore 失败（退出码 $code）" }
`)
}

// utf8BOM lets Windows PowerShell 5.1 read the UTF-8 (Chinese) script text;
// without it 5.1 decodes .ps1 files with the ANSI code page.
const utf8BOM = "\ufeff"

func psBool(value bool) string {
	if value {
		return "$true"
	}
	return "$false"
}

// psArray renders tokens as a PowerShell array literal; every element is
// single-quoted so it reaches restic verbatim via splatting.
func psArray(args []arg) string {
	if len(args) == 0 {
		return "@()"
	}
	parts := make([]string, 0, len(args))
	for _, item := range args {
		parts = append(parts, psQuote(item.value))
	}
	return "@(" + strings.Join(parts, ", ") + ")"
}

func powershellChannels(channels []NotifyChannel) string {
	entries := []string{}
	for _, channel := range channels {
		call, fields := channelCall(channel)
		if call == "" {
			continue
		}
		keys := map[string][]string{
			"send_telegram": {"bot_token", "chat_id"},
			"send_email":    {"host", "port", "username", "password", "from", "to"},
			"send_webhook":  {"url", "token"},
		}[call]
		pairs := []string{"Name = " + psQuote(channelName(channel)), "Type = " + psQuote(channel.Type)}
		for index, key := range keys {
			pairs = append(pairs, key+" = "+psQuote(fields[index]))
		}
		entries = append(entries, "  @{ "+strings.Join(pairs, "; ")+" }")
	}
	if len(entries) == 0 {
		return "@()"
	}
	return "@(\n" + strings.Join(entries, ",\n") + "\n)"
}

const powershellTemplate = `# Urestic 备份脚本。依赖：PowerShell 5.1+、restic；通知只用系统自带组件。
$ErrorActionPreference = 'Stop'
$env:RESTIC_REPOSITORY = __REPOSITORY__
$env:RESTIC_PASSWORD = __PASSWORD__
__ENV_EXPORTS__

$InitIfMissing = __INIT_IF_MISSING__
$NotifyEnabled = __NOTIFY_ENABLED__
$NotifyHost = __HOST__
$SourcesLabel = __SOURCES_LABEL__
$TagsLabel = __TAGS_LABEL__
$NotifyEvents = __EVENTS__
$Channels = __CHANNELS__
$BackupArgs = __BACKUP_ARGS__
$ForgetArgs = __FORGET_ARGS__
$CheckArgs = __CHECK_ARGS__
$TelegramApi = if ($env:URESTIC_TELEGRAM_API) { $env:URESTIC_TELEGRAM_API } else { 'https://api.telegram.org' }
$Started = Get-Date
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

function Test-Configured([string]$Value) {
  return ($Value -and $Value -ne '********' -and -not $Value.StartsWith('<填写 '))
}

function Format-Bytes([double]$Value) {
  foreach ($unit in 'B', 'KiB', 'MiB', 'GiB', 'TiB') {
    if ($Value -lt 1024 -or $unit -eq 'TiB') { return ('{0:N2} {1}' -f $Value, $unit) }
    $Value = $Value / 1024
  }
}

function Send-Json([string]$Url, $Payload, [hashtable]$Headers = @{}) {
  $body = [Text.Encoding]::UTF8.GetBytes(($Payload | ConvertTo-Json -Compress))
  Invoke-RestMethod -Uri $Url -Method Post -ContentType 'application/json; charset=utf-8' -Headers $Headers -Body $body -TimeoutSec 20 | Out-Null
}

function Send-Telegram($Channel, [string]$Title, [string]$Body) {
  if (-not (Test-Configured $Channel.bot_token) -or -not (Test-Configured $Channel.chat_id)) { Write-Host 'Telegram 通知缺少 bot_token 或 chat_id，已跳过。'; return }
  Send-Json "$TelegramApi/bot$($Channel.bot_token)/sendMessage" @{ chat_id = $Channel.chat_id; text = "$Title` + "`" + `n$Body" }
}

function Send-Webhook($Channel, [string]$Event, [string]$Title, [string]$Body) {
  if (-not (Test-Configured $Channel.url)) { Write-Host 'Webhook 通知缺少 url，已跳过。'; return }
  $headers = @{}
  if (Test-Configured $Channel.token) { $headers['Authorization'] = "Bearer $($Channel.token)" }
  Send-Json $Channel.url @{ event = $Event; title = $Title; details = $Body } $headers
}

function Send-Mail($Channel, [string]$Title, [string]$Body) {
  $from = if (Test-Configured $Channel.from) { $Channel.from } else { $Channel.username }
  $recipients = @($Channel.to -split ',' | ForEach-Object { $_.Trim() } | Where-Object { $_ })
  if (-not (Test-Configured $Channel.host) -or -not (Test-Configured $from) -or $recipients.Count -eq 0) { Write-Host 'Email 通知缺少 host/from/to，已跳过。'; return }
  $port = 587
  if ($Channel.port -match '^\d+$') { $port = [int]$Channel.port }
  if ($port -eq 465) { throw 'Windows 内置 SmtpClient 不支持 465 隐式 TLS，请改用 587（STARTTLS）。' }
  $client = New-Object Net.Mail.SmtpClient($Channel.host, $port)
  $client.EnableSsl = $true
  $client.Timeout = 30000
  if ((Test-Configured $Channel.username) -and (Test-Configured $Channel.password)) {
    $client.Credentials = New-Object Net.NetworkCredential($Channel.username, $Channel.password)
  }
  $message = New-Object Net.Mail.MailMessage
  $message.From = $from
  foreach ($recipient in $recipients) { $message.To.Add($recipient) }
  $message.Subject = $Title
  $message.Body = $Body
  $message.SubjectEncoding = [Text.Encoding]::UTF8
  $message.BodyEncoding = [Text.Encoding]::UTF8
  try { $client.Send($message) } finally { $message.Dispose(); $client.Dispose() }
}

function Send-Notification([string]$Event, [string]$Title, [string]$Extra) {
  if (-not $NotifyEnabled) { return }
  if ($NotifyEvents.Count -gt 0 -and $NotifyEvents -notcontains $Event) { return }
  if ($Channels.Count -eq 0) { Write-Host '通知已启用，但没有可用渠道。'; return }
  $hostName = if ($NotifyHost) { $NotifyHost } else { [Environment]::MachineName }
  $lines = @("仓库: $env:RESTIC_REPOSITORY", "主机: $hostName", "备份源: $SourcesLabel", "标签: $TagsLabel")
  if ($Extra) { $lines += $Extra }
  $body = $lines -join "` + "`" + `n"
  foreach ($channel in $Channels) {
    try {
      switch ($channel.Type) {
        'telegram' { Send-Telegram $channel $Title $body }
        'webhook' { Send-Webhook $channel $Event $Title $body }
        'email' { Send-Mail $channel $Title $body }
      }
    } catch {
      Write-Warning "通知发送失败: $($channel.Name): $($_.Exception.Message)"
    }
  }
}

# Runs restic with live output; returns stdout lines, or $null with $script:LastError set.
# Native stderr arrives as ErrorRecords via 2>&1; 'Continue' keeps Windows
# PowerShell 5.1 from turning it into a terminating NativeCommandError.
function Invoke-Restic([string[]]$Arguments, [switch]$QuietStatus) {
  $script:LastError = ''
  $ErrorActionPreference = 'Continue'
  $lines = New-Object Collections.Generic.List[string]
  $errors = New-Object Collections.Generic.List[string]
  & restic @Arguments 2>&1 | ForEach-Object {
    if ($_ -is [Management.Automation.ErrorRecord]) {
      $text = $_.Exception.Message
      [Console]::Error.WriteLine($text)
      $errors.Add($text)
      if ($errors.Count -gt 50) { $errors.RemoveAt(0) }
    } else {
      $line = [string]$_
      if (-not ($QuietStatus -and $line.Contains('"message_type":"status"'))) { Write-Host $line }
      $lines.Add($line)
      if ($lines.Count -gt 200) { $lines.RemoveAt(0) }
    }
  }
  $code = $LASTEXITCODE
  if ($code -ne 0) {
    $tail = (@($errors) | Select-Object -Last 5) -join "` + "`" + `n"
    if ($tail.Length -gt 500) { $tail = $tail.Substring(0, 500) }
    $script:LastError = if ($tail) { $tail } else { "restic $($Arguments[0]) 失败（退出码 $code）" }
    return $null
  }
  return ,$lines.ToArray()
}

function Test-Repository {
  $ErrorActionPreference = 'Continue'
  & restic cat config 2>&1 | Out-Null
  return ($LASTEXITCODE -eq 0)
}

function Stop-Backup([string]$Message) {
  [Console]::Error.WriteLine("备份失败: $Message")
  Send-Notification 'backup_failed' '❌ Urestic 备份失败' "错误: $Message"
  exit 1
}

if (-not (Get-Command restic -ErrorAction SilentlyContinue)) { Stop-Backup __RESTIC_MISSING__ }

if (-not (Test-Repository)) {
  if (-not $InitIfMissing) { Stop-Backup 'restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据，或启用 initIfMissing。' }
  Write-Host '未检测到已初始化的 restic 仓库，执行 restic init...'
  if ($null -eq (Invoke-Restic @('init'))) { Stop-Backup $LastError }
}

$unlock = Invoke-Restic @('unlock')
if ($null -eq $unlock) { Stop-Backup $LastError }
$removed = ($unlock -join "` + "`" + `n") | Select-String -Pattern 'successfully removed (\d+) locks'
if ($removed -and $removed.Matches[0].Groups[1].Value -ne '0') {
  Send-Notification 'unlock_performed' '🔓 Urestic 已清理残留锁' "清理锁数量: $($removed.Matches[0].Groups[1].Value)"
}

$backup = Invoke-Restic $BackupArgs -QuietStatus
if ($null -eq $backup) { Stop-Backup $LastError }
$details = @("耗时: $([int]((Get-Date) - $Started).TotalSeconds)s")
$summaryLine = $backup | Where-Object { $_.Contains('"message_type":"summary"') } | Select-Object -Last 1
if ($summaryLine) {
  $summary = $summaryLine | ConvertFrom-Json
  if ($null -ne $summary.data_added) { $details += "新增数据: $(Format-Bytes $summary.data_added)" }
  if ($summary.snapshot_id) { $details += "快照: $($summary.snapshot_id.Substring(0, 8))" }
}
$detailText = $details -join "` + "`" + `n"

if ($ForgetArgs.Count -gt 0) {
  if ($null -eq (Invoke-Restic $ForgetArgs)) {
    Send-Notification 'forget_prune_failed' '⚠️ Urestic 保留清理失败' "错误: $LastError` + "`" + `n$detailText"
    exit 1
  }
  Send-Notification 'forget_prune_success' '🧹 Urestic 保留清理完成' $detailText
}

if ($CheckArgs.Count -gt 0) {
  if ($null -eq (Invoke-Restic $CheckArgs)) {
    Send-Notification 'check_failed' '⚠️ Urestic 仓库检查失败' "错误: $LastError` + "`" + `n$detailText"
    exit 1
  }
}

Send-Notification 'backup_success' '✅ Urestic 备份成功' $detailText
exit 0
`
