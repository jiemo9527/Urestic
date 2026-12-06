package scriptgen

import (
	"strings"

	"github.com/urestic/urestic/backend/internal/repositories"
)

// shellScript renders the pure-bash backup script (bash + restic; curl only
// when notifications are enabled). Every step's exit status is checked;
// curl options carrying secrets are fed through `curl -K -` (stdin) so tokens
// never appear in the process list.
func shellScript(repository repositories.Repository, request Request) string {
	if restoreMode(request) {
		return shellRestoreScript(repository, request)
	}
	forget := "  return 0"
	if hasRetention(request.Retention) {
		forget = "  restic " + render(forgetCommand(request), shellQuote)
	}
	check := "  return 0"
	if request.Options.RunCheck {
		check = "  restic " + render(checkArgs(request.Options), shellQuote)
	}
	replacer := strings.NewReplacer(
		"__REPOSITORY__", shellQuote(repositoryURL(repository, request)),
		"__PASSWORD__", shellQuote(resticPassword(request)),
		"__ENV_EXPORTS__", shellEnvExports(repository, request),
		"__INIT_IF_MISSING__", boolFlag(request.Options.InitIfMissing),
		"__NOTIFY_ENABLED__", boolFlag(request.Notify.Enabled),
		"__HOST__", shellQuote(strings.TrimSpace(request.Options.Host)),
		"__SOURCES_LABEL__", shellQuote(labelList(request.SourceDirs)),
		"__TAGS_LABEL__", shellQuote(labelList(request.Tags)),
		"__EVENTS__", shellQuoteAll(cleanList(request.Notify.Events)),
		"__CHANNEL_CALLS__", shellChannelCalls(request.Notify.Channels),
		"__RESTIC_MISSING__", shellQuote(resticMissingMessage),
		"__BACKUP_CMD__", "restic "+render(backupCommand(request), shellQuote)+" --json",
		"__FORGET_BODY__", forget,
		"__CHECK_BODY__", check,
		"__RUN_FORGET__", boolFlag(hasRetention(request.Retention)),
		"__RUN_CHECK__", boolFlag(request.Options.RunCheck),
	)
	return replacer.Replace(shellTemplate)
}

func shellRestoreScript(repository repositories.Repository, request Request) string {
	replacer := strings.NewReplacer(
		"__REPOSITORY__", shellQuote(repositoryURL(repository, request)),
		"__PASSWORD__", shellQuote(resticPassword(request)),
		"__ENV_EXPORTS__", shellEnvExports(repository, request),
		"__RESTIC_MISSING__", shellQuote(resticMissingMessage),
		"__RESTORE_CMD__", "restic "+render(restoreCommand(request), shellQuote),
	)
	return replacer.Replace(`#!/usr/bin/env bash
# Urestic 恢复脚本。依赖：bash、restic。
set -euo pipefail

export RESTIC_REPOSITORY=__REPOSITORY__
export RESTIC_PASSWORD=__PASSWORD__
__ENV_EXPORTS__

if ! command -v restic >/dev/null 2>&1; then
  echo __RESTIC_MISSING__ >&2
  exit 1
fi
if ! restic cat config >/dev/null 2>&1; then
  echo "restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据。" >&2
  exit 1
fi
restic unlock
__RESTORE_CMD__
`)
}

