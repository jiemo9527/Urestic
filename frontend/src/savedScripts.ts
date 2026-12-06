import type { GeneratedFile, Repository, ScriptGenerateInput } from './api'

export type SavedGeneratedFile = GeneratedFile & { savedAt: string }

export interface SavedScript {
  id: string
  savedAt: string
  repositoryName: string
  input: ScriptGenerateInput
  files: GeneratedFile[]
}

type RecordValue = Record<string, unknown>
const object = (value: unknown): RecordValue => value && typeof value === 'object' && !Array.isArray(value) ? value as RecordValue : {}
const text = (value: unknown) => typeof value === 'string' ? value : ''
const count = (value: unknown) => typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : 0
const list = (value: unknown) => Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : []
const scriptTypes = ['python', 'js', 'sh', 'ps1', 'cron']

// Copy only form inputs; never persist decrypted notification settings, repository
// variables, or credential fields alongside the editable recipe.
export function scriptInput(value: unknown): ScriptGenerateInput {
  const input = object(value)
  const options = object(input.options)
  const retention = object(input.retention)
  const restore = object(input.restore)
  const notify = object(input.notify)
  const mode = input.mode === 'restore' ? 'restore' : 'backup'
  const type = text(input.scriptType)
  const scriptType = scriptTypes.includes(type) && !(mode === 'restore' && type === 'cron') ? type : 'python'
  return {
    repositoryId: text(input.repositoryId), scriptType, mode, secretMode: input.secretMode === 'inline' ? 'inline' : 'placeholder',
    sourceDirs: list(input.sourceDirs), tags: list(input.tags), cron: text(input.cron),
    options: {
      initIfMissing: options.initIfMissing === true, excludePatterns: list(options.excludePatterns),
      excludeExtensions: list(options.excludeExtensions), excludeIfPresent: list(options.excludeIfPresent),
      excludeLargerThan: text(options.excludeLargerThan), excludeCaches: options.excludeCaches === true,
      excludeCloudFiles: options.excludeCloudFiles === true, oneFileSystem: options.oneFileSystem === true,
      useFsSnapshot: options.useFsSnapshot === true, compression: text(options.compression),
      uploadLimitKB: count(options.uploadLimitKB), downloadLimitKB: count(options.downloadLimitKB),
      readConcurrency: count(options.readConcurrency), host: text(options.host), dryRun: options.dryRun === true,
      runCheck: options.runCheck === true, checkReadDataSubset: text(options.checkReadDataSubset)
    },
    retention: {
      keepLast: count(retention.keepLast), keepDaily: count(retention.keepDaily), keepWeekly: count(retention.keepWeekly),
      keepMonthly: count(retention.keepMonthly), keepYearly: count(retention.keepYearly), keepWithin: text(retention.keepWithin), prune: retention.prune === true
    },
    restore: { snapshotId: text(restore.snapshotId) || 'latest', targetDir: text(restore.targetDir) || '/restore', includePaths: list(restore.includePaths) },
    notify: { enabled: notify.enabled === true, channel: '', channelIds: list(notify.channelIds), events: list(notify.events) }
  }
}

function files(value: unknown): SavedGeneratedFile[] {
  if (!Array.isArray(value)) return []
  const unique = new Map<string, SavedGeneratedFile>()
  for (const file of value) {
    const { name, content, language, savedAt } = object(file)
    if (typeof name === 'string' && name && typeof content === 'string') {
      unique.set(name, { name, content, language: text(language) || 'text', savedAt: text(savedAt) })
    }
  }
  return [...unique.values()]
}

export function readLegacyFiles(value: unknown): SavedGeneratedFile[] {
  return files(value)
}

export function readSavedScripts(value: unknown): SavedScript[] {
  const unique = new Map<string, SavedScript>()
  for (const entry of Array.isArray(value) ? value : []) {
    const item = object(entry)
    const id = text(item.id)
    const output = files(item.files).map(({ name, content, language }) => ({ name, content, language }))
    if (id && output.length && item.input && typeof item.input === 'object') {
      unique.set(id, { id, files: output, savedAt: text(item.savedAt), repositoryName: text(item.repositoryName), input: scriptInput(item.input) })
    }
  }
  return [...unique.values()]
}

function resolvedRepoURL(item: Repository) {
  const v = item.variables
  const endpoint = (item.backend === 'r2' ? v.r2_s3_api : item.backend === 's3' ? v.s3_endpoint : '')?.trim().replace(/\/+$/, '')
  const values: Record<string, string | undefined> = {
    r2_s3_api: endpoint, s3_endpoint: endpoint, endpoint,
    accountid: v.r2_account_id, account_id: v.r2_account_id,
    bucket: v[`${item.backend}_bucket`]?.trim(), prefix: (v[`${item.backend}_prefix`] || '').trim().replace(/^\/+|\/+$/g, '')
  }
  return item.repoUrl.trim().replace(/<([^>]+)>/g, (match, key) => values[key] || (key === 'prefix' ? '' : match)).replace(/[/:]+$/, '')
}

export function legacyScriptInput(file: GeneratedFile, siblings: GeneratedFile[], repositories: Repository[]): ScriptGenerateInput | null {
  const match = /^(.*)-(backup|restore)\.(py|js|sh|ps1)$/.exec(file.name)
  const isConfig = /-(?:restore-)?config\.json$/.test(file.name)
  if (/\-crontab\.txt$/.test(file.name)) {
    const schedule = file.content.trim().split(/\s+\/bin\/sh -c\s/, 2)
    return scriptInput({ scriptType: 'cron', cron: schedule.length === 2 ? schedule[0] : '' })
  }
  if (!match && !isConfig) return null
  const configFile = isConfig ? file : siblings.find((item) => item.name === `${match![1]}-${match![2] === 'restore' ? 'restore-' : ''}config.json`)
  if (!configFile) return null
  const fromExtension: Record<string, string> = { py: 'python', js: 'js', sh: 'sh', ps1: 'ps1' }
  const related = isConfig && siblings.filter((item) => {
    const m = /^(.*)-(backup|restore)\.(py|js|sh|ps1)$/.exec(item.name)
    return m && `${m[1]}-${m[2] === 'restore' ? 'restore-' : ''}config.json` === file.name
  })
  const extension = match?.[3] || (related && related.length === 1 ? related[0].name.split('.').pop() : '') || ''
  try {
    const config = object(JSON.parse(configFile.content))
    const url = text(config.restic_repository)
    if (!url) return null
    const matching = repositories.filter((item) => url === resolvedRepoURL(item))
    const notify = object(config.notify)
    const password = text(config.restic_password)
    return scriptInput({
      repositoryId: matching.length === 1 ? matching[0].id : '', scriptType: fromExtension[extension],
      mode: config.mode === 'restore' || configFile.name.endsWith('-restore-config.json') ? 'restore' : 'backup',
      secretMode: password && password !== '********' && !password.startsWith('<填写 ') ? 'inline' : 'placeholder',
      sourceDirs: config.source_dirs, tags: config.tags, options: config.options, retention: config.retention,
      restore: config.restore, notify: { enabled: list(notify.channelIds).length > 0, channelIds: notify.channelIds, events: notify.events }
    })
  } catch {
    return null
  }
}
