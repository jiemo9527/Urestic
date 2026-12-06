package scriptgen

import "strings"

// pythonScript is a config-driven backup/restore script that needs only the
// Python 3 standard library and restic.
func pythonScript(configName string) string {
	return strings.ReplaceAll(pythonTemplate, "__CONFIG_FILE__", configName)
}

const pythonTemplate = `#!/usr/bin/env python3
# -*- coding: utf-8 -*-
# Urestic 备份/恢复脚本。依赖：Python 3 标准库、restic。
from email.message import EmailMessage
import json
import os
import re
import shutil
import smtplib
import socket
import ssl
import subprocess
import sys
import threading
import time
import urllib.request

CONFIG_PATH = os.path.join(os.path.dirname(os.path.abspath(__file__)), '__CONFIG_FILE__')
RESTIC_MISSING = '未找到 restic。请从 https://github.com/restic/restic/releases 下载官方版本（建议 0.17 及以上）放入 PATH 后重试。'
TELEGRAM_API = os.environ.get('URESTIC_TELEGRAM_API', 'https://api.telegram.org')


class CommandFailed(RuntimeError):
    pass


def load_config():
    with open(CONFIG_PATH, 'r', encoding='utf-8') as file:
        return json.load(file)


def configured(value):
    return bool(value) and not str(value).startswith('<填写 ') and value != '********'


def ensure_restic():
    if shutil.which('restic') is None:
        raise CommandFailed(RESTIC_MISSING)


def restic_env(config):
    env = os.environ.copy()
    if not configured(config.get('restic_password')):
        raise CommandFailed('请先在 __CONFIG_FILE__ 中填写 restic_password。')
    env['RESTIC_PASSWORD'] = config['restic_password']
    mapping = [
        ('r2_access_key_id', 'AWS_ACCESS_KEY_ID'), ('r2_secret_access_key', 'AWS_SECRET_ACCESS_KEY'),
        ('s3_access_key_id', 'AWS_ACCESS_KEY_ID'), ('s3_secret_access_key', 'AWS_SECRET_ACCESS_KEY'),
        ('s3_region', 'AWS_DEFAULT_REGION'), ('b2_account_id', 'B2_ACCOUNT_ID'), ('b2_account_key', 'B2_ACCOUNT_KEY'),
    ]
    for key, name in mapping:
        if configured(config.get(key)):
            env[name] = config[key]
    env.setdefault('AWS_DEFAULT_REGION', 'auto')
    return env


def text_list(values):
    return [str(value).strip() for value in values or [] if str(value).strip()]


def backup_args(config):
    options = config.get('options') or {}
    args = []
    for pattern in text_list(options.get('excludePatterns')):
        args += ['--exclude', pattern]
    for extension in text_list(options.get('excludeExtensions')):
        args += ['--exclude', '*.' + extension.lstrip('.')]
    for marker in text_list(options.get('excludeIfPresent')):
        args += ['--exclude-if-present', marker]
    if str(options.get('excludeLargerThan') or '').strip():
        args += ['--exclude-larger-than', str(options['excludeLargerThan']).strip()]
    for key, flag in [('excludeCaches', '--exclude-caches'), ('excludeCloudFiles', '--exclude-cloud-files'),
                      ('oneFileSystem', '--one-file-system'), ('useFsSnapshot', '--use-fs-snapshot')]:
        if options.get(key):
            args.append(flag)
    compression = str(options.get('compression') or '').strip()
    if compression in ('auto', 'off', 'max'):
        args += ['--compression', compression]
    for key, flag in [('uploadLimitKB', '--limit-upload'), ('downloadLimitKB', '--limit-download'), ('readConcurrency', '--read-concurrency')]:
        if int(options.get(key) or 0) > 0:
            args += [flag, str(int(options[key]))]
    return args + selection_args(config)


def selection_args(config):
    options = config.get('options') or {}
    args = []
    if str(options.get('host') or '').strip():
        args += ['--host', str(options['host']).strip()]
    if options.get('dryRun'):
        args.append('--dry-run')
    return args


def tag_args(config):
    args = []
    for tag in text_list(config.get('tags')):
        args += ['--tag', tag]
    return args


def forget_args(config):
    retention = config.get('retention') or {}
    args = []
    for key, flag in [('keepLast', '--keep-last'), ('keepDaily', '--keep-daily'), ('keepWeekly', '--keep-weekly'),
                      ('keepMonthly', '--keep-monthly'), ('keepYearly', '--keep-yearly')]:
        if int(retention.get(key) or 0) > 0:
            args += [flag, str(int(retention[key]))]
    if str(retention.get('keepWithin') or '').strip():
        args += ['--keep-within', str(retention['keepWithin']).strip()]
    if not args:
        return []
    if retention.get('prune'):
        args.append('--prune')
    return ['forget'] + tag_args(config) + selection_args(config) + args


def restore_args(config):
    restore = config.get('restore') or {}
    snapshot = str(restore.get('snapshotId') or 'latest').strip() or 'latest'
    target = str(restore.get('targetDir') or '/restore').strip() or '/restore'
    args = ['restore', snapshot, '--target', target]
    for path in text_list(restore.get('includePaths')):
        args += ['--include', path]
    if snapshot == 'latest':
        host = str((config.get('options') or {}).get('host') or '').strip()
        if host:
            args += ['--host', host]
        args += tag_args(config)
    return args


def repository_exists(repo, env):
    return subprocess.run(['restic', '-r', repo, 'cat', 'config'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=env).returncode == 0


def run(repo, args, env, quiet_status=False):
    """Run restic with live output; return stdout lines. Raise with the stderr tail on failure."""
    started = time.time()
    process = subprocess.Popen(['restic', '-r', repo] + args, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                               text=True, encoding='utf-8', errors='replace', env=env)
    stdout_lines = []
    stderr_tail = []

    def pump_stderr():
        for line in process.stderr:
            sys.stderr.write(line)
            stderr_tail.append(line.rstrip())
            del stderr_tail[:-20]

    reader = threading.Thread(target=pump_stderr, daemon=True)
    reader.start()
    for line in process.stdout:
        if quiet_status and '"message_type":"status"' in line:
            continue
        sys.stdout.write(line)
        sys.stdout.flush()
        stdout_lines.append(line)
        del stdout_lines[:-200]
    code = process.wait()
    reader.join(timeout=5)
    if code != 0:
        summary = '\n'.join(stderr_tail[-5:])[:500] or '命令失败（退出码 %d）: restic %s' % (code, args[0])
        raise CommandFailed(summary)
    print('完成: %.2fs' % (time.time() - started))
    return stdout_lines


def human_bytes(value):
    value = float(value)
    for unit in ('B', 'KiB', 'MiB', 'GiB', 'TiB'):
        if value < 1024 or unit == 'TiB':
            return '%.2f %s' % (value, unit)
        value /= 1024


def notify_enabled(config, event):
    notify = config.get('notify') or {}
    if not notify.get('enabled'):
        return False
    events = notify.get('events') or []
    return not events or event in events


def notification_details(config, extra=''):
    options = config.get('options') or {}
    host = str(options.get('host') or '').strip() or socket.gethostname()
    lines = [
        '仓库: %s' % config.get('restic_repository', '-'),
        '主机: %s' % host,
        '备份源: %s' % (', '.join(text_list(config.get('source_dirs'))) or '-'),
        '标签: %s' % (', '.join(text_list(config.get('tags'))) or '-'),
    ]
    if extra:
        lines.append(extra)
    return '\n'.join(lines)


def send_notifications(config, event, title, extra=''):
    if not notify_enabled(config, event):
        return
    channels = (config.get('notify') or {}).get('channels') or []
    if not channels:
        print('通知已启用，但没有可用渠道。')
        return
    details = notification_details(config, extra)
    for channel in channels:
        try:
            settings = channel.get('settings') or {}
            kind = channel.get('type')
            if kind == 'telegram':
                send_telegram(settings, title, details)
            elif kind == 'email':
                send_email(settings, title, details)
            elif kind == 'webhook':
                send_webhook(settings, event, title, details)
        except Exception as error:
            print('通知发送失败: %s: %s' % (channel.get('name') or channel.get('type') or 'unknown', error), file=sys.stderr)


def post_json(url, payload, headers=None):
    request = urllib.request.Request(url, data=json.dumps(payload).encode('utf-8'), method='POST',
                                     headers=dict({'Content-Type': 'application/json'}, **(headers or {})))
    with urllib.request.urlopen(request, timeout=20) as response:
        response.read()


def send_telegram(settings, title, details):
    token, chat_id = settings.get('bot_token'), settings.get('chat_id')
    if not configured(token) or not configured(chat_id):
        print('Telegram 通知缺少 bot_token 或 chat_id，已跳过。')
        return
    post_json('%s/bot%s/sendMessage' % (TELEGRAM_API, token), {'chat_id': chat_id, 'text': title + '\n' + details})


def send_webhook(settings, event, title, details):
    url = settings.get('url')
    if not configured(url):
        print('Webhook 通知缺少 url，已跳过。')
        return
    headers = {'Authorization': 'Bearer ' + settings['token']} if configured(settings.get('token')) else {}
    post_json(url, {'event': event, 'title': title, 'details': details}, headers)


def send_email(settings, title, details):
    host = settings.get('host')
    sender = settings.get('from') or settings.get('username')
    recipients = [item.strip() for item in str(settings.get('to') or '').split(',') if item.strip()]
    if not configured(host) or not configured(sender) or not recipients:
        print('Email 通知缺少 host/from/to，已跳过。')
        return
    port = int(settings.get('port') or 587)
    message = EmailMessage()
    message['Subject'] = title
    message['From'] = sender
    message['To'] = ', '.join(recipients)
    message.set_content(details)
    context = ssl.create_default_context()
    if port == 465:
        smtp = smtplib.SMTP_SSL(host, port, timeout=20, context=context)
    else:
        smtp = smtplib.SMTP(host, port, timeout=20)
        smtp.starttls(context=context)
    with smtp:
        username, password = settings.get('username'), settings.get('password')
        if configured(username) and configured(password):
            smtp.login(username, password)
        smtp.send_message(message, to_addrs=recipients)


def backup_summary(lines):
    for line in reversed(lines):
        if '"message_type":"summary"' in line:
            try:
                return json.loads(line)
            except ValueError:
                return {}
    return {}


def main():
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(errors='replace')
        except (AttributeError, ValueError):
            pass
    started = time.time()
    config = {}
    try:
        config = load_config()
        ensure_restic()
        repo = config['restic_repository']
        env = restic_env(config)
        if config.get('mode') == 'restore':
            if not repository_exists(repo, env):
                raise CommandFailed('restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据。')
            run(repo, ['unlock'], env)
            run(repo, restore_args(config), env)
            return
        if not repository_exists(repo, env):
            if not (config.get('options') or {}).get('initIfMissing'):
                raise CommandFailed('restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据，或启用 initIfMissing。')
            print('未检测到已初始化的 restic 仓库，执行 restic init...')
            run(repo, ['init'], env)
        unlock = ''.join(run(repo, ['unlock'], env))
        removed = re.search(r'successfully removed (\d+) locks', unlock)
        if removed and removed.group(1) != '0':
            send_notifications(config, 'unlock_performed', '🔓 Urestic 已清理残留锁', '清理锁数量: %s' % removed.group(1))
        lines = run(repo, ['backup'] + text_list(config.get('source_dirs')) + tag_args(config) + backup_args(config) + ['--json'], env, quiet_status=True)
    except Exception as error:
        if config.get('mode') != 'restore':
            send_notifications(config, 'backup_failed', '❌ Urestic 备份失败', '错误: %s' % error)
        raise SystemExit('备份失败: %s' % error)

    summary = backup_summary(lines)
    details = ['耗时: %ds' % (time.time() - started)]
    if summary.get('data_added') is not None:
        details.append('新增数据: %s' % human_bytes(summary['data_added']))
    if summary.get('snapshot_id'):
        details.append('快照: %s' % summary['snapshot_id'][:8])

    forget = forget_args(config)
    if forget:
        try:
            run(repo, forget, env)
        except Exception as error:
            send_notifications(config, 'forget_prune_failed', '⚠️ Urestic 保留清理失败', '\n'.join(['错误: %s' % error] + details))
            raise SystemExit('保留清理失败: %s' % error)
        send_notifications(config, 'forget_prune_success', '🧹 Urestic 保留清理完成', '\n'.join(details))

    options = config.get('options') or {}
    if options.get('runCheck'):
        check = ['check']
        if str(options.get('checkReadDataSubset') or '').strip():
            check += ['--read-data-subset', str(options['checkReadDataSubset']).strip()]
        try:
            run(repo, check, env)
        except Exception as error:
            send_notifications(config, 'check_failed', '⚠️ Urestic 仓库检查失败', '\n'.join(['错误: %s' % error] + details))
            raise SystemExit('仓库检查失败: %s' % error)

    send_notifications(config, 'backup_success', '✅ Urestic 备份成功', '\n'.join(details))


if __name__ == '__main__':
    main()
`