func boolFlag(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func labelList(values []string) string {
	values = cleanList(values)
	if len(values) == 0 {
		return "-"
	}
	return strings.Join(values, ", ")
}

func shellChannelCalls(channels []NotifyChannel) string {
	lines := []string{}
	for _, channel := range channels {
		call, fields := channelCall(channel)
		if call == "" {
			continue
		}
		quoted := []string{call}
		for _, field := range fields {
			quoted = append(quoted, shellQuote(field))
		}
		lines = append(lines, "  "+strings.Join(quoted, " ")+` "$event" "$title" "$body" || echo "通知发送失败: "`+shellQuote(channelName(channel))+` >&2`)
	}
	if len(lines) == 0 {
		return `  echo "通知已启用，但没有可用渠道。"`
	}
	return strings.Join(lines, "\n")
}

func channelName(channel NotifyChannel) string {
	if name := strings.TrimSpace(channel.Name); name != "" {
		return name
	}
	return channel.Type
}

// channelCall returns the sender function name and its ordered settings.
// Masked secrets (placeholder mode) become "<填写 field>" placeholders.
func channelCall(channel NotifyChannel) (string, []string) {
	settings := channel.Settings
	var call string
	var keys []string
	switch channel.Type {
	case "telegram":
		call, keys = "send_telegram", []string{"bot_token", "chat_id"}
	case "email":
		call, keys = "send_email", []string{"host", "port", "username", "password", "from", "to"}
	case "webhook":
		call, keys = "send_webhook", []string{"url", "token"}
	default:
		return "", nil
	}
	fields := make([]string, 0, len(keys))
	for _, key := range keys {
		value := strings.TrimSpace(settings[key])
		if key == "from" && value == "" {
			value = strings.TrimSpace(settings["username"])
		}
		if value == "********" {
			value = "<填写 " + key + ">"
		}
		fields = append(fields, value)
	}
	return call, fields
}

const shellTemplate = `#!/usr/bin/env bash
# Urestic 备份脚本。依赖：bash、restic；启用通知时还需要 curl。
set -uo pipefail

export RESTIC_REPOSITORY=__REPOSITORY__
export RESTIC_PASSWORD=__PASSWORD__
__ENV_EXPORTS__

INIT_IF_MISSING=__INIT_IF_MISSING__
NOTIFY_ENABLED=__NOTIFY_ENABLED__
NOTIFY_HOST=__HOST__
SOURCES_LABEL=__SOURCES_LABEL__
TAGS_LABEL=__TAGS_LABEL__
NOTIFY_EVENTS=(__EVENTS__)
RUN_FORGET=__RUN_FORGET__
RUN_CHECK=__RUN_CHECK__
TELEGRAM_API="${URESTIC_TELEGRAM_API:-https://api.telegram.org}"

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT
chmod 700 "$WORK_DIR"
# Native Windows curl (Git Bash) cannot open MSYS paths like /tmp/...
CURL_WORK_DIR="$WORK_DIR"
if command -v cygpath >/dev/null 2>&1; then CURL_WORK_DIR="$(cygpath -m "$WORK_DIR")"; fi
LAST_ERROR=""
SECONDS=0

configured() {
  [ -n "$1" ] && [ "$1" != "********" ] && [[ "$1" != "<填写 "* ]]
}

json_escape() {
  local s
  s="$(printf '%s' "$1" | tr -d '\000-\010\013\014\016-\037')"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  s="${s//$'\t'/\\t}"
  s="${s//$'\r'/\\r}"
  s="${s//$'\n'/\\n}"
  printf '%s' "$s"
}

# Quote a value for a curl config file (read with curl -K -).
curl_quote() {
  local s="$1"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  s="${s//$'\r'/\\r}"
  s="${s//$'\n'/\\n}"
  printf '"%s"' "$s"
}

human_bytes() {
  awk -v b="$1" 'BEGIN { split("B KiB MiB GiB TiB", u, " "); i = 1; while (b >= 1024 && i < 5) { b /= 1024; i++ } printf "%.2f %s", b, u[i] }'
}

send_telegram() {
  local token="$1" chat="$2" event="$3" title="$4" body="$5"
  if ! configured "$token" || ! configured "$chat"; then
    echo "Telegram 通知缺少 bot_token 或 chat_id，已跳过。"
    return 0
  fi
  local payload
  payload="$(printf '{"chat_id":"%s","text":"%s"}' "$(json_escape "$chat")" "$(json_escape "$title"$'\n'"$body")")"
  {
    printf 'url = %s\n' "$(curl_quote "$TELEGRAM_API/bot$token/sendMessage")"
    printf 'header = "Content-Type: application/json"\n'
    printf 'data-binary = %s\n' "$(curl_quote "$payload")"
  } | curl -fsS --max-time 20 -K - > /dev/null
}

send_webhook() {
  local url="$1" token="$2" event="$3" title="$4" body="$5"
  if ! configured "$url"; then
    echo "Webhook 通知缺少 url，已跳过。"
    return 0
  fi
  local payload
  payload="$(printf '{"event":"%s","title":"%s","details":"%s"}' "$(json_escape "$event")" "$(json_escape "$title")" "$(json_escape "$body")")"
  {
    printf 'url = %s\n' "$(curl_quote "$url")"
    printf 'header = "Content-Type: application/json"\n'
    if configured "$token"; then
      printf 'header = %s\n' "$(curl_quote "Authorization: Bearer $token")"
    fi
    printf 'data-binary = %s\n' "$(curl_quote "$payload")"
  } | curl -fsS --max-time 20 -K - > /dev/null
}

send_email() {
  local host="$1" port="$2" user="$3" pass="$4" from="$5" to="$6" event="$7" title="$8" body="$9"
  if ! configured "$host" || ! configured "$from" || ! configured "$to"; then
    echo "Email 通知缺少 host/from/to，已跳过。"
    return 0
  fi
  [[ "$port" =~ ^[0-9]+$ ]] || port=587
  local scheme="smtp" subject="$title" rcpt
  [ "$port" = "465" ] && scheme="smtps"
  if command -v base64 >/dev/null 2>&1; then
    subject="=?UTF-8?B?$(printf '%s' "$title" | base64 | tr -d '\n')?="
  fi
  {
    printf 'From: %s\n' "$from"
    printf 'To: %s\n' "$to"
    printf 'Subject: %s\n' "$subject"
    printf 'Date: %s\n' "$(date -R 2>/dev/null || date)"
    printf 'MIME-Version: 1.0\nContent-Type: text/plain; charset=UTF-8\nContent-Transfer-Encoding: 8bit\n\n'
    printf '%s\n' "$body"
  } > "$WORK_DIR/mail.txt"
  {
    printf 'url = %s\n' "$(curl_quote "$scheme://$host:$port")"
    printf 'ssl-reqd\ncrlf\n'
    printf 'mail-from = %s\n' "$(curl_quote "$from")"
    IFS=',' read -r -a rcpts <<< "$to"
    for rcpt in "${rcpts[@]}"; do
      rcpt="${rcpt#"${rcpt%%[![:space:]]*}"}"
      rcpt="${rcpt%"${rcpt##*[![:space:]]}"}"
      [ -n "$rcpt" ] && printf 'mail-rcpt = %s\n' "$(curl_quote "$rcpt")"
    done
    if configured "$user" && configured "$pass"; then
      printf 'user = %s\n' "$(curl_quote "$user:$pass")"
    fi
    printf 'upload-file = %s\n' "$(curl_quote "$CURL_WORK_DIR/mail.txt")"
  } | curl -sS --max-time 30 -K -
}

notify_wanted() {
  local event="$1" item
  [ "$NOTIFY_ENABLED" = "1" ] || return 1
  [ "${#NOTIFY_EVENTS[@]}" -eq 0 ] && return 0
  for item in "${NOTIFY_EVENTS[@]}"; do
    [ "$item" = "$event" ] && return 0
  done
  return 1
}

notify_channels() {
  local event="$1" title="$2" body="$3"
__CHANNEL_CALLS__
}

notify() {
  local event="$1" title="$2" extra="$3" host body
  notify_wanted "$event" || return 0
  if ! command -v curl >/dev/null 2>&1; then
    echo "未找到 curl，无法发送通知。请安装 curl。" >&2
    return 0
  fi
  host="$NOTIFY_HOST"
  [ -n "$host" ] || host="$(hostname 2>/dev/null || uname -n)"
  body="仓库: $RESTIC_REPOSITORY"$'\n'"主机: $host"$'\n'"备份源: $SOURCES_LABEL"$'\n'"标签: $TAGS_LABEL"
  [ -n "$extra" ] && body="$body"$'\n'"$extra"
  notify_channels "$event" "$title" "$body"
}

# Runs a command with live stdout; keeps stdout/stderr for summaries.
run_step() {
  local rc
  "$@" 2> "$WORK_DIR/stderr" | tee "$WORK_DIR/stdout"
  rc=${PIPESTATUS[0]}
  cat "$WORK_DIR/stderr" >&2
  if [ "$rc" -ne 0 ]; then
    LAST_ERROR="$(tail -n 5 "$WORK_DIR/stderr" | cut -c1-500)"
    [ -n "$LAST_ERROR" ] || LAST_ERROR="命令失败（退出码 $rc）: $1 $2"
  fi
  return "$rc"
}

do_backup() {
  __BACKUP_CMD__
}

do_forget() {
__FORGET_BODY__
}

do_check() {
__CHECK_BODY__
}

fail_backup() {
  echo "备份失败: $LAST_ERROR" >&2
  notify backup_failed "❌ Urestic 备份失败" "错误: $LAST_ERROR"
  exit 1
}

if ! command -v restic >/dev/null 2>&1; then
  LAST_ERROR=__RESTIC_MISSING__
  fail_backup
fi
if ! restic cat config >/dev/null 2>&1; then
  if [ "$INIT_IF_MISSING" = "1" ]; then
    echo "未检测到已初始化的 restic 仓库，执行 restic init..."
    run_step restic init || fail_backup
  else
    LAST_ERROR="restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据，或启用 initIfMissing。"
    fail_backup
  fi
fi
run_step restic unlock || fail_backup
removed="$(sed -n 's/.*successfully removed \([0-9]*\) locks.*/\1/p' "$WORK_DIR/stdout" | tail -n 1)"
if [ -n "$removed" ] && [ "$removed" != "0" ]; then
  notify unlock_performed "🔓 Urestic 已清理残留锁" "清理锁数量: $removed"
fi

# --json prints one JSON object per line; the summary line carries snapshot ID and size.
run_step do_backup || fail_backup
summary="$(grep '"message_type":"summary"' "$WORK_DIR/stdout" | tail -n 1)"
SNAPSHOT_ID="$(printf '%s' "$summary" | sed -n 's/.*"snapshot_id":"\([0-9a-f]*\)".*/\1/p')"
DATA_ADDED="$(printf '%s' "$summary" | sed -n 's/.*"data_added":\([0-9]*\).*/\1/p')"
details="耗时: ${SECONDS}s"
[ -n "$DATA_ADDED" ] && details="$details"$'\n'"新增数据: $(human_bytes "$DATA_ADDED")"
[ -n "$SNAPSHOT_ID" ] && details="$details"$'\n'"快照: ${SNAPSHOT_ID:0:8}"

if [ "$RUN_FORGET" = "1" ]; then
  if ! run_step do_forget; then
    notify forget_prune_failed "⚠️ Urestic 保留清理失败" "错误: $LAST_ERROR"$'\n'"$details"
    exit 1
  fi
  notify forget_prune_success "🧹 Urestic 保留清理完成" "$details"
fi

if [ "$RUN_CHECK" = "1" ]; then
  if ! run_step do_check; then
    notify check_failed "⚠️ Urestic 仓库检查失败" "错误: $LAST_ERROR"$'\n'"$details"
    exit 1
  fi
fi

notify backup_success "✅ Urestic 备份成功" "$details"
`
