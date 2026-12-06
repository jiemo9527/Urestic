package scriptgen

import "strings"

// javaScript is the Node.js (18+) counterpart of pythonScript. It uses only
// built-in modules, including a minimal SMTP client for Email notifications.
func javaScript(configName string) string {
	return strings.ReplaceAll(javaScriptTemplate, "__CONFIG_FILE__", configName)
}

const javaScriptTemplate = `#!/usr/bin/env node
// Urestic 备份/恢复脚本。依赖：Node.js 18+（仅内置模块）、restic。
'use strict';
const fs = require('fs');
const net = require('net');
const os = require('os');
const path = require('path');
const tls = require('tls');
const { spawn, spawnSync } = require('child_process');

const CONFIG_PATH = path.join(__dirname, '__CONFIG_FILE__');
const RESTIC_MISSING = '未找到 restic。请从 https://github.com/restic/restic/releases 下载官方版本（建议 0.17 及以上）放入 PATH 后重试。';
const TELEGRAM_API = process.env.URESTIC_TELEGRAM_API || 'https://api.telegram.org';

function loadConfig() {
  return JSON.parse(fs.readFileSync(CONFIG_PATH, 'utf8'));
}

function configured(value) {
  return Boolean(value) && !String(value).startsWith('<填写 ') && value !== '********';
}

function textList(values) {
  return (values || []).map((value) => String(value).trim()).filter(Boolean);
}

function ensureRestic() {
  const probe = spawnSync('restic', ['version'], { encoding: 'utf8' });
  if (probe.error || probe.status !== 0) throw new Error(RESTIC_MISSING);
}

function resticEnv(config) {
  const env = { ...process.env };
  if (!configured(config.restic_password)) throw new Error('请先在 __CONFIG_FILE__ 中填写 restic_password。');
  env.RESTIC_PASSWORD = config.restic_password;
  const mapping = [
    ['r2_access_key_id', 'AWS_ACCESS_KEY_ID'], ['r2_secret_access_key', 'AWS_SECRET_ACCESS_KEY'],
    ['s3_access_key_id', 'AWS_ACCESS_KEY_ID'], ['s3_secret_access_key', 'AWS_SECRET_ACCESS_KEY'],
    ['s3_region', 'AWS_DEFAULT_REGION'], ['b2_account_id', 'B2_ACCOUNT_ID'], ['b2_account_key', 'B2_ACCOUNT_KEY']
  ];
  for (const [key, name] of mapping) {
    if (configured(config[key])) env[name] = config[key];
  }
  if (!env.AWS_DEFAULT_REGION) env.AWS_DEFAULT_REGION = 'auto';
  return env;
}

function selectionArgs(config) {
  const options = config.options || {};
  const args = [];
  if (String(options.host || '').trim()) args.push('--host', String(options.host).trim());
  if (options.dryRun) args.push('--dry-run');
  return args;
}

function tagArgs(config) {
  return textList(config.tags).flatMap((tag) => ['--tag', tag]);
}

function backupArgs(config) {
  const options = config.options || {};
  const args = [];
  for (const pattern of textList(options.excludePatterns)) args.push('--exclude', pattern);
  for (const extension of textList(options.excludeExtensions)) args.push('--exclude', '*.' + extension.replace(/^\.+/, ''));
  for (const marker of textList(options.excludeIfPresent)) args.push('--exclude-if-present', marker);
  if (String(options.excludeLargerThan || '').trim()) args.push('--exclude-larger-than', String(options.excludeLargerThan).trim());
  for (const [key, flag] of [['excludeCaches', '--exclude-caches'], ['excludeCloudFiles', '--exclude-cloud-files'], ['oneFileSystem', '--one-file-system'], ['useFsSnapshot', '--use-fs-snapshot']]) {
    if (options[key]) args.push(flag);
  }
  if (['auto', 'off', 'max'].includes(String(options.compression || '').trim())) args.push('--compression', String(options.compression).trim());
  for (const [key, flag] of [['uploadLimitKB', '--limit-upload'], ['downloadLimitKB', '--limit-download'], ['readConcurrency', '--read-concurrency']]) {
    if (Number(options[key] || 0) > 0) args.push(flag, String(Math.trunc(Number(options[key]))));
  }
  return args.concat(selectionArgs(config));
}

function forgetArgs(config) {
  const retention = config.retention || {};
  const args = [];
  for (const [key, flag] of [['keepLast', '--keep-last'], ['keepDaily', '--keep-daily'], ['keepWeekly', '--keep-weekly'], ['keepMonthly', '--keep-monthly'], ['keepYearly', '--keep-yearly']]) {
    if (Number(retention[key] || 0) > 0) args.push(flag, String(Math.trunc(Number(retention[key]))));
  }
  if (String(retention.keepWithin || '').trim()) args.push('--keep-within', String(retention.keepWithin).trim());
  if (args.length === 0) return [];
  if (retention.prune) args.push('--prune');
  return ['forget', ...tagArgs(config), ...selectionArgs(config), ...args];
}

function restoreArgs(config) {
  const restore = config.restore || {};
  const snapshot = String(restore.snapshotId || 'latest').trim() || 'latest';
  const target = String(restore.targetDir || '/restore').trim() || '/restore';
  const args = ['restore', snapshot, '--target', target];
  for (const include of textList(restore.includePaths)) args.push('--include', include);
  if (snapshot === 'latest') {
    const host = String((config.options || {}).host || '').trim();
    if (host) args.push('--host', host);
    args.push(...tagArgs(config));
  }
  return args;
}

function repositoryExists(repo, env) {
  return spawnSync('restic', ['-r', repo, 'cat', 'config'], { stdio: 'ignore', env }).status === 0;
}

// Runs restic with live output and resolves to the captured stdout lines.
function run(repo, args, env, quietStatus = false) {
  return new Promise((resolve, reject) => {
    const started = Date.now();
    const child = spawn('restic', ['-r', repo, ...args], { env });
    const lines = [];
    let stdoutRest = '';
    let stderrTail = '';
    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (chunk) => {
      const parts = (stdoutRest + chunk).split('\n');
      stdoutRest = parts.pop();
      for (const line of parts) {
        if (quietStatus && line.includes('"message_type":"status"')) continue;
        process.stdout.write(line + '\n');
        lines.push(line);
        if (lines.length > 200) lines.shift();
      }
    });
    child.stderr.on('data', (chunk) => {
      process.stderr.write(chunk);
      stderrTail = (stderrTail + chunk).slice(-4000);
    });
    child.on('error', reject);
    child.on('close', (code) => {
      if (stdoutRest) { process.stdout.write(stdoutRest + '\n'); lines.push(stdoutRest); }
      if (code !== 0) {
        const summary = stderrTail.trim().split('\n').slice(-5).join('\n').slice(0, 500);
        reject(new Error(summary || '命令失败（退出码 ' + code + '）: restic ' + args[0]));
        return;
      }
      console.log('完成: ' + ((Date.now() - started) / 1000).toFixed(2) + 's');
      resolve(lines);
    });
  });
}

function humanBytes(value) {
  let size = Number(value);
  for (const unit of ['B', 'KiB', 'MiB', 'GiB', 'TiB']) {
    if (size < 1024 || unit === 'TiB') return size.toFixed(2) + ' ' + unit;
    size /= 1024;
  }
}

function notifyEnabled(config, event) {
  const notify = config.notify || {};
  if (!notify.enabled) return false;
  const events = notify.events || [];
  return events.length === 0 || events.includes(event);
}

function notificationDetails(config, extra) {
  const host = String((config.options || {}).host || '').trim() || os.hostname();
  const lines = [
    '仓库: ' + (config.restic_repository || '-'),
    '主机: ' + host,
    '备份源: ' + (textList(config.source_dirs).join(', ') || '-'),
    '标签: ' + (textList(config.tags).join(', ') || '-')
  ];
  if (extra) lines.push(extra);
  return lines.join('\n');
}

async function sendNotifications(config, event, title, extra) {
  if (!notifyEnabled(config, event)) return;
  const channels = (config.notify || {}).channels || [];
  if (channels.length === 0) {
    console.log('通知已启用，但没有可用渠道。');
    return;
  }
  const details = notificationDetails(config, extra);
  for (const channel of channels) {
    try {
      const settings = channel.settings || {};
      if (channel.type === 'telegram') await sendTelegram(settings, title, details);
      else if (channel.type === 'webhook') await sendWebhook(settings, event, title, details);
      else if (channel.type === 'email') await sendEmail(settings, title, details);
    } catch (error) {
      console.error('通知发送失败: ' + (channel.name || channel.type || 'unknown') + ': ' + error.message);
    }
  }
}

async function postJSON(url, payload, headers) {
  if (typeof fetch !== 'function') throw new Error('当前 Node.js 没有 fetch，请使用 Node 18+。');
  const response = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json', ...(headers || {}) }, body: JSON.stringify(payload), signal: AbortSignal.timeout(20000) });
  if (!response.ok) throw new Error('HTTP ' + response.status);
}

async function sendTelegram(settings, title, details) {
  if (!configured(settings.bot_token) || !configured(settings.chat_id)) {
    console.log('Telegram 通知缺少 bot_token 或 chat_id，已跳过。');
    return;
  }
  await postJSON(TELEGRAM_API + '/bot' + settings.bot_token + '/sendMessage', { chat_id: settings.chat_id, text: title + '\n' + details });
}

async function sendWebhook(settings, event, title, details) {
  if (!configured(settings.url)) {
    console.log('Webhook 通知缺少 url，已跳过。');
    return;
  }
  const headers = configured(settings.token) ? { Authorization: 'Bearer ' + settings.token } : {};
  await postJSON(settings.url, { event, title, details }, headers);
}

// Minimal SMTP client: implicit TLS on 465, otherwise mandatory STARTTLS.
function smtpSession(host, port) {
  let socket = port === 465 ? tls.connect({ host, port, servername: host }) : net.connect({ host, port });
  let buffer = '';
  const replies = [];
  let waiter = null;
  let failure = null;
  const deliver = () => {
    if (!waiter) return;
    if (replies.length) { const { resolve } = waiter; waiter = null; resolve(replies.shift()); return; }
    if (failure) { const { reject } = waiter; waiter = null; reject(failure); }
  };
  const onData = (chunk) => {
    buffer += chunk;
    // A reply is complete once a line has a space after its code (multi-line uses "-").
    let match;
    while ((match = buffer.match(/^((?:\d{3}-[^\n]*\n)*)(\d{3}) [^\n]*\n/))) {
      replies.push({ code: Number(match[2]), text: match[0] });
      buffer = buffer.slice(match[0].length);
    }
    deliver();
  };
  const attach = (stream) => {
    stream.setEncoding('utf8');
    stream.setTimeout(30000, () => stream.destroy(new Error('SMTP 超时')));
    stream.on('data', onData);
    stream.on('error', (error) => { failure = error; deliver(); });
  };
  attach(socket);
  const read = () => new Promise((resolve, reject) => { waiter = { resolve, reject }; deliver(); });
  const expect = async (codes, line) => {
    if (line !== undefined) socket.write(line + '\r\n');
    const reply = await read();
    if (!codes.includes(reply.code)) throw new Error('SMTP ' + reply.text.trim().split('\n').pop());
    return reply;
  };
  const upgrade = () => new Promise((resolve, reject) => {
    socket.removeListener('data', onData);
    socket.setTimeout(0);
    const secure = tls.connect({ socket, servername: host }, () => resolve());
    secure.once('error', reject);
    socket = secure;
    attach(socket);
  });
  return { expect, upgrade, close: () => socket.end() };
}

async function sendEmail(settings, title, details) {
  const host = settings.host;
  const from = settings.from || settings.username;
  const recipients = String(settings.to || '').split(',').map((item) => item.trim()).filter(Boolean);
  if (!configured(host) || !configured(from) || recipients.length === 0) {
    console.log('Email 通知缺少 host/from/to，已跳过。');
    return;
  }
  const port = Number(settings.port || 587);
  const smtp = smtpSession(host, port);
  try {
    await smtp.expect([220]);
    let ehlo = await smtp.expect([250], 'EHLO ' + os.hostname());
    if (port !== 465) {
      if (!/STARTTLS/i.test(ehlo.text)) throw new Error('SMTP 服务器不支持 STARTTLS，已拒绝明文发送。');
      await smtp.expect([220], 'STARTTLS');
      await smtp.upgrade();
      ehlo = await smtp.expect([250], 'EHLO ' + os.hostname());
    }
    if (configured(settings.username) && configured(settings.password)) {
      if (/AUTH[^\n]*PLAIN/i.test(ehlo.text)) {
        await smtp.expect([235], 'AUTH PLAIN ' + Buffer.from('\0' + settings.username + '\0' + settings.password).toString('base64'));
      } else {
        await smtp.expect([334], 'AUTH LOGIN');
        await smtp.expect([334], Buffer.from(settings.username).toString('base64'));
        await smtp.expect([235], Buffer.from(settings.password).toString('base64'));
      }
    }
    await smtp.expect([250], 'MAIL FROM:<' + from + '>');
    for (const recipient of recipients) await smtp.expect([250, 251], 'RCPT TO:<' + recipient + '>');
    await smtp.expect([354], 'DATA');
    const body = details.replace(/\r?\n/g, '\r\n').replace(/^\./gm, '..');
    const message = [
      'From: ' + from,
      'To: ' + recipients.join(', '),
      'Subject: =?UTF-8?B?' + Buffer.from(title).toString('base64') + '?=',
      'Date: ' + new Date().toUTCString(),
      'MIME-Version: 1.0',
      'Content-Type: text/plain; charset=UTF-8',
      'Content-Transfer-Encoding: 8bit',
      '',
      body,
      '.'
    ].join('\r\n');
    await smtp.expect([250], message);
    await smtp.expect([221], 'QUIT');
  } finally {
    smtp.close();
  }
}

function backupSummary(lines) {
  for (const line of [...lines].reverse()) {
    if (line.includes('"message_type":"summary"')) {
      try { return JSON.parse(line); } catch { return {}; }
    }
  }
  return {};
}

async function main() {
  const started = Date.now();
  let config = {};
  let repo = '';
  let env = process.env;
  let lines = [];
  try {
    config = loadConfig();
    ensureRestic();
    repo = config.restic_repository;
    env = resticEnv(config);
    if (config.mode === 'restore') {
      if (!repositoryExists(repo, env)) throw new Error('restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据。');
      await run(repo, ['unlock'], env);
      await run(repo, restoreArgs(config), env);
      return;
    }
    if (!repositoryExists(repo, env)) {
      if (!(config.options || {}).initIfMissing) throw new Error('restic 仓库尚未初始化或无法访问。请先确认仓库配置和凭据，或启用 initIfMissing。');
      console.log('未检测到已初始化的 restic 仓库，执行 restic init...');
      await run(repo, ['init'], env);
    }
    const unlock = (await run(repo, ['unlock'], env)).join('\n');
    const removed = /successfully removed (\d+) locks/.exec(unlock);
    if (removed && removed[1] !== '0') await sendNotifications(config, 'unlock_performed', '🔓 Urestic 已清理残留锁', '清理锁数量: ' + removed[1]);
    lines = await run(repo, ['backup', ...textList(config.source_dirs), ...tagArgs(config), ...backupArgs(config), '--json'], env, true);
  } catch (error) {
    if (config.mode !== 'restore') await sendNotifications(config, 'backup_failed', '❌ Urestic 备份失败', '错误: ' + error.message);
    throw error;
  }

  const summary = backupSummary(lines);
  const details = ['耗时: ' + Math.round((Date.now() - started) / 1000) + 's'];
  if (summary.data_added !== undefined) details.push('新增数据: ' + humanBytes(summary.data_added));
  if (summary.snapshot_id) details.push('快照: ' + summary.snapshot_id.slice(0, 8));

  const forget = forgetArgs(config);
  if (forget.length) {
    try {
      await run(repo, forget, env);
    } catch (error) {
      await sendNotifications(config, 'forget_prune_failed', '⚠️ Urestic 保留清理失败', ['错误: ' + error.message, ...details].join('\n'));
      throw error;
    }
    await sendNotifications(config, 'forget_prune_success', '🧹 Urestic 保留清理完成', details.join('\n'));
  }

  const options = config.options || {};
  if (options.runCheck) {
    const check = ['check'];
    if (String(options.checkReadDataSubset || '').trim()) check.push('--read-data-subset', String(options.checkReadDataSubset).trim());
    try {
      await run(repo, check, env);
    } catch (error) {
      await sendNotifications(config, 'check_failed', '⚠️ Urestic 仓库检查失败', ['错误: ' + error.message, ...details].join('\n'));
      throw error;
    }
  }

  await sendNotifications(config, 'backup_success', '✅ Urestic 备份成功', details.join('\n'));
}

main().catch((error) => {
  console.error('失败: ' + (error.message || error));
  process.exit(1);
});
`
