<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppIcon from './components/AppIcon.vue'
import SideDrawer from './components/SideDrawer.vue'
import {
  ApiRequestError,
  changePassword,
  createNotification,
  createRepository,
  exportConfig,
  clearScripts,
  deleteLegacyScriptFile,
  deleteScript,
  listScripts,
  migrateBrowserScripts,
  saveScript,
  updateScriptFile,
  getBootstrap,
  type BootstrapData,
  getInsights,
  getStaleSettings,
  saveStaleSettings,
  createStorage,
  updateStorage,
  removeStorage,
  type StorageProfile,
  type StaleSettings,
  getRcloneStatus,
  importRcloneConfig,
  importConfig,
  listAppLogs,
  listNotifications,
  listRcloneRemotes,
  listSnapshots,
  loginAdmin,
  logoutAdmin,
  removeNotification,
  removeRepository,
  removeSnapshots,
  getSnapshotDeletion,
  latestSnapshotDeletion,
  type SnapshotDeletion,
  testNotification,
  updateRcloneBinary,
  updateRepository,
  updateNotification,
  type AuthUser,
  type AppLogEntry,
  type AppLogFilters,
  type BackendTemplate,
  type ClientConfigExport,
  type GeneratedFile,
  type InsightSummary,
  type RepositoryInsight,
  type NotificationChannel,
  type NotificationTemplate,
  type Repository,
  type RcloneRemote,
  type RcloneStatus,
  type ScriptGenerateInput,
  type Snapshot,
  type SystemInfo
} from './api'
import { legacyScriptInput, readLegacyFiles, readSavedScripts, scriptInput, type SavedGeneratedFile, type SavedScript } from './savedScripts'

type View = 'dashboard' | 'storages' | 'repositories' | 'builder' | 'notifications' | 'settings'
type Theme = 'dark' | 'light'
type RepoView = 'card' | 'list'
type SettingSection = 'system' | 'freshness' | 'rclone' | 'recovery' | 'password' | 'logs'
type RepositoryCheck = { status: 'valid' | 'invalid' | 'checking'; message: string; count?: number; checkedAt?: string }
type FileSelection = { scriptId: string; name: string }

const { t, locale } = useI18n()
const authChecked = ref(false)
const authenticated = ref(false)
const loading = ref(false)
const pending = ref('')
const errorMessage = ref('')
const feedback = ref('')
const activeView = ref<View>(routeToView(window.location.pathname))
const theme = ref<Theme>(localStorage.getItem('urestic.theme') === 'light' ? 'light' : 'dark')
const repoView = ref<RepoView>(localStorage.getItem('urestic.repoView') === 'list' ? 'list' : 'card')
const repoQuery = ref('')
const repoBackendFilter = ref('')
const repositoryDrawerOpen = ref(false)
const storageDrawerOpen = ref(false)
const notificationDrawerOpen = ref(false)
const scriptsLoading = ref(false)
// True while a cached first screen is shown and fresh data is still loading.
const syncing = ref(false)

const authUser = ref<AuthUser | null>(null)
const systemInfo = ref<SystemInfo | null>(null)
const rcloneStatus = ref<RcloneStatus | null>(null)
const rcloneRemotes = ref<RcloneRemote[]>([])
const backends = ref<BackendTemplate[]>([])
const repositories = ref<Repository[]>([])
const snapshots = ref<Snapshot[]>([])
const insights = ref<InsightSummary | null>(null)
const insightsLoading = ref(false)
let newFormNotifyApplied = false
const staleLoading = ref(false)
const staleForm = reactive<{ defaultHours: number; repositories: Record<string, number | ''> }>({ defaultHours: 48, repositories: {} })
const notificationTemplates = ref<NotificationTemplate[]>([])
const notifications = ref<NotificationChannel[]>([])
const generatedFiles = ref<SavedGeneratedFile[]>([])
const savedScripts = ref<SavedScript[]>([])
const selectedFile = ref<FileSelection | null>(null)
const editingScriptId = ref('')
const editingLegacyFile = ref('')
const scriptHeading = ref<HTMLElement | null>(null)
const repositoryChecks = ref<Record<string, RepositoryCheck>>({})
const activeRepositoryModal = ref<Repository | null>(null)
const importFileInput = ref<HTMLInputElement | null>(null)
const editingNotificationId = ref('')
const snapshotSearch = ref('')
const snapshotPage = ref(1)
const expandedSnapshotIds = ref<Set<string>>(new Set())
const selectedSnapshotIds = ref<Set<string>>(new Set())
const snapshotDeletion = ref<SnapshotDeletion | null>(null)
const snapshotDeleteSubmitting = ref(false)
const snapshotDeleteBusy = computed(() => snapshotDeleteSubmitting.value || !!snapshotDeletion.value && !['succeeded', 'failed'].includes(snapshotDeletion.value.status))
const snapshotTaskMessage = ref('')
const snapshotTaskError = ref('')
let snapshotDeletionTimer: ReturnType<typeof window.setTimeout> | undefined
const activeSettingsSection = ref<SettingSection>('system')
const logEntries = ref<AppLogEntry[]>([])
const logFilters = reactive<AppLogFilters>({ query: '', category: '', status: '' })
let appliedLogFilters = { ...logFilters }
const logCategories = ['security', 'repository', 'snapshot', 'notification', 'settings', 'script', 'system']
const logStatuses = ['success', 'failed', 'started']
const logCursors = ref([0])
const nextLogCursor = ref(0)
const logLoading = ref(false)
const logError = ref('')
const logAutoRefresh = ref(false)
const logVisible = computed(() => authenticated.value && activeView.value === 'settings' && activeSettingsSection.value === 'logs')
let logRequest: AbortController | undefined
let logRefreshTimer: ReturnType<typeof window.setInterval> | undefined

const loginForm = reactive({ username: 'admin', password: '' })
const editingRepository = ref<Repository | null>(null)
const repositoryNameInput = ref<HTMLInputElement | null>(null)
const repositoryForm = reactive(emptyRepositoryForm())
const storages = ref<StorageProfile[]>([])
const editingStorage = ref<StorageProfile | null>(null)
const storageForm = reactive(emptyStorageForm())
const storageNameInput = ref<HTMLInputElement | null>(null)
// Account-level fields live on storage objects; repositories keep bucket/prefix.
const storageAccountFields: Record<string, string[]> = {
  r2: ['r2_account_id', 'r2_s3_api', 'r2_access_key_id', 'r2_secret_access_key'],
  s3: ['s3_endpoint', 's3_region', 's3_access_key_id', 's3_secret_access_key'],
  b2: ['b2_account_id', 'b2_account_key'],
  rclone: ['rclone_remote']
}
const storageSecretFields = ['r2_secret_access_key', 's3_secret_access_key', 'b2_account_key']
const storageBackends = computed(() => backends.value.filter((item) => item.id in storageAccountFields))
const repositoryStorageOptions = computed(() => storages.value.filter((item) => item.backend === repositoryForm.backend))
const repositoryUsesStorage = computed(() => repositoryForm.backend in storageAccountFields)
const repositoryFieldsForForm = computed(() => (activeBackend.value?.fields || []).filter((field) => !(storageAccountFields[repositoryForm.backend] || []).includes(field)))
const storageNames = computed(() => new Map(storages.value.map((item) => [item.id, item.name])))
const keepRepositoryCredentials = computed(() => editingRepository.value?.backend === repositoryForm.backend)
const defaultBuilderForm = {
  repositoryId: '',
  scriptType: 'python',
  secretMode: 'inline',
  restoreMode: false,
  sourceDirsText: '',
  restoreSnapshotId: 'latest',
  restoreTargetDir: '/restore',
  restorePathsText: '',
  tagsText: '',
  excludeExtensionsText: '',
  excludePatternsText: '',
  excludeIfPresentText: '',
  excludeLargerThan: '',
  cron: '0 2 * * *',
  initIfMissing: true,
  excludeCaches: false,
  excludeCloudFiles: false,
  oneFileSystem: false,
  useFsSnapshot: false,
  compression: 'auto',
  uploadLimitKB: 0,
  downloadLimitKB: 0,
  readConcurrency: 0,
  host: '',
  dryRun: false,
  runCheck: false,
  checkReadDataSubset: '',
  keepLast: 15,
  keepDaily: 7,
  keepWeekly: 3,
  keepMonthly: 2,
  keepYearly: 0,
  keepWithin: '',
  prune: true,
  notifyChannelIds: [] as string[],
  notifyOnSuccess: false,
  notifyOnBackupFailed: true,
  notifyOnPruneFailed: true,
  notifyOnPruneSuccess: false,
  notifyOnCheckFailed: true,
  notifyOnUnlock: false
}
const builderForm = reactive({ ...defaultBuilderForm })
const snapshotForm = reactive({ repositoryId: '' })
const recoveryPackForm = reactive({ exportPassword: '', exportPasswordConfirm: '', importPassword: '' })
const notificationForm = reactive({
  name: '',
  type: 'telegram',
  settings: {} as Record<string, string>
})
const passwordForm = reactive({ currentPassword: '', newPassword: '', confirmPassword: '' })

const menuItems: Array<{ key: View; labelKey: string; icon: string }> = [
  { key: 'dashboard', labelKey: 'dashboard', icon: 'dashboard' },
  { key: 'repositories', labelKey: 'repositories', icon: 'database' },
  { key: 'storages', labelKey: 'storages', icon: 'drive' },
  { key: 'builder', labelKey: 'builder', icon: 'code' },
  { key: 'notifications', labelKey: 'notifications', icon: 'bell' },
  { key: 'settings', labelKey: 'settings', icon: 'settings' }
]
const settingsSections: Array<{ key: SettingSection; labelKey: string }> = [
  { key: 'system', labelKey: 'settingsSystem' },
  { key: 'freshness', labelKey: 'settingsFreshness' },
  { key: 'rclone', labelKey: 'settingsRclone' },
  { key: 'recovery', labelKey: 'settingsRecovery' },
  { key: 'password', labelKey: 'settingsPassword' },
  { key: 'logs', labelKey: 'settingsLogs' }
]

const activeTitle = computed(() => t(`app.${menuItems.find((item) => item.key === activeView.value)?.labelKey || 'dashboard'}`))
const activeDescription = computed(() => t(`app.pageDesc_${activeView.value}`))
const repositoryBackendOptions = computed(() => Array.from(new Set(repositories.value.map((item) => item.backend))).sort())
const filteredRepositories = computed(() => {
  const terms = repoQuery.value.trim().toLowerCase().split(/\s+/).filter(Boolean)
  return repositories.value.filter((item) => {
    if (repoBackendFilter.value && item.backend !== repoBackendFilter.value) return false
    if (!terms.length) return true
    const haystack = [item.name, item.backend, item.repoUrl, item.description, storageNames.value.get(item.storageId) || ''].join(' ').toLowerCase()
    return terms.every((term) => haystack.includes(term))
  })
})
const activeBackend = computed(() => backends.value.find((item) => item.id === repositoryForm.backend))
const activeNotificationTemplate = computed(() => notificationTemplates.value.find((item) => item.type === notificationForm.type))
const selectedGeneratedFile = computed(() => {
  const selection = selectedFile.value
  if (!selection) return null
  const files = selection.scriptId ? savedScripts.value.find((item) => item.id === selection.scriptId)?.files : generatedFiles.value
  return files?.find((file) => file.name === selection.name) || null
})
const legacyScriptInputs = computed(() => new Map(generatedFiles.value.map((file) => [file.name, legacyScriptInput(file, generatedFiles.value, repositories.value)])))
const missingScriptNotifications = computed(() => builderForm.notifyChannelIds.filter((id) => !notifications.value.some((item) => item.id === id)))
const activeSnapshotRepository = computed(() => activeRepositoryModal.value || repositories.value.find((item) => item.id === snapshotForm.repositoryId) || null)
const staleHosts = computed(() => (insights.value?.hosts || []).filter((item) => item.stale))
const staleRepositories = computed(() => (insights.value?.repositories || []).filter((item) => item.stale && !item.error))
const repositoryInsights = computed(() => new Map((insights.value?.repositories || []).map((item) => [item.id, item])))
const scriptTypeOptions = computed(() => builderForm.restoreMode ? ['python', 'js', 'sh', 'ps1'] : ['python', 'js', 'sh', 'ps1', 'cron'])
const languageToggleLabel = computed(() => locale.value === 'zh-CN' ? 'EN' : '中')
const languageToggleTitle = computed(() => locale.value === 'zh-CN' ? t('app.switchToEnglish') : t('app.switchToChinese'))
const themeToggleLabel = computed(() => theme.value === 'dark' ? t('app.lightTheme') : t('app.darkTheme'))
const notifyEvents = computed(() => {
  const events: string[] = []
  if (builderForm.notifyOnSuccess) events.push('backup_success')
  if (builderForm.notifyOnBackupFailed) events.push('backup_failed')
  if (builderForm.notifyOnPruneFailed) events.push('forget_prune_failed')
  if (builderForm.notifyOnPruneSuccess) events.push('forget_prune_success')
  if (builderForm.notifyOnCheckFailed && builderForm.runCheck) events.push('check_failed')
  if (builderForm.notifyOnUnlock) events.push('unlock_performed')
  return events
})
const filteredSnapshots = computed(() => {
  const query = snapshotSearch.value.trim().toLowerCase()
  if (!query) return snapshots.value
  const terms = query.split(/\s+/).filter(Boolean)
  return snapshots.value.filter((snapshot) => {
    const haystack = [
      snapshot.id,
      snapshot.shortId || '',
      snapshot.time,
      snapshot.tree || '',
      snapshot.hostname || '',
      snapshot.username || '',
      snapshot.programVersion || '',
      snapshot.parent || '',
      ...(snapshot.tags || []),
      ...snapshot.paths
    ].join(' ').toLowerCase()
    return terms.every((term) => haystack.includes(term))
  })
})
const snapshotPageSize = 20
const snapshotPageCount = computed(() => Math.max(1, Math.ceil(filteredSnapshots.value.length / snapshotPageSize)))
const pagedSnapshots = computed(() => {
  const page = Math.min(snapshotPage.value, snapshotPageCount.value)
  const start = (page - 1) * snapshotPageSize
  return filteredSnapshots.value.slice(start, start + snapshotPageSize)
})
watch(logVisible, (visible) => {
  if (visible) {
    void loadLogPage()
  } else {
    logRequest?.abort()
    logRequest = undefined
    logLoading.value = false
    logEntries.value = []
    logError.value = ''
    logCursors.value = [0]
    nextLogCursor.value = 0
  }
  syncLogAutoRefresh()
})

watch(() => builderForm.restoreMode, (enabled) => {
  if (enabled && builderForm.scriptType === 'cron') {
    builderForm.scriptType = 'python'
  }
})

function routeToView(path: string): View {
  switch (path.replace(/\/+$/, '') || '/') {
    case '/overview':
    case '/':
      return 'dashboard'
    case '/storages':
      return 'storages'
    case '/repositories':
      return 'repositories'
    case '/scripts':
      return 'builder'
    case '/notifications':
      return 'notifications'
    case '/settings':
      return 'settings'
    default:
      return 'dashboard'
  }
}

function viewPath(view: View) {
  switch (view) {
    case 'storages':
      return '/storages'
    case 'repositories':
      return '/repositories'
    case 'builder':
      return '/scripts'
    case 'notifications':
      return '/notifications'
    case 'settings':
      return '/settings'
    default:
      return '/overview'
  }
}

function switchLanguage(value: string) {
  locale.value = value
  localStorage.setItem('urestic.locale', value)
}

function toggleLanguage() {
  switchLanguage(locale.value === 'zh-CN' ? 'en-US' : 'zh-CN')
}

function go(view: View) {
  activeView.value = view
  feedback.value = ''
  errorMessage.value = ''
  repositoryDrawerOpen.value = false
  storageDrawerOpen.value = false
  notificationDrawerOpen.value = false
  const path = viewPath(view)
  if (window.location.pathname !== path) {
    window.history.pushState({ view }, '', path)
  }
}

function setRepoView(value: RepoView) {
  repoView.value = value
  localStorage.setItem('urestic.repoView', value)
}

function applyTheme(value: Theme) {
  document.documentElement.dataset.theme = value
  localStorage.setItem('urestic.theme', value)
}

function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
  applyTheme(theme.value)
}

function parseList(value: string): string[] {
  return Array.from(new Set(value.split(',').map((item) => item.trim()).filter(Boolean)))
}

// Mirrors backend scriptgen.NormalizeSourceDirs; the server stays authoritative.
function sourceDirsError(dirs: string[]): string {
  if (!dirs.length) return t('app.sourceDirsRequired')
  for (const dir of dirs) {
    if (dir.length > 4096 || /[\u0000-\u001f\u007f]/.test(dir)) return t('app.sourceDirsInvalid', { path: dir.slice(0, 60) })
    const absolute = (dir.startsWith('/') && !dir.startsWith('//')) || /^[A-Za-z]:[\\/]/.test(dir) || /^\\\\(?![?.]\\)[^\\]+\\[^\\]+/.test(dir)
    if (!absolute) return t('app.sourceDirsNotAbsolute', { path: dir })
    if (dir.split(/[\\/]/).includes('..')) return t('app.sourceDirsDotDot', { path: dir })
  }
  return ''
}

const cronMonths = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec']
const cronDays = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat']
const cronLimits: Array<[number, number]> = [[0, 59], [0, 23], [1, 31], [1, 12], [0, 7]]

// Mirrors backend scriptgen.NormalizeCron.
function cronValid(expression: string): boolean {
  const value = expression.trim().replace(/\s+/g, ' ')
  if (!value) return true
  if (value.startsWith('@')) return ['@yearly', '@annually', '@monthly', '@weekly', '@daily', '@midnight', '@hourly'].includes(value.toLowerCase())
  const fields = value.split(' ')
  if (fields.length !== 5) return false
  const number = (text: string, index: number) => {
    const names = index === 3 ? cronMonths : index === 4 ? cronDays : []
    const named = names.indexOf(text.toLowerCase())
    if (named >= 0) return index === 3 ? named + 1 : named
    if (!/^\d+$/.test(text)) return NaN
    const n = Number(text)
    return n >= cronLimits[index][0] && n <= cronLimits[index][1] ? n : NaN
  }
  return fields.every((field, index) => field.split(',').every((part) => {
    if (!part) return false
    const [base, step, ...rest] = part.split('/')
    if (rest.length || (step !== undefined && !(/^\d+$/.test(step) && Number(step) >= 1 && Number(step) <= cronLimits[index][1]))) return false
    if (base === '*') return true
    const [low, high, ...extra] = base.split('-')
    if (extra.length) return false
    const lowValue = number(low, index)
    if (Number.isNaN(lowValue)) return false
    if (high === undefined) return true
    const highValue = number(high, index)
    return !Number.isNaN(highValue) && lowValue <= highValue
  }))
}

function scriptOptionsError(): string {
  const tags = parseList(builderForm.tagsText)
  const badTag = tags.find((tag) => /[",\u0000-\u001f\u007f]/.test(tag) || tag.length > 128)
  if (badTag) return t('app.tagInvalid', { tag: badTag })
  if (!builderForm.restoreMode && builderForm.scriptType === 'cron' && !cronValid(builderForm.cron)) return t('app.cronInvalid', { cron: builderForm.cron })
  if (builderForm.keepWithin.trim() && !/^(\d+[ymdh])+$/.test(builderForm.keepWithin.trim())) return t('app.keepWithinInvalid', { value: builderForm.keepWithin })
  if (builderForm.host.trim() && (/\s/.test(builderForm.host.trim()) || builderForm.host.trim().startsWith('-'))) return t('app.hostInvalid', { host: builderForm.host })
  if (builderForm.excludeLargerThan.trim() && !/^\d+[kKmMgGtT]?$/.test(builderForm.excludeLargerThan.trim())) return t('app.excludeLargerThanInvalid', { value: builderForm.excludeLargerThan })
  if (builderForm.runCheck && builderForm.checkReadDataSubset.trim() && !/^(\d+(\.\d+)?%|\d+\/\d+|\d+[kKmMgGtT])$/.test(builderForm.checkReadDataSubset.trim())) return t('app.checkSubsetInvalid', { value: builderForm.checkReadDataSubset })
  return ''
}

function formatBytes(value?: number): string {
  if (value === undefined || value === null || Number.isNaN(value)) return '-'
  let size = value
  for (const unit of ['B', 'KiB', 'MiB', 'GiB', 'TiB']) {
    if (size < 1024 || unit === 'TiB') return `${size.toFixed(unit === 'B' ? 0 : 2)} ${unit}`
    size /= 1024
  }
  return '-'
}

function formatAge(hours: number): string {
  if (hours < 1) return t('app.ageMinutes', { count: Math.max(1, Math.round(hours * 60)) })
  if (hours < 48) return t('app.ageHours', { count: Math.round(hours) })
  return t('app.ageDays', { count: Math.round(hours / 24) })
}

function usageText(item: RepositoryInsight): string {
  if (item.stats) {
    const ratio = item.stats.compressionRatio ? ` · ${item.stats.compressionRatio.toFixed(2)}×` : ''
    return `${formatBytes(item.stats.totalSize)}${ratio}`
  }
  return item.error || item.statsError ? t('app.queryFailed') : '-'
}

function lastBackupText(item: RepositoryInsight): string {
  if (item.error) return t('app.queryFailed')
  if (!item.lastBackup) return t('app.noSnapshotsYet')
  return `${formatAge(item.ageHours)} · ${t('app.snapshotCountShort', { count: item.snapshotCount })}`
}

// New scripts preselect every Telegram channel; saved scripts keep their own choice.
function defaultNotifyChannelIds(): string[] {
  return notifications.value.filter((item) => item.type === 'telegram').map((item) => item.id)
}

function backendClass(backend: string) {
  return `backend-${backend}`
}

function selectGeneratedFile(file: GeneratedFile, scriptId = '') {
  selectedFile.value = { scriptId, name: file.name }
}

function selectFallbackFile() {
  const script = savedScripts.value[0]
  if (script?.files[0]) selectGeneratedFile(script.files[0], script.id)
  else if (generatedFiles.value[0]) selectGeneratedFile(generatedFiles.value[0])
  else selectedFile.value = null
}

function formatDate(value?: string) {
  if (!value) return '-'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

function checkClass(item: Repository) {
  const status = repositoryChecks.value[item.id]?.status
  return status ? `check-${status}` : 'check-unknown'
}

function checkText(item: Repository) {
  const check = repositoryChecks.value[item.id]
  if (!check) return t('app.notChecked')
  return check.message
}

const browserScriptKeys = ['urestic.savedScripts', 'urestic.generatedFiles']
let fileSaveTimer: ReturnType<typeof window.setTimeout> | undefined
let pendingFileSave: (FileSelection & { content: string }) | undefined

async function loadServerScripts() {
  const result = await listScripts()
  const old = selectedFile.value
  savedScripts.value = (result.items ?? []).map((item) => ({ ...item, input: scriptInput(item.input) }))
  generatedFiles.value = (result.legacyFiles ?? []).map((file) => ({ ...file, savedAt: '' }))
  if (!old || !selectedGeneratedFile.value) selectFallbackFile()
}

// Older versions kept scripts only in this browser. Upload them once; the server
// keeps any existing record, so retrying or migrating a second browser is safe.
async function migrateLocalScripts() {
  let scripts: unknown[] = []
  let legacy: GeneratedFile[] = []
  try { scripts = readSavedScripts(JSON.parse(localStorage.getItem(browserScriptKeys[0]) || '[]')) } catch { /* ignore corrupt data */ }
  try { legacy = readLegacyFiles(JSON.parse(localStorage.getItem(browserScriptKeys[1]) || '[]')).map(({ name, language, content }) => ({ name, language, content })) } catch { /* ignore corrupt data */ }
  if (!scripts.length && !legacy.length) {
    browserScriptKeys.forEach((key) => localStorage.removeItem(key))
    return
  }
  const result = await migrateBrowserScripts(scripts, legacy)
  browserScriptKeys.forEach((key) => localStorage.removeItem(key))
  if (result.imported || result.legacyImported) feedback.value = t('app.browserScriptsMigrated', { count: result.imported + result.legacyImported })
}

function selectedServerId(selection: FileSelection) {
  return selection.scriptId || 'legacy'
}

function updateGeneratedFileContent(content: string) {
  const selection = selectedFile.value
  if (!selection) return
  const savedAt = new Date().toISOString()
  if (selection.scriptId) {
    savedScripts.value = savedScripts.value.map((item) => item.id === selection.scriptId ? {
      ...item, savedAt, files: item.files.map((file) => file.name === selection.name ? { ...file, content } : file)
    } : item)
  } else {
    generatedFiles.value = generatedFiles.value.map((file) => file.name === selection.name ? { ...file, content, savedAt } : file)
  }
  // Debounce typing so each keystroke does not become a separate server write.
  if (pendingFileSave && (pendingFileSave.scriptId !== selection.scriptId || pendingFileSave.name !== selection.name)) void flushFileSave()
  pendingFileSave = { ...selection, content }
  if (fileSaveTimer) window.clearTimeout(fileSaveTimer)
  fileSaveTimer = window.setTimeout(() => void flushFileSave(), 600)
}

async function flushFileSave() {
  if (fileSaveTimer) window.clearTimeout(fileSaveTimer)
  fileSaveTimer = undefined
  const change = pendingFileSave
  pendingFileSave = undefined
  if (!change) return
  try {
    await updateScriptFile(selectedServerId(change), change.name, change.content)
  } catch (error) {
    errorMessage.value = t('app.scriptFileSaveFailed', { message: error instanceof Error ? error.message : String(error) })
  }
}

async function deleteGeneratedFile(file: GeneratedFile) {
  try {
    await deleteLegacyScriptFile(file.name)
    generatedFiles.value = generatedFiles.value.filter((item) => item.name !== file.name)
    if (!selectedGeneratedFile.value) selectFallbackFile()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  }
}

async function deleteSavedScript(item: SavedScript) {
  if (!window.confirm(t('app.confirmDeleteSavedScript'))) return
  try {
    await deleteScript(item.id)
    savedScripts.value = savedScripts.value.filter((script) => script.id !== item.id)
    if (editingScriptId.value === item.id) resetScriptEditor()
    if (!selectedGeneratedFile.value) selectFallbackFile()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  }
}

async function clearGeneratedFiles() {
  if (!window.confirm(t('app.confirmClearSavedScripts'))) return
  try {
    await clearScripts()
    savedScripts.value = []
    generatedFiles.value = []
    resetScriptEditor()
    selectFallbackFile()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  }
}

function snapshotMatchesExpanded(snapshot: Snapshot) {
  return expandedSnapshotIds.value.has(snapshot.id)
}

function toggleSnapshotExpanded(snapshot: Snapshot) {
  const next = new Set(expandedSnapshotIds.value)
  if (next.has(snapshot.id)) {
    next.delete(snapshot.id)
  } else {
    next.add(snapshot.id)
  }
  expandedSnapshotIds.value = next
}

function setSnapshotSearch(value: string) {
  snapshotSearch.value = value
  snapshotPage.value = 1
}

function changeSnapshotPage(delta: number) {
  snapshotPage.value = Math.min(snapshotPageCount.value, Math.max(1, snapshotPage.value + delta))
}

const bootCacheKey = 'urestic.boot'

// The last first-screen payload is kept per tab (no secrets: the API already
// masks them) so a reload paints immediately while fresh data loads.
function readBootCache(): BootstrapData | null {
  try {
    const value = JSON.parse(sessionStorage.getItem(bootCacheKey) || 'null') as BootstrapData | null
    return value && Array.isArray(value.repositories) ? value : null
  } catch {
    return null
  }
}

function applyBootstrap(data: BootstrapData) {
  authUser.value = data.user
  systemInfo.value = data.system
  backends.value = data.backends || []
  notificationTemplates.value = data.notificationTemplates || []
  repositories.value = data.repositories || []
  storages.value = data.storages || []
  notifications.value = data.notifications || []
  if (data.insights) insights.value = data.insights
  if (!editingRepository.value && !repositoryForm.storageId) repositoryForm.storageId = defaultStorageId(repositoryForm.backend)
  if (!editingScriptId.value && !editingLegacyFile.value && !builderForm.repositoryId && repositories.value[0]) {
    builderForm.repositoryId = repositories.value[0].id
  }
}

function clearSession() {
  sessionStorage.removeItem(bootCacheKey)
  authenticated.value = false
  authUser.value = null
}

async function initializeAuth() {
  const cached = readBootCache()
  if (cached) {
    applyBootstrap(cached)
    authenticated.value = true
    authChecked.value = true
    syncing.value = true
  }
  try {
    await loadData()
    authenticated.value = true
  } catch (error) {
    if (error instanceof ApiRequestError && error.status === 401) {
      clearSession()
      return
    }
    throw error
  } finally {
    syncing.value = false
  }
}

async function submitLogin() {
  pending.value = 'login'
  errorMessage.value = ''
  try {
    const result = await loginAdmin(loginForm.username, loginForm.password)
    authUser.value = result.user
    authenticated.value = true
    loginForm.password = ''
    await loadData()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function logout() {
  await logoutAdmin()
  resetRepositoryForm()
  clearSession()
}

// One request for the first screen; scripts and the overview follow without
// blocking it, and rclone details load only when their settings tab opens.
async function loadData() {
  loading.value = true
  try {
    const data = await getBootstrap()
    applyBootstrap(data)
    sessionStorage.setItem(bootCacheKey, JSON.stringify(data))
    // Preselect Telegram once for a fresh form; later reloads keep the user's choice.
    if (!newFormNotifyApplied && !editingScriptId.value && !editingLegacyFile.value) {
      newFormNotifyApplied = true
      if (builderForm.notifyChannelIds.length === 0) builderForm.notifyChannelIds = defaultNotifyChannelIds()
    }
    if (!data.insights) void refreshInsights()
    else if (data.insights.refreshing) void refreshInsights(false, true)
  } finally {
    loading.value = false
  }
  void loadScripts()
  if (activeView.value === 'settings' && activeSettingsSection.value === 'rclone') void loadRcloneInfo()
}

async function loadScripts() {
  scriptsLoading.value = true
  try {
    await migrateLocalScripts().catch((error) => { errorMessage.value = t('app.browserScriptsMigrationFailed', { message: error instanceof Error ? error.message : String(error) }) })
    await loadServerScripts().catch((error) => { errorMessage.value = error instanceof Error ? error.message : String(error) })
  } finally {
    scriptsLoading.value = false
  }
}

let rcloneLoaded = false
async function loadRcloneInfo(force = false) {
  if (rcloneLoaded && !force) return
  rcloneLoaded = true
  try {
    const [status, remotes] = await Promise.all([getRcloneStatus(), listRcloneRemotes()])
    rcloneStatus.value = status
    rcloneRemotes.value = remotes
  } catch (error) {
    rcloneLoaded = false
    errorMessage.value = error instanceof Error ? error.message : String(error)
  }
}

let insightsPollTimer: number | undefined

// The server answers instantly with its last overview and rebuilds in the
// background; while it reports refreshing, poll quietly for the new result.
async function refreshInsights(force = false, quiet = false) {
  if (insightsPollTimer) {
    window.clearTimeout(insightsPollTimer)
    insightsPollTimer = undefined
  }
  if (!quiet) insightsLoading.value = true
  try {
    const result = await getInsights(force)
    insights.value = result
    if (result.refreshing && authenticated.value) {
      insightsPollTimer = window.setTimeout(() => { void refreshInsights(false, true) }, 4000)
    }
  } catch (error) {
    if (!quiet && !errorMessage.value) {
      errorMessage.value = error instanceof Error ? error.message : String(error)
    }
  } finally {
    if (!quiet) insightsLoading.value = false
  }
}

async function loadStaleSettings() {
  // Inputs stay disabled until this resolves, so a late response can never
  // overwrite what the user has already typed.
  staleLoading.value = true
  try {
    const settings = await getStaleSettings()
    staleForm.defaultHours = settings.defaultHours
    staleForm.repositories = Object.fromEntries(repositories.value.map((item) => [item.id, settings.repositories[item.id] ?? '']))
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    staleLoading.value = false
  }
}

async function submitStaleSettings() {
  pending.value = 'stale-settings'
  errorMessage.value = ''
  feedback.value = ''
  try {
    const payload: StaleSettings = { defaultHours: Number(staleForm.defaultHours), repositories: {} }
    for (const [id, hours] of Object.entries(staleForm.repositories)) {
      if (hours !== '' && Number(hours) > 0) payload.repositories[id] = Number(hours)
    }
    await saveStaleSettings(payload)
    feedback.value = t('app.staleSettingsSaved')
    void refreshInsights(true)
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function refreshRcloneStatus() {
  pending.value = 'rclone-status'
  errorMessage.value = ''
  feedback.value = ''
  try {
    rcloneStatus.value = await getRcloneStatus()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function updateRclone() {
  pending.value = 'rclone-update'
  errorMessage.value = ''
  feedback.value = ''
  try {
    const result = await updateRcloneBinary()
    rcloneStatus.value = result.status
    feedback.value = result.output || t('app.rcloneUpdated')
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function copyHostRcloneConfig() {
  pending.value = 'rclone-import'
  errorMessage.value = ''
  feedback.value = ''
  try {
    const result = await importRcloneConfig()
    rcloneStatus.value = result.status
    rcloneRemotes.value = await listRcloneRemotes()
    feedback.value = result.createdEmpty ? t('app.rcloneEmptyCreated') : t('app.rcloneConfigCopied')
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function refreshRcloneRemotes() {
  pending.value = 'rclone-remotes'
  errorMessage.value = ''
  feedback.value = ''
  try {
    rcloneRemotes.value = await listRcloneRemotes()
    feedback.value = t('app.rcloneRemotesRefreshed')
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function refresh() {
  errorMessage.value = ''
  feedback.value = ''
  try {
    await loadData()
    if (activeView.value === 'settings' && activeSettingsSection.value === 'rclone') await loadRcloneInfo(true)
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  }
}

function emptyRepositoryForm(backend = 'r2') {
  return { name: '', backend, storageId: '', repoUrl: '', password: '', description: '', variables: {} as Record<string, string> }
}

function emptyStorageForm(backend = 'r2') {
  return { name: '', backend, description: '', variables: {} as Record<string, string> }
}

// The only storage of the chosen type is preselected; with several the user picks.
function defaultStorageId(backend: string) {
  const options = storages.value.filter((item) => item.backend === backend)
  return options.length === 1 ? options[0].id : ''
}

function editStorage(item: StorageProfile) {
  editingStorage.value = item
  Object.assign(storageForm, emptyStorageForm(item.backend), {
    name: item.name, description: item.description,
    variables: Object.fromEntries(Object.entries(item.variables).filter(([key]) => !storageSecretFields.includes(key)))
  })
  feedback.value = ''
  errorMessage.value = ''
  storageDrawerOpen.value = true
  void nextTick(() => storageNameInput.value?.focus())
}

function openNewStorage() {
  resetStorageForm()
  storageDrawerOpen.value = true
  void nextTick(() => storageNameInput.value?.focus())
}

function closeStorageDrawer() {
  storageDrawerOpen.value = false
  resetStorageForm()
}

function resetStorageForm() {
  editingStorage.value = null
  Object.assign(storageForm, emptyStorageForm())
}

function changeStorageBackend(backend: string) {
  storageForm.backend = backend
  storageForm.variables = {}
}

async function submitStorage() {
  if (pending.value === 'storage') return
  pending.value = 'storage'
  errorMessage.value = ''
  feedback.value = ''
  try {
    const id = editingStorage.value?.id
    const payload = { ...storageForm, variables: { ...storageForm.variables } }
    const saved = id ? await updateStorage(id, payload) : await createStorage(payload)
    storages.value = id ? storages.value.map((item) => item.id === id ? saved : item) : [...storages.value, saved]
    if (!repositoryForm.storageId && saved.backend === repositoryForm.backend) repositoryForm.storageId = saved.id
    resetStorageForm()
    storageDrawerOpen.value = false
    feedback.value = t('app.storageSaved')
    if (id) void refreshInsights(true)
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function deleteStorage(item: StorageProfile) {
  if (item.repositoryCount > 0) {
    errorMessage.value = t('app.storageInUse', { count: item.repositoryCount })
    return
  }
  if (!window.confirm(t('app.confirmDeleteStorage', { name: item.name }))) return
  try {
    await removeStorage(item.id)
    storages.value = storages.value.filter((storage) => storage.id !== item.id)
    if (editingStorage.value?.id === item.id) resetStorageForm()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  }
}

function editableRepositoryVariables(item: Repository) {
  return Object.fromEntries(Object.entries(item.variables).filter(([key, value]) => !item.secretFields?.includes(key) && value !== '********'))
}

function editRepository(item: Repository) {
  editingRepository.value = item
  Object.assign(repositoryForm, emptyRepositoryForm(item.backend), {
    name: item.name, repoUrl: item.repoUrl, description: item.description, storageId: item.storageId || '',
    variables: editableRepositoryVariables(item)
  })
  feedback.value = ''
  errorMessage.value = ''
  repositoryDrawerOpen.value = true
  void nextTick(() => repositoryNameInput.value?.focus())
}

function openNewRepository() {
  resetRepositoryForm()
  repositoryDrawerOpen.value = true
  void nextTick(() => repositoryNameInput.value?.focus())
}

function closeRepositoryDrawer() {
  repositoryDrawerOpen.value = false
  resetRepositoryForm()
}

function resetRepositoryForm() {
  editingRepository.value = null
  Object.assign(repositoryForm, emptyRepositoryForm(), { storageId: defaultStorageId('r2') })
}

function changeRepositoryBackend(backend: string) {
  repositoryForm.backend = backend
  repositoryForm.variables = keepRepositoryCredentials.value && editingRepository.value ? editableRepositoryVariables(editingRepository.value) : {}
  repositoryForm.storageId = keepRepositoryCredentials.value && editingRepository.value ? editingRepository.value.storageId || '' : defaultStorageId(backend)
  repositoryForm.password = ''
  if (backend === 'rclone' && !keepRepositoryCredentials.value) repositoryForm.repoUrl = 'rclone:<remote>:<path>'
}

async function submitRepository() {
  if (pending.value === 'repository') return
  pending.value = 'repository'
  errorMessage.value = ''
  feedback.value = ''
  try {
    const id = editingRepository.value?.id
    const payload = { ...repositoryForm, variables: { ...repositoryForm.variables } }
    const saved = id ? await updateRepository(id, payload) : await createRepository(payload)
    repositories.value = id ? repositories.value.map((item) => item.id === id ? saved : item) : [saved, ...repositories.value]
    if (!builderForm.repositoryId && !editingScriptId.value && !editingLegacyFile.value) builderForm.repositoryId = saved.id
    if (id) delete repositoryChecks.value[id]
    resetRepositoryForm()
    repositoryDrawerOpen.value = false
    feedback.value = t('app.repositorySaved')
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function deleteRepository(item: Repository) {
  if (!window.confirm(t('app.confirmDeleteRepository'))) return
  await removeRepository(item.id)
  if (editingRepository.value?.id === item.id) resetRepositoryForm()
  repositories.value = repositories.value.filter((repository) => repository.id !== item.id)
  if (builderForm.repositoryId === item.id) builderForm.repositoryId = ''
  if (activeRepositoryModal.value?.id === item.id) {
    activeRepositoryModal.value = null
    snapshots.value = []
  }
}

async function openRepositorySnapshots(repository: Repository) {
  if (snapshotDeleteBusy.value) return
  activeRepositoryModal.value = repository
  selectedSnapshotIds.value = new Set()
  snapshotTaskMessage.value = ''
  snapshotTaskError.value = ''
  snapshotDeletion.value = null
  snapshotSearch.value = ''
  snapshotPage.value = 1
  expandedSnapshotIds.value = new Set()
  try {
    const job = await latestSnapshotDeletion(repository.id)
    if (job) {
      snapshotDeletion.value = job
      sessionStorage.setItem('urestic.snapshotDeletion', JSON.stringify(job))
      if (snapshotDeleteBusy.value) { void pollSnapshotDeletion(); return }
    }
  } catch (error) {
    snapshotTaskError.value = error instanceof Error ? error.message : String(error)
    return
  }
  await querySnapshots(repository.id)
}

function closeRepositorySnapshots() {
  if (snapshotDeleteBusy.value) return
  activeRepositoryModal.value = null
}

async function detectRepository(repository: Repository) {
  pending.value = `detect-repository-${repository.id}`
  errorMessage.value = ''
  feedback.value = ''
  repositoryChecks.value = {
    ...repositoryChecks.value,
    [repository.id]: { status: 'checking', message: t('app.checking') }
  }
  try {
    const items = await listSnapshots(repository.id)
    repositoryChecks.value = {
      ...repositoryChecks.value,
      [repository.id]: {
        status: 'valid',
        message: t('app.validSnapshotCount', { count: items.length }),
        count: items.length,
        checkedAt: new Date().toISOString()
      }
    }
    feedback.value = t('app.repositoryDetected', { name: repository.name })
  } catch (error) {
    repositoryChecks.value = {
      ...repositoryChecks.value,
      [repository.id]: {
        status: 'invalid',
        message: error instanceof Error ? error.message : String(error),
        checkedAt: new Date().toISOString()
      }
    }
  } finally {
    pending.value = ''
  }
}

async function detectAllRepositories() {
  if (repositories.value.length === 0) return
  pending.value = 'detect-all'
  errorMessage.value = ''
  feedback.value = ''
  const checking = { ...repositoryChecks.value }
  for (const repository of repositories.value) {
    checking[repository.id] = { status: 'checking', message: t('app.checking') }
  }
  repositoryChecks.value = checking
  try {
    const results = await Promise.all(repositories.value.map(async (repository) => {
      try {
        const items = await listSnapshots(repository.id)
        return [repository.id, {
          status: 'valid',
          message: t('app.validSnapshotCount', { count: items.length }),
          count: items.length,
          checkedAt: new Date().toISOString()
        } satisfies RepositoryCheck] as const
      } catch (error) {
        return [repository.id, {
          status: 'invalid',
          message: error instanceof Error ? error.message : String(error),
          checkedAt: new Date().toISOString()
        } satisfies RepositoryCheck] as const
      }
    }))
    repositoryChecks.value = { ...repositoryChecks.value, ...Object.fromEntries(results) }
    feedback.value = t('app.repositoryDetectionDone')
  } finally {
    pending.value = ''
  }
}

function setSettingsSection(section: SettingSection) {
  activeSettingsSection.value = section
}

watch(() => activeSettingsSection.value, (section) => {
  if (section === 'freshness') void loadStaleSettings()
  if (section === 'rclone' && authenticated.value) void loadRcloneInfo()
}, { immediate: true })

// Keep the per-tab first-screen cache in step with edits made on this page.
watch([repositories, storages, notifications, insights], () => {
  if (!authenticated.value || !systemInfo.value || !authUser.value) return
  const data: BootstrapData = {
    user: authUser.value, system: systemInfo.value, backends: backends.value, notificationTemplates: notificationTemplates.value,
    repositories: repositories.value, storages: storages.value, notifications: notifications.value, insights: insights.value
  }
  sessionStorage.setItem(bootCacheKey, JSON.stringify(data))
})

async function loadLogPage(cursors = logCursors.value, filters = appliedLogFilters) {
  if (logLoading.value) return
  const request = new AbortController()
  logRequest = request
  logLoading.value = true
  logError.value = ''
  try {
    const page = await listAppLogs(filters, cursors[cursors.length - 1], request.signal)
    if (request.signal.aborted) return
    logEntries.value = page.items
    logCursors.value = cursors
    nextLogCursor.value = page.nextBeforeId ?? 0
    appliedLogFilters = filters
  } catch (error) {
    if (request.signal.aborted) return
    const message = error instanceof Error ? error.message : String(error)
    if (error instanceof ApiRequestError && error.status === 401) {
      clearSession()
      errorMessage.value = message
    } else {
      logError.value = message
    }
  } finally {
    if (logRequest === request) {
      logRequest = undefined
      logLoading.value = false
    }
  }
}

function syncLogAutoRefresh() {
  if (logRefreshTimer) {
    window.clearInterval(logRefreshTimer)
    logRefreshTimer = undefined
  }
  if (logAutoRefresh.value && logVisible.value) {
    logRefreshTimer = window.setInterval(() => {
      if (logCursors.value.length === 1) void loadLogPage()
    }, 5000)
  }
}

function resetScriptEditor() {
  editingScriptId.value = ''
  editingLegacyFile.value = ''
  Object.assign(builderForm, defaultBuilderForm, { repositoryId: repositories.value[0]?.id || '', notifyChannelIds: defaultNotifyChannelIds() })
}

function applyScriptInput(input: ScriptGenerateInput) {
  const { options, retention, restore, notify } = input
  Object.assign(builderForm, {
    repositoryId: repositories.value.some((item) => item.id === input.repositoryId) ? input.repositoryId : '',
    scriptType: input.scriptType, restoreMode: input.mode === 'restore', secretMode: input.secretMode,
    sourceDirsText: input.sourceDirs.join(', '), tagsText: input.tags.join(', '), cron: input.cron || defaultBuilderForm.cron,
    restoreSnapshotId: restore.snapshotId, restoreTargetDir: restore.targetDir, restorePathsText: restore.includePaths.join(', '),
    ...retention,
    initIfMissing: options.initIfMissing, excludePatternsText: options.excludePatterns.join(', '),
    excludeExtensionsText: options.excludeExtensions.join(', '), excludeIfPresentText: options.excludeIfPresent.join(', '),
    excludeLargerThan: options.excludeLargerThan, excludeCaches: options.excludeCaches, excludeCloudFiles: options.excludeCloudFiles,
    oneFileSystem: options.oneFileSystem, useFsSnapshot: options.useFsSnapshot, compression: options.compression,
    uploadLimitKB: options.uploadLimitKB, downloadLimitKB: options.downloadLimitKB, readConcurrency: options.readConcurrency,
    host: options.host, dryRun: options.dryRun,
    runCheck: options.runCheck === true, checkReadDataSubset: options.checkReadDataSubset || '',
    notifyChannelIds: notify.enabled ? [...notify.channelIds] : [],
    notifyOnSuccess: notify.enabled ? notify.events.includes('backup_success') : defaultBuilderForm.notifyOnSuccess,
    notifyOnBackupFailed: notify.enabled ? notify.events.includes('backup_failed') : defaultBuilderForm.notifyOnBackupFailed,
    notifyOnPruneFailed: notify.enabled ? notify.events.includes('forget_prune_failed') : defaultBuilderForm.notifyOnPruneFailed,
    notifyOnPruneSuccess: notify.enabled ? notify.events.includes('forget_prune_success') : defaultBuilderForm.notifyOnPruneSuccess,
    notifyOnCheckFailed: notify.enabled ? notify.events.includes('check_failed') : defaultBuilderForm.notifyOnCheckFailed,
    notifyOnUnlock: notify.enabled ? notify.events.includes('unlock_performed') : defaultBuilderForm.notifyOnUnlock
  })
  errorMessage.value = ''
  feedback.value = ''
  void nextTick(() => scriptHeading.value?.focus())
}

function editSavedScript(item: SavedScript) {
  editingScriptId.value = item.id
  editingLegacyFile.value = ''
  applyScriptInput(item.input)
  selectGeneratedFile(item.files[0], item.id)
}

function editLegacyScript(file: SavedGeneratedFile) {
  const input = legacyScriptInputs.value.get(file.name)
  if (!input) return
  editingScriptId.value = ''
  editingLegacyFile.value = file.name
  applyScriptInput(input)
  selectGeneratedFile(file)
}

async function submitGenerate() {
  if (pending.value === 'generate') return
  const sourceDirs = builderForm.restoreMode ? [] : parseList(builderForm.sourceDirsText)
  const invalid = (builderForm.restoreMode ? '' : sourceDirsError(sourceDirs)) || scriptOptionsError()
  if (invalid) {
    feedback.value = ''
    errorMessage.value = invalid
    return
  }
  const id = editingScriptId.value
  const update = !!id
  if (update && !window.confirm(t('app.confirmRegenerateScript'))) return
  pending.value = 'generate'
  errorMessage.value = ''
  feedback.value = ''
  try {
    const selectedChannels = builderForm.notifyChannelIds.filter((id) => notifications.value.some((item) => item.id === id))
    const includeNotify = !builderForm.restoreMode && builderForm.scriptType !== 'cron' && selectedChannels.length > 0
    const input: ScriptGenerateInput = {
      repositoryId: builderForm.repositoryId,
      scriptType: builderForm.restoreMode && builderForm.scriptType === 'cron' ? 'python' : builderForm.scriptType,
      secretMode: builderForm.secretMode,
      mode: builderForm.restoreMode ? 'restore' : 'backup',
      sourceDirs,
      tags: parseList(builderForm.tagsText),
      cron: !builderForm.restoreMode && builderForm.scriptType === 'cron' ? builderForm.cron : '',
      options: {
        initIfMissing: builderForm.initIfMissing,
        excludePatterns: parseList(builderForm.excludePatternsText),
        excludeExtensions: parseList(builderForm.excludeExtensionsText),
        excludeIfPresent: parseList(builderForm.excludeIfPresentText),
        excludeLargerThan: builderForm.excludeLargerThan,
        excludeCaches: builderForm.excludeCaches,
        excludeCloudFiles: builderForm.excludeCloudFiles,
        oneFileSystem: builderForm.oneFileSystem,
        useFsSnapshot: builderForm.useFsSnapshot,
        compression: builderForm.compression,
        uploadLimitKB: Number(builderForm.uploadLimitKB) || 0,
        downloadLimitKB: Number(builderForm.downloadLimitKB) || 0,
        readConcurrency: Number(builderForm.readConcurrency) || 0,
        host: builderForm.host,
        dryRun: builderForm.dryRun,
        runCheck: builderForm.runCheck,
        checkReadDataSubset: builderForm.runCheck ? builderForm.checkReadDataSubset : ''
      },
      retention: {
        keepLast: Number(builderForm.keepLast) || 0,
        keepDaily: Number(builderForm.keepDaily) || 0,
        keepWeekly: Number(builderForm.keepWeekly) || 0,
        keepMonthly: Number(builderForm.keepMonthly) || 0,
        keepYearly: Number(builderForm.keepYearly) || 0,
        keepWithin: builderForm.keepWithin,
        prune: builderForm.prune
      },
      restore: {
        snapshotId: builderForm.restoreSnapshotId,
        targetDir: builderForm.restoreTargetDir,
        includePaths: parseList(builderForm.restorePathsText)
      },
      notify: {
        enabled: includeNotify,
        channel: '',
        channelIds: includeNotify ? selectedChannels : [],
        events: includeNotify ? notifyEvents.value : []
      }
    }
    await flushFileSave()
    const saved = await saveScript(input, id)
    const item: SavedScript = { ...saved, input: scriptInput(saved.input) }
    savedScripts.value = [item, ...savedScripts.value.filter((script) => script.id !== item.id)]
    selectGeneratedFile(item.files[0], item.id)
    editingScriptId.value = ''
    editingLegacyFile.value = ''
    feedback.value = t(update ? 'app.savedScriptUpdated' : 'app.copied')
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function querySnapshots(repositoryId = snapshotForm.repositoryId) {
  if (!repositoryId) return
  snapshotForm.repositoryId = repositoryId
  pending.value = 'snapshots'
  errorMessage.value = ''
  feedback.value = ''
  try {
    snapshots.value = await listSnapshots(repositoryId)
    const available = new Set(snapshots.value.map((item) => item.id))
    selectedSnapshotIds.value = new Set([...selectedSnapshotIds.value].filter((id) => available.has(id)))
    snapshotPage.value = 1
  } catch (error) {
    snapshots.value = []
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

function toggleSnapshotSelection(id: string) {
  const selected = new Set(selectedSnapshotIds.value)
  if (selected.has(id)) selected.delete(id)
  else selected.add(id)
  selectedSnapshotIds.value = selected
}

function selectFilteredSnapshots() {
  selectedSnapshotIds.value = new Set([...selectedSnapshotIds.value, ...filteredSnapshots.value.map((item) => item.id)])
}

async function pollSnapshotDeletion() {
  const job = snapshotDeletion.value
  if (!job) return
  try {
    const result = await getSnapshotDeletion(job.id)
    snapshotDeletion.value = result
    snapshotTaskError.value = ''
    snapshotTaskMessage.value = t(`app.snapshotTask_${result.status}`, { count: result.count })
    if (result.status === 'succeeded' || result.status === 'failed') {
      sessionStorage.removeItem('urestic.snapshotDeletion')
      if (result.message) snapshotTaskError.value = result.message
      // Forget may have succeeded even when prune failed. Always read the actual list.
      try {
        const items = await listSnapshots(result.repositoryId)
        if (snapshotForm.repositoryId === result.repositoryId) {
          snapshots.value = items
          selectedSnapshotIds.value = new Set()
          snapshotPage.value = Math.min(snapshotPage.value, snapshotPageCount.value)
        }
      } catch (error) {
        snapshotTaskError.value += ` ${error instanceof Error ? error.message : String(error)}`
      }
      return
    }
  } catch (error) {
    snapshotTaskError.value = error instanceof Error ? error.message : String(error)
    if (error instanceof ApiRequestError && error.status === 404) {
      snapshotDeletion.value = null
      sessionStorage.removeItem('urestic.snapshotDeletion')
      return
    }
  }
  snapshotDeletionTimer = window.setTimeout(() => void pollSnapshotDeletion(), 2000)
}

async function deleteSnapshot(snapshot: Snapshot) {
  await deleteSnapshotSelection([snapshot.id])
}

async function deleteSnapshotSelection(ids = [...selectedSnapshotIds.value], clearAll = false) {
  const repository = activeSnapshotRepository.value
  if (!repository || snapshotDeleteBusy.value || !ids.length) return
  clearAll = clearAll || ids.length === snapshots.value.length
  if (!window.confirm(t(clearAll ? 'app.confirmClearSnapshots' : 'app.confirmDeleteSnapshots', { name: repository.name, count: ids.length }))) return
  let confirmation = ''
  if (clearAll) {
    const value = window.prompt(t('app.typeRepositoryName', { name: repository.name }))
    if (value === null) return
    if (value !== repository.name) {
      snapshotTaskError.value = t('app.repositoryNameMismatch')
      return
    }
    confirmation = value
  }
  snapshotDeleteSubmitting.value = true
  snapshotTaskError.value = ''
  snapshotTaskMessage.value = ''
  try {
    snapshotDeletion.value = await removeSnapshots(repository.id, ids, clearAll, confirmation)
    sessionStorage.setItem('urestic.snapshotDeletion', JSON.stringify(snapshotDeletion.value))
    snapshotTaskMessage.value = t('app.snapshotTask_verifying')
    void pollSnapshotDeletion()
  } catch (error) {
    snapshotTaskError.value = error instanceof Error ? error.message : String(error)
  } finally {
    snapshotDeleteSubmitting.value = false
  }
}

async function submitNotification() {
  pending.value = 'notification'
  errorMessage.value = ''
  try {
    const input = {
      name: notificationForm.name,
      type: notificationForm.type,
      settings: { ...notificationForm.settings }
    }
    if (editingNotificationId.value) {
      await updateNotification(editingNotificationId.value, input)
    } else {
      await createNotification(input)
    }
    resetNotificationForm()
    notificationDrawerOpen.value = false
    notifications.value = await listNotifications()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

function openNewNotification() {
  resetNotificationForm()
  notificationDrawerOpen.value = true
}

function closeNotificationDrawer() {
  notificationDrawerOpen.value = false
  resetNotificationForm()
}

function resetNotificationForm() {
  editingNotificationId.value = ''
  notificationForm.name = ''
  notificationForm.type = 'telegram'
  notificationForm.settings = {}
}

function editNotification(item: NotificationChannel) {
  editingNotificationId.value = item.id
  notificationForm.name = item.name
  notificationForm.type = item.type
  notificationForm.settings = { ...item.settings }
  notificationDrawerOpen.value = true
}

async function sendTestNotification(item: NotificationChannel) {
  pending.value = `test-notification-${item.id}`
  errorMessage.value = ''
  feedback.value = ''
  try {
    await testNotification(item.id)
    feedback.value = t('app.notificationTestSuccess', { name: item.name })
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function deleteNotification(item: NotificationChannel) {
  if (!window.confirm(t('app.confirmDeleteNotification'))) return
  await removeNotification(item.id)
  notifications.value = notifications.value.filter((channel) => channel.id !== item.id)
}

function downloadTextFile(name: string, content: string, type = 'text/plain;charset=utf-8', delay = 0) {
  window.setTimeout(() => {
    const blob = new Blob([content], { type })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = name
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 2000)
  }, delay)
}

function downloadGeneratedFile(file: GeneratedFile, delay = 0) {
  const type = file.language === 'json' ? 'application/json;charset=utf-8' : 'text/plain;charset=utf-8'
  downloadTextFile(file.name, file.content, type, delay)
}

function downloadGeneratedFiles(files: GeneratedFile[]) {
  files.forEach((file, index) => downloadGeneratedFile(file, index * 250))
}

function downloadAllScripts() {
  downloadGeneratedFiles([
    ...savedScripts.value.flatMap((script) => script.files),
    ...generatedFiles.value
  ])
}

async function exportSettings() {
  errorMessage.value = ''
  feedback.value = ''
  if (!recoveryPackForm.exportPassword || recoveryPackForm.exportPassword.length < 8) {
    errorMessage.value = t('app.recoveryPasswordRequired')
    return
  }
  if (recoveryPackForm.exportPassword !== recoveryPackForm.exportPasswordConfirm) {
    errorMessage.value = t('app.recoveryPasswordMismatch')
    return
  }
  pending.value = 'export-config'
  try {
    await flushFileSave()
    const client: ClientConfigExport = {
      theme: theme.value,
      locale: locale.value
    }
    const pack = await exportConfig(recoveryPackForm.exportPassword, client)
    downloadTextFile(`urestic-recovery-${new Date().toISOString().slice(0, 10)}.json`, JSON.stringify(pack, null, 2) + '\n', 'application/json;charset=utf-8')
    recoveryPackForm.exportPassword = ''
    recoveryPackForm.exportPasswordConfirm = ''
    feedback.value = t('app.configExported')
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

function chooseImportFile() {
  errorMessage.value = ''
  feedback.value = ''
  if (!recoveryPackForm.importPassword || recoveryPackForm.importPassword.length < 8) {
    errorMessage.value = t('app.recoveryImportPasswordRequired')
    return
  }
  importFileInput.value?.click()
}

async function importSettings(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  errorMessage.value = ''
  feedback.value = ''
  if (!recoveryPackForm.importPassword || recoveryPackForm.importPassword.length < 8) {
    errorMessage.value = t('app.recoveryImportPasswordRequired')
    return
  }
  pending.value = 'import-config'
  try {
    const parsed = JSON.parse(await file.text()) as unknown
    if (!window.confirm(t('app.confirmImportConfig'))) return
    const result = await importConfig(parsed, recoveryPackForm.importPassword)
    await loadData()
    await applyClientConfig(result.client, result.scriptsIncluded === true)
    recoveryPackForm.importPassword = ''
    feedback.value = t('app.importConfigSuccess', {
      repositoriesCreated: result.repositoriesCreated,
      repositoriesUpdated: result.repositoriesUpdated,
      repositoriesDeleted: result.repositoriesDeleted,
      notificationsCreated: result.notificationsCreated,
      notificationsUpdated: result.notificationsUpdated,
      notificationsDeleted: result.notificationsDeleted,
      defaultVariablesRestored: result.defaultVariablesRestored,
      defaultVariablesDeleted: result.defaultVariablesDeleted,
      rcloneStatus: result.rcloneConfigRestored ? t('app.restored') : result.rcloneConfigRemoved ? t('app.removed') : t('app.unchanged')
    })
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

async function applyClientConfig(client: ClientConfigExport | undefined, serverScriptsRestored: boolean) {
  // New packs restore scripts on the server. Old packs carried them in the
  // browser section: upload those so they are not silently lost.
  if (client && !serverScriptsRestored && (Array.isArray(client.savedScripts) || Array.isArray(client.generatedFiles))) {
    const scripts = readSavedScripts(client.savedScripts).map((script) => {
      const repo = repositories.value.find((item) => item.name === script.repositoryName)
      const channelIds = script.input.notify.channelIds.flatMap((id) => {
        const reference = Object.hasOwn(client.scriptNotificationRefs || {}, id) ? client.scriptNotificationRefs?.[id] : undefined
        const match = notifications.value.find((item) => item.name === reference?.name && item.type === reference.type)
        return match ? [match.id] : []
      })
      return { ...script, input: { ...script.input, repositoryId: repo?.id || '', notify: { ...script.input.notify, channelIds } } }
    })
    const legacy = readLegacyFiles(client.generatedFiles).map(({ name, language, content }) => ({ name, language, content }))
    await clearScripts()
    if (scripts.length || legacy.length) await migrateBrowserScripts(scripts, legacy)
  }
  await loadServerScripts()
  resetScriptEditor()
  selectFallbackFile()
  if (!client) return
  if (client.theme === 'dark' || client.theme === 'light') {
    theme.value = client.theme
    applyTheme(theme.value)
  }
  if (client.locale === 'zh-CN' || client.locale === 'en-US') {
    switchLanguage(client.locale)
  }
}

async function submitPasswordChange() {
  pending.value = 'password'
  errorMessage.value = ''
  feedback.value = ''
  if (passwordForm.newPassword !== passwordForm.confirmPassword) {
    pending.value = ''
    errorMessage.value = t('app.passwordMismatch')
    return
  }
  try {
    await changePassword(passwordForm.currentPassword, passwordForm.newPassword)
    passwordForm.currentPassword = ''
    passwordForm.newPassword = ''
    passwordForm.confirmPassword = ''
    clearSession()
    feedback.value = t('app.passwordChanged')
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    pending.value = ''
  }
}

function handlePopState() {
  activeView.value = routeToView(window.location.pathname)
  feedback.value = ''
  errorMessage.value = ''
  repositoryDrawerOpen.value = false
  storageDrawerOpen.value = false
  notificationDrawerOpen.value = false
}

// Esc closes the snapshot dialog (drawers handle their own Esc).
function handleGlobalKey(event: KeyboardEvent) {
  if (event.key === 'Escape' && activeRepositoryModal.value && !repositoryDrawerOpen.value) closeRepositorySnapshots()
}

// Toasts clear themselves; errors stay until the next action or dismissal.
let feedbackTimer: ReturnType<typeof window.setTimeout> | undefined
watch(feedback, (value) => {
  if (feedbackTimer) window.clearTimeout(feedbackTimer)
  if (value) feedbackTimer = window.setTimeout(() => { feedback.value = '' }, 5000)
})

onMounted(async () => {
  applyTheme(theme.value)
  window.addEventListener('popstate', handlePopState)
  window.addEventListener('keydown', handleGlobalKey)
  if (window.location.pathname === '/' || routeToView(window.location.pathname) === 'dashboard' && window.location.pathname !== '/overview') {
    window.history.replaceState({ view: activeView.value }, '', viewPath(activeView.value))
  }
  try {
    await initializeAuth()
    const savedJob = sessionStorage.getItem('urestic.snapshotDeletion')
    if (authenticated.value && savedJob) {
      try {
        const job = JSON.parse(savedJob) as SnapshotDeletion
        const repository = repositories.value.find((item) => item.id === job.repositoryId)
        if (repository && typeof job.id === 'string') {
          await openRepositorySnapshots(repository)
          if (!snapshotDeleteBusy.value) {
            snapshotDeletion.value = job
            void pollSnapshotDeletion()
          }
        }
      } catch {
        sessionStorage.removeItem('urestic.snapshotDeletion')
      }
    }
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    authChecked.value = true
  }
})

onUnmounted(() => {
  if (snapshotDeletionTimer) window.clearTimeout(snapshotDeletionTimer)
  if (insightsPollTimer) window.clearTimeout(insightsPollTimer)
  logRequest?.abort()
  window.removeEventListener('popstate', handlePopState)
  window.removeEventListener('keydown', handleGlobalKey)
  if (feedbackTimer) window.clearTimeout(feedbackTimer)
  if (logRefreshTimer) {
    window.clearInterval(logRefreshTimer)
  }
})
</script>

<template>
  <section v-if="!authChecked" class="login-shell">
    <div class="boot-mark" aria-busy="true"><div class="logo-mark">U</div></div>
  </section>

  <section v-else-if="!authenticated" class="login-shell">
    <form class="login-card" @submit.prevent="submitLogin">
      <div class="login-brand"><div class="logo-mark">U</div><div><h1>{{ t('app.title') }}</h1><p class="muted">easy use for restic</p></div></div>
      <p class="muted">{{ t('app.loginHint') }}</p>
      <label>{{ t('app.username') }}<input v-model="loginForm.username" required autocomplete="username" /></label>
      <label>{{ t('app.password') }}<input v-model="loginForm.password" required type="password" autocomplete="current-password" /></label>
      <button class="primary block" type="submit" :disabled="pending === 'login'">{{ t('app.login') }}</button>
      <p v-if="feedback" class="success">{{ feedback }}</p>
      <p v-if="errorMessage" class="error">{{ errorMessage }}</p>
    </form>
  </section>

  <div v-else class="app-shell">
    <aside class="sidebar">
      <button class="brand" type="button" @click="go('dashboard')">
        <span class="logo-mark">U</span>
        <span class="brand-text"><b>Urestic</b><small class="version-chip">v{{ systemInfo?.version || '-' }}</small></span>
      </button>
      <nav class="sidebar-nav" :aria-label="t('app.mainNav')">
        <button v-for="item in menuItems" :key="item.key" :class="{ active: activeView === item.key }" :aria-current="activeView === item.key ? 'page' : undefined" type="button" :title="t(`app.${item.labelKey}`)" @click="go(item.key)">
          <AppIcon :name="item.icon" />
          <span>{{ t(`app.${item.labelKey}`) }}</span>
        </button>
      </nav>
      <div class="sidebar-bottom">
        <a class="icon-button" href="https://github.com/jiemo9527/Urestic" target="_blank" rel="noopener noreferrer" :title="t('app.githubRepository')" :aria-label="t('app.githubRepository')"><AppIcon name="github" /></a>
        <button class="icon-button" type="button" :title="themeToggleLabel" :aria-label="themeToggleLabel" @click="toggleTheme"><AppIcon :name="theme === 'dark' ? 'sun' : 'moon'" /></button>
        <button class="icon-button lang" type="button" :title="languageToggleTitle" :aria-label="languageToggleTitle" @click="toggleLanguage">{{ languageToggleLabel }}</button>
        <button class="icon-button" type="button" :title="`${t('app.logout')} · ${authUser?.username || ''}`" :aria-label="t('app.logout')" @click="logout"><AppIcon name="logout" /></button>
      </div>
    </aside>

    <main class="workspace">
      <header class="page-head">
        <div class="page-title">
          <h1>{{ activeTitle }}</h1>
          <p>{{ activeDescription }}</p>
        </div>
        <div class="page-actions">
          <span v-if="syncing || loading" class="sync-chip" role="status"><span class="spinner"></span>{{ t('app.syncing') }}</span>
          <button class="ghost" type="button" :disabled="loading" @click="refresh"><AppIcon name="refresh" />{{ t('app.refresh') }}</button>
          <button v-if="activeView === 'repositories'" class="primary" type="button" @click="openNewRepository"><AppIcon name="plus" />{{ t('app.newRepository') }}</button>
          <button v-if="activeView === 'storages'" class="primary" type="button" @click="openNewStorage"><AppIcon name="plus" />{{ t('app.newStorage') }}</button>
          <button v-if="activeView === 'notifications'" class="primary" type="button" @click="openNewNotification"><AppIcon name="plus" />{{ t('app.createNotification') }}</button>
        </div>
      </header>

      <div v-if="feedback || errorMessage" class="message-stack">
        <p v-if="feedback" class="success"><AppIcon name="check" /><span>{{ feedback }}</span></p>
        <p v-if="errorMessage" class="error"><AppIcon name="alert" /><span>{{ errorMessage }}</span><button class="icon-button small" type="button" :aria-label="t('app.close')" @click="errorMessage = ''"><AppIcon name="x" /></button></p>
      </div>

      <!-- Overview -->
      <section v-if="activeView === 'dashboard'" class="page dashboard-page">
        <div class="metric-grid">
          <button class="metric" type="button" @click="go('repositories')"><span class="metric-icon"><AppIcon name="database" /></span><span class="metric-value">{{ repositories.length }}</span><p>{{ t('app.repositoryConfigs') }}</p></button>
          <article class="metric"><span class="metric-icon"><AppIcon name="layers" /></span><span class="metric-value">{{ insights?.snapshotCount ?? '–' }}</span><p>{{ t('app.snapshotRecords') }}</p></article>
          <article class="metric"><span class="metric-icon"><AppIcon name="drive" /></span><span class="metric-value">{{ insights ? formatBytes(insights.totalSize) : '–' }}</span><p>{{ t('app.totalStorage') }}</p></article>
          <article :class="['metric', { danger: (insights?.failures.length || 0) > 0 }]"><span class="metric-icon"><AppIcon name="alert" /></span><span class="metric-value">{{ insights?.failures.length ?? '–' }}</span><p>{{ t('app.queryFailures') }}</p></article>
          <article :class="['metric', { warn: staleRepositories.length + staleHosts.length > 0 }]"><span class="metric-icon"><AppIcon name="clock" /></span><span class="metric-value">{{ insights ? staleRepositories.length + staleHosts.length : '–' }}</span><p>{{ t('app.staleItems') }}</p></article>
        </div>

        <article class="panel">
          <header class="panel-head">
            <div><h2>{{ t('app.repositoryUsage') }}</h2><p class="muted">{{ insights ? t('app.insightsGeneratedAt', { time: formatDate(insights.generatedAt) }) + (insights.refreshing ? ' · ' + t('app.insightsRefreshing') : insights.cached ? ' · ' + t('app.insightsCached') : '') : (insightsLoading ? t('app.refreshing') : '') }}</p></div>
            <button class="ghost" type="button" :disabled="insightsLoading" @click="refreshInsights(true)"><AppIcon name="refresh" />{{ insightsLoading ? t('app.refreshing') : t('app.refreshInsights') }}</button>
          </header>
          <div class="table-wrap">
            <table class="data-table usage-table">
              <thead><tr><th>{{ t('app.repositoryName') }}</th><th>{{ t('app.backend') }}</th><th class="num">{{ t('app.snapshotRecords') }}</th><th>{{ t('app.lastBackup') }}</th><th class="num">{{ t('app.storedSize') }}</th><th class="num">{{ t('app.rawSize') }}</th><th class="num">{{ t('app.compressionRatio') }}</th></tr></thead>
              <tbody>
                <tr v-for="item in insights?.repositories || []" :key="item.id">
                  <td class="strong">{{ item.name }}</td>
                  <td><b :class="['backend-badge', backendClass(item.backend)]">{{ item.backend }}</b></td>
                  <td class="num">{{ item.error ? '-' : item.snapshotCount }}</td>
                  <td>
                    <b v-if="item.error" class="bad">{{ t('app.queryFailed') }}</b>
                    <b v-else-if="!item.lastBackup" class="bad">{{ t('app.noSnapshotsYet') }}</b>
                    <span v-else :class="{ bad: item.stale }">{{ formatAge(item.ageHours) }} <small class="muted">/ {{ item.staleHours }}h</small></span>
                  </td>
                  <td class="num">{{ item.stats ? formatBytes(item.stats.totalSize) : (item.statsError ? t('app.queryFailed') : '-') }}</td>
                  <td class="num">{{ item.stats ? formatBytes(item.stats.uncompressedSize) : '-' }}</td>
                  <td class="num">{{ item.stats && item.stats.compressionRatio ? item.stats.compressionRatio.toFixed(2) + '×' : '-' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-if="!insights && insightsLoading" class="skeleton-rows" aria-hidden="true"><span></span><span></span><span></span></div>
          <p v-else-if="repositories.length === 0" class="empty-state">{{ t('app.noRepositories') }}</p>
          <p class="hint">{{ t('app.repositoryUsageHint') }}</p>
        </article>

        <div class="panel-grid">
          <article class="panel">
            <header class="panel-head"><h2>{{ t('app.needsAttention') }}</h2></header>
            <div class="mini-list">
              <div v-for="item in staleRepositories" :key="item.id" class="mini-row"><span>{{ t('app.repositoryLabel') }} · {{ item.name }}</span><b class="bad">{{ item.lastBackup ? formatAge(item.ageHours) : t('app.noSnapshotsYet') }}</b></div>
              <div v-for="item in staleHosts.slice(0, 8)" :key="item.name" class="mini-row"><span>{{ t('app.hostLabel') }} · {{ item.name }}</span><b class="bad">{{ formatAge(item.ageHours) }}</b></div>
              <div v-for="item in insights?.failures || []" :key="item.repository" class="mini-row"><span>{{ item.repository }}</span><b class="bad">{{ t('app.queryFailed') }}</b></div>
            </div>
            <p v-if="staleRepositories.length === 0 && staleHosts.length === 0 && (insights?.failures.length || 0) === 0" class="ok-state"><AppIcon name="check" />{{ t('app.noAttentionNeeded') }}</p>
          </article>
          <article class="panel">
            <header class="panel-head"><h2>{{ t('app.tagFreshness') }}</h2></header>
            <div class="mini-list">
              <div v-for="item in (insights?.tags || []).slice(0, 8)" :key="item.name" class="mini-row"><span>{{ item.name }}</span><b :class="{ bad: item.stale }">{{ formatAge(item.ageHours) }}</b></div>
            </div>
            <p v-if="(insights?.tags.length || 0) === 0" class="muted">{{ t('app.noTags') }}</p>
          </article>
        </div>
      </section>

      <!-- Repositories -->
      <section v-if="activeView === 'repositories'" class="page">
        <div class="toolbar">
          <label class="search-field"><AppIcon name="search" /><input v-model="repoQuery" type="search" :placeholder="t('app.searchRepositories')" :aria-label="t('app.searchRepositories')" /></label>
          <div class="field-inline">
            <label for="repo-backend-filter" class="sr-only">{{ t('app.backendFilter') }}</label>
            <select id="repo-backend-filter" v-model="repoBackendFilter">
              <option value="">{{ t('app.allBackends') }}</option>
              <option v-for="backend in repositoryBackendOptions" :key="backend" :value="backend">{{ backend.toUpperCase() }}</option>
            </select>
          </div>
          <span class="toolbar-count">{{ t('app.repositoryCount', { shown: filteredRepositories.length, total: repositories.length }) }}</span>
          <div class="toolbar-spacer"></div>
          <button class="ghost" type="button" :disabled="pending === 'detect-all' || repositories.length === 0" @click="detectAllRepositories"><AppIcon name="activity" />{{ pending === 'detect-all' ? t('app.checking') : t('app.checkAll') }}</button>
          <div class="segmented" role="group" :aria-label="t('app.viewMode')">
            <button type="button" :aria-pressed="repoView === 'card'" :title="t('app.cardView')" @click="setRepoView('card')"><AppIcon name="grid" /><span>{{ t('app.cardView') }}</span></button>
            <button type="button" :aria-pressed="repoView === 'list'" :title="t('app.listView')" @click="setRepoView('list')"><AppIcon name="list" /><span>{{ t('app.listView') }}</span></button>
          </div>
        </div>

        <div v-if="repoView === 'card'" class="repo-grid">
          <article v-for="repository in filteredRepositories" :key="repository.id" class="repo-card" @dblclick="openRepositorySnapshots(repository)">
            <div class="card-head">
              <span :class="['backend-badge', backendClass(repository.backend)]">{{ repository.backend }}</span>
              <span :class="['status-dot', checkClass(repository)]" :title="checkText(repository)"></span>
            </div>
            <h3>{{ repository.name }}</h3>
            <p class="repo-url" :title="repository.repoUrl">{{ repository.repoUrl }}</p>
            <p v-if="repository.storageId" class="muted repo-storage">{{ t('app.storageObject') }} · {{ storageNames.get(repository.storageId) || '-' }}</p>
            <dl v-if="repositoryInsights.get(repository.id)" class="repo-usage">
              <div><dt>{{ t('app.storedSize') }}</dt><dd>{{ usageText(repositoryInsights.get(repository.id)!) }}</dd></div>
              <div><dt>{{ t('app.lastBackup') }}</dt><dd :class="{ bad: repositoryInsights.get(repository.id)!.stale && !repositoryInsights.get(repository.id)!.error }">{{ lastBackupText(repositoryInsights.get(repository.id)!) }}</dd></div>
            </dl>
            <p v-else-if="insightsLoading" class="repo-usage muted">{{ t('app.usageLoading') }}</p>
            <p v-if="repositoryChecks[repository.id]" :class="['check-line', checkClass(repository)]">{{ checkText(repository) }}</p>
            <p v-if="repository.description" class="muted small-text">{{ repository.description }}</p>
            <div class="card-actions">
              <button class="primary small" type="button" @click.stop="openRepositorySnapshots(repository)"><AppIcon name="history" />{{ t('app.snapshots') }}</button>
              <button class="ghost small" type="button" :disabled="pending === `detect-repository-${repository.id}`" @click.stop="detectRepository(repository)">{{ pending === `detect-repository-${repository.id}` ? t('app.checking') : t('app.detect') }}</button>
              <button class="ghost small" type="button" :disabled="pending === 'repository'" @click.stop="editRepository(repository)">{{ t('app.edit') }}</button>
              <button class="ghost small danger" type="button" :disabled="pending === 'repository'" @click.stop="deleteRepository(repository)">{{ t('app.delete') }}</button>
            </div>
          </article>
        </div>

        <div v-else class="panel flush">
          <div class="table-wrap">
            <table class="data-table repo-table">
              <thead><tr><th>{{ t('app.repositoryName') }}</th><th>{{ t('app.backend') }}</th><th>{{ t('app.storageObject') }}</th><th class="num">{{ t('app.storedSize') }}</th><th>{{ t('app.lastBackup') }}</th><th>{{ t('app.status') }}</th><th class="actions-col"><span class="sr-only">{{ t('app.actions') }}</span></th></tr></thead>
              <tbody>
                <tr v-for="repository in filteredRepositories" :key="repository.id" class="repo-row" @dblclick="openRepositorySnapshots(repository)">
                  <td><div class="cell-title">{{ repository.name }}</div><div class="cell-sub" :title="repository.repoUrl">{{ repository.repoUrl }}</div></td>
                  <td><span :class="['backend-badge', backendClass(repository.backend)]">{{ repository.backend }}</span></td>
                  <td>{{ repository.storageId ? storageNames.get(repository.storageId) || '-' : '-' }}</td>
                  <td class="num">{{ repositoryInsights.get(repository.id) ? usageText(repositoryInsights.get(repository.id)!) : (insightsLoading ? '…' : '-') }}</td>
                  <td :class="{ bad: repositoryInsights.get(repository.id)?.stale && !repositoryInsights.get(repository.id)?.error }">{{ repositoryInsights.get(repository.id) ? lastBackupText(repositoryInsights.get(repository.id)!) : '-' }}</td>
                  <td><span class="status-cell"><span :class="['status-dot', checkClass(repository)]"></span>{{ checkText(repository) }}</span></td>
                  <td class="actions-col">
                    <div class="row-actions">
                      <button class="icon-button" type="button" :title="t('app.snapshots')" :aria-label="`${t('app.snapshots')} ${repository.name}`" @click.stop="openRepositorySnapshots(repository)"><AppIcon name="history" /></button>
                      <button class="icon-button" type="button" :title="t('app.detect')" :aria-label="`${t('app.detect')} ${repository.name}`" :disabled="pending === `detect-repository-${repository.id}`" @click.stop="detectRepository(repository)"><AppIcon name="activity" /></button>
                      <button class="icon-button" type="button" :title="t('app.edit')" :aria-label="`${t('app.edit')} ${repository.name}`" :disabled="pending === 'repository'" @click.stop="editRepository(repository)"><AppIcon name="pencil" /></button>
                      <button class="icon-button danger" type="button" :title="t('app.delete')" :aria-label="`${t('app.delete')} ${repository.name}`" :disabled="pending === 'repository'" @click.stop="deleteRepository(repository)"><AppIcon name="trash" /></button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <div v-if="repositories.length === 0" class="empty-state">
          <AppIcon name="database" /><p>{{ t('app.noRepositories') }}</p>
          <button class="primary" type="button" @click="openNewRepository"><AppIcon name="plus" />{{ t('app.newRepository') }}</button>
        </div>
        <p v-else-if="filteredRepositories.length === 0" class="empty-state">{{ t('app.noMatchingRepositories') }}</p>
        <p v-else class="hint">{{ t('app.repositorySnapshotHint') }}</p>

        <SideDrawer :open="repositoryDrawerOpen" :title="editingRepository ? t('app.editRepository') : t('app.newRepository')" :subtitle="t('app.repositoryFormHint')" :close-label="t('app.close')" @close="closeRepositoryDrawer">
          <form class="form-stack repository-form" :aria-label="editingRepository ? t('app.editRepository') : t('app.newRepository')" @submit.prevent="submitRepository">
            <label>{{ t('app.repositoryName') }}<input ref="repositoryNameInput" v-model="repositoryForm.name" required placeholder="joplin-r2" /></label>
            <div class="field-stack"><label for="repository-backend">{{ t('app.backend') }}</label>
              <select id="repository-backend" :value="repositoryForm.backend" :disabled="pending === 'repository'" @change="changeRepositoryBackend(($event.target as HTMLSelectElement).value)">
                <option v-for="backend in backends" :key="backend.id" :value="backend.id">{{ backend.name }}</option>
              </select>
            </div>
            <div v-if="repositoryUsesStorage" class="field-stack"><label for="repository-storage">{{ t('app.storageObject') }}</label>
              <select id="repository-storage" v-model="repositoryForm.storageId" :required="!editingRepository && repositoryForm.backend !== 'rclone'">
                <option value="" :disabled="repositoryForm.backend !== 'rclone' || !!editingRepository?.storageId">{{ repositoryForm.backend === 'rclone' ? t('app.rcloneDirectUrl') : repositoryStorageOptions.length ? t('app.selectStorage') : t('app.noStorageForBackend') }}</option>
                <option v-for="item in repositoryStorageOptions" :key="item.id" :value="item.id">{{ item.name }}</option>
              </select>
              <p class="hint">{{ t(repositoryForm.backend === 'rclone' ? 'app.rcloneRepositoryHint' : 'app.storageObjectHint') }} <button class="link-button" type="button" @click="go('storages')">{{ t('app.manageStorages') }}</button></p>
            </div>
            <label>{{ t('app.repoUrl') }}<input v-model="repositoryForm.repoUrl" required /></label>
            <p v-if="activeBackend" class="hint">{{ t('app.repoUrlExamplePrefix') }}<code>{{ activeBackend.repoExample }}</code>{{ t('app.repoUrlExampleSuffix') }} <code>&lt;r2_s3_api&gt;</code>, <code>&lt;bucket&gt;</code>, <code>&lt;prefix&gt;</code>.</p>
            <label>{{ t('app.resticPassword') }}<input v-model="repositoryForm.password" :required="!keepRepositoryCredentials" type="password" autocomplete="new-password" /></label>
            <p v-if="editingRepository" class="hint">{{ t(keepRepositoryCredentials ? 'app.keepRepositoryCredentials' : 'app.changeRepositoryBackendHint') }}</p>
            <div v-if="repositoryFieldsForForm.length" class="variable-box">
              <label v-for="field in repositoryFieldsForForm" :key="field">{{ field }}<input v-model="repositoryForm.variables[field]" type="text" /></label>
            </div>
            <label>{{ t('app.description') }}<textarea v-model="repositoryForm.description" rows="3"></textarea></label>
            <div class="drawer-actions">
              <button class="ghost" type="button" :disabled="pending === 'repository'" @click="closeRepositoryDrawer">{{ t('app.cancelEdit') }}</button>
              <button class="primary" type="submit" :disabled="pending === 'repository'">{{ editingRepository ? t('app.saveChanges') : t('app.save') }}</button>
            </div>
          </form>
        </SideDrawer>
      </section>

      <!-- Storage objects -->
      <section v-if="activeView === 'storages'" class="page">
        <p class="hint">{{ t('app.savedStoragesHint') }}</p>
        <div class="repo-grid">
          <article v-for="item in storages" :key="item.id" class="repo-card storage-card">
            <div class="card-head"><span :class="['backend-badge', backendClass(item.backend)]">{{ item.backend }}</span><span class="count-chip">{{ t('app.usedByCount', { count: item.repositoryCount }) }}</span></div>
            <h3>{{ item.name }}</h3>
            <dl class="kv-list">
              <div v-for="(value, key) in item.variables" :key="key"><dt>{{ key }}</dt><dd>{{ value }}</dd></div>
              <div><dt>{{ t('app.usedByRepositories') }}</dt><dd>{{ item.repositoryCount }}</dd></div>
            </dl>
            <p v-if="item.description" class="muted small-text">{{ item.description }}</p>
            <div class="card-actions">
              <button class="ghost small" type="button" :disabled="pending === 'storage'" @click="editStorage(item)">{{ t('app.edit') }}</button>
              <button class="ghost small danger" type="button" :disabled="pending === 'storage' || item.repositoryCount > 0" :title="item.repositoryCount > 0 ? t('app.storageInUse', { count: item.repositoryCount }) : ''" @click="deleteStorage(item)">{{ t('app.delete') }}</button>
            </div>
          </article>
        </div>
        <div v-if="storages.length === 0" class="empty-state">
          <AppIcon name="drive" /><p>{{ t('app.noStorages') }}</p>
          <button class="primary" type="button" @click="openNewStorage"><AppIcon name="plus" />{{ t('app.newStorage') }}</button>
        </div>

        <SideDrawer :open="storageDrawerOpen" :title="editingStorage ? t('app.editStorage') : t('app.newStorage')" :subtitle="t('app.storageFormHint')" :close-label="t('app.close')" @close="closeStorageDrawer">
          <form class="form-stack" @submit.prevent="submitStorage">
            <label>{{ t('app.storageName') }}<input ref="storageNameInput" v-model="storageForm.name" required maxlength="80" placeholder="cloudflare-main" /></label>
            <div class="field-stack"><label for="storage-backend">{{ t('app.backend') }}</label>
              <select id="storage-backend" :value="storageForm.backend" :disabled="pending === 'storage' || (editingStorage?.repositoryCount || 0) > 0" @change="changeStorageBackend(($event.target as HTMLSelectElement).value)">
                <option v-for="backend in storageBackends" :key="backend.id" :value="backend.id">{{ backend.name }}</option>
              </select>
            </div>
            <p v-if="storageForm.backend === 'rclone'" class="hint">{{ t('app.rcloneStorageHint') }}</p>
            <div class="variable-box">
              <label v-for="field in storageAccountFields[storageForm.backend] || []" :key="field">{{ field }}<input v-model="storageForm.variables[field]" :type="storageSecretFields.includes(field) ? 'password' : 'text'" :autocomplete="storageSecretFields.includes(field) ? 'new-password' : 'off'" :placeholder="editingStorage && storageSecretFields.includes(field) ? t('app.keepSecretPlaceholder') : ''" /></label>
            </div>
            <p v-if="editingStorage" class="hint">{{ t('app.storageEditHint') }}</p>
            <label>{{ t('app.description') }}<textarea v-model="storageForm.description" rows="2" maxlength="500"></textarea></label>
            <div class="drawer-actions">
              <button class="ghost" type="button" :disabled="pending === 'storage'" @click="closeStorageDrawer">{{ t('app.cancelEdit') }}</button>
              <button class="primary" type="submit" :disabled="pending === 'storage'">{{ editingStorage ? t('app.saveChanges') : t('app.save') }}</button>
            </div>
          </form>
        </SideDrawer>
      </section>

      <!-- Scripts -->
      <section v-if="activeView === 'builder'" class="page script-generator">
        <form class="panel config-panel" aria-labelledby="script-form-title" @submit.prevent="submitGenerate">
          <header class="panel-head"><div><h2 id="script-form-title" ref="scriptHeading" tabindex="-1">{{ editingScriptId || editingLegacyFile ? t('app.editScriptSettings') : builderForm.restoreMode ? t('app.generateRestoreScript') : t('app.generateBackupScript') }}</h2><p class="muted">{{ builderForm.restoreMode ? t('app.generateRestoreScriptHint') : t('app.generateScriptHint') }}</p></div></header>
          <div class="config-scroll">
            <p v-if="editingLegacyFile" class="hint">{{ t('app.legacyScriptEditHint') }}</p>
            <p v-else-if="editingScriptId" class="hint">{{ t('app.regenerateScriptHint') }}</p>
            <p v-if="(editingScriptId || editingLegacyFile) && !builderForm.repositoryId" class="warning">{{ t('app.selectSavedScriptRepository') }}</p>
            <div class="field-stack"><label for="script-repository">{{ t('app.targetRepository') }}</label><select id="script-repository" v-model="builderForm.repositoryId" required><option value="" disabled>{{ t('app.selectRepository') }}</option><option v-for="repository in repositories" :key="repository.id" :value="repository.id">{{ repository.name }} ({{ repository.backend }})</option></select></div>
            <div class="field-grid compact">
              <div class="field-stack"><label for="script-type">{{ t('app.scriptType') }}</label><select id="script-type" v-model="builderForm.scriptType"><option v-for="type in scriptTypeOptions" :key="type" :value="type">{{ type }}</option></select></div>
              <label>{{ t('app.secretMode') }}<select v-model="builderForm.secretMode"><option value="inline">{{ t('app.inlineReady') }}</option><option value="placeholder">{{ t('app.placeholder') }}</option></select></label>
            </div>
            <label class="switch-row"><input v-model="builderForm.restoreMode" type="checkbox" role="switch" /><span><b>{{ t('app.restoreMode') }}</b><small>{{ builderForm.restoreMode ? t('app.restoreModeHint') : t('app.backupModeHint') }}</small></span></label>
            <p v-if="builderForm.secretMode === 'inline'" class="warning">{{ t('app.inlineSecretWarning') }}</p>
            <label v-if="!builderForm.restoreMode">{{ t('app.sourceDirs') }}<textarea v-model="builderForm.sourceDirsText" rows="3" :placeholder="t('app.sourceDirsPlaceholder')"></textarea></label>
            <div v-if="builderForm.restoreMode" class="restore-config-box">
              <div class="field-grid compact">
                <label>{{ t('app.restoreSnapshotId') }}<input v-model="builderForm.restoreSnapshotId" placeholder="latest" /></label>
                <label>{{ t('app.restoreTargetDir') }}<input v-model="builderForm.restoreTargetDir" placeholder="/restore" /></label>
              </div>
              <label>{{ t('app.restoreIncludePaths') }}<textarea v-model="builderForm.restorePathsText" rows="3" :placeholder="t('app.restoreIncludePathsPlaceholder')"></textarea></label>
              <label>{{ t('app.hostName') }}<input v-model="builderForm.host" :placeholder="t('app.restoreHostPlaceholder')" /></label>
              <p class="hint">{{ t('app.restoreLatestFilterHint') }}</p>
            </div>
            <div class="field-grid compact">
              <label>{{ t('app.tags') }}<input v-model="builderForm.tagsText" placeholder="daily,server-a" /></label>
              <label v-if="!builderForm.restoreMode && builderForm.scriptType === 'cron'">{{ t('app.cron') }}<input v-model="builderForm.cron" /></label>
              <p v-if="!builderForm.restoreMode && builderForm.scriptType === 'cron'" class="hint">{{ t('app.cronOnlyHint') }}</p>
            </div>

            <details v-if="!builderForm.restoreMode" class="option-panel">
              <summary>{{ t('app.backupOptions') }}</summary>
              <div class="option-grid">
                <label>{{ t('app.excludeExtensions') }}<input v-model="builderForm.excludeExtensionsText" placeholder="tmp,log,cache" /></label>
                <label>{{ t('app.excludePatterns') }}<input v-model="builderForm.excludePatternsText" placeholder="node_modules,*.bak,/tmp/**" /></label>
                <label>{{ t('app.excludeIfPresent') }}<input v-model="builderForm.excludeIfPresentText" placeholder=".nobackup,CACHEDIR.TAG" /></label>
                <label>{{ t('app.excludeLargerThan') }}<input v-model="builderForm.excludeLargerThan" placeholder="2G, 500M" /></label>
                <label>{{ t('app.hostName') }}<input v-model="builderForm.host" :placeholder="t('app.defaultHostname')" /></label>
                <label>{{ t('app.compression') }}<select v-model="builderForm.compression"><option value="auto">auto</option><option value="off">off</option><option value="max">max</option><option value="">{{ t('app.unspecified') }}</option></select></label>
                <label>{{ t('app.uploadLimit') }}<input v-model.number="builderForm.uploadLimitKB" type="number" min="0" /></label>
                <label>{{ t('app.downloadLimit') }}<input v-model.number="builderForm.downloadLimitKB" type="number" min="0" /></label>
                <label>{{ t('app.readConcurrency') }}<input v-model.number="builderForm.readConcurrency" type="number" min="0" /></label>
              </div>
              <div class="checkbox-grid">
                <label class="checkbox"><input v-model="builderForm.initIfMissing" type="checkbox" /> {{ t('app.initIfMissing') }}</label>
                <label class="checkbox"><input v-model="builderForm.excludeCaches" type="checkbox" /> {{ t('app.excludeCaches') }}</label>
                <label class="checkbox"><input v-model="builderForm.excludeCloudFiles" type="checkbox" /> {{ t('app.excludeCloudFiles') }}</label>
                <label class="checkbox"><input v-model="builderForm.oneFileSystem" type="checkbox" /> {{ t('app.oneFileSystem') }}</label>
                <label class="checkbox"><input v-model="builderForm.useFsSnapshot" type="checkbox" /> Windows VSS</label>
                <label class="checkbox"><input v-model="builderForm.dryRun" type="checkbox" /> {{ t('app.dryRun') }}</label>
              </div>
            </details>

            <details v-if="!builderForm.restoreMode" class="option-panel" open>
              <summary>{{ t('app.retentionAndNotifications') }}</summary>
              <div class="retention-grid">
                <label>keepLast<input v-model.number="builderForm.keepLast" type="number" min="0" /></label>
                <label>keepDaily<input v-model.number="builderForm.keepDaily" type="number" min="0" /></label>
                <label>keepWeekly<input v-model.number="builderForm.keepWeekly" type="number" min="0" /></label>
                <label>keepMonthly<input v-model.number="builderForm.keepMonthly" type="number" min="0" /></label>
                <label>keepYearly<input v-model.number="builderForm.keepYearly" type="number" min="0" /></label>
                <label>keepWithin<input v-model="builderForm.keepWithin" placeholder="30d" /></label>
              </div>
              <p class="hint">{{ t('app.defaultRetentionHint') }}</p>
              <div class="checkbox-grid">
                <label class="checkbox"><input v-model="builderForm.prune" type="checkbox" /> {{ t('app.pruneAfterForget') }}</label>
                <label v-if="builderForm.scriptType !== 'cron'" class="checkbox"><input v-model="builderForm.runCheck" type="checkbox" /> {{ t('app.runCheck') }}</label>
              </div>
              <template v-if="builderForm.runCheck && builderForm.scriptType !== 'cron'">
                <label>{{ t('app.checkReadDataSubset') }}<input v-model="builderForm.checkReadDataSubset" placeholder="5%" /></label>
                <p class="hint">{{ t('app.runCheckHint') }}</p>
              </template>
              <div v-if="builderForm.scriptType !== 'cron'" class="notify-options">
                <div><h3>{{ t('app.notificationOptions') }}</h3><p class="hint">{{ t('app.notificationOptionsHint') }}</p></div>
                <div class="checkbox-grid">
                  <label v-for="channel in notifications" :key="channel.id" class="checkbox"><input v-model="builderForm.notifyChannelIds" type="checkbox" :value="channel.id" /> {{ channel.name }} · {{ channel.type }}</label>
                </div>
                <p v-if="missingScriptNotifications.length" class="warning">{{ t('app.missingScriptNotifications') }}</p>
                <p v-if="notifications.length === 0" class="hint">{{ t('app.addNotificationFirst') }}</p>
                <div class="checkbox-grid">
                  <label class="checkbox"><input v-model="builderForm.notifyOnSuccess" type="checkbox" /> {{ t('app.successNotification') }}</label>
                  <label class="checkbox"><input v-model="builderForm.notifyOnBackupFailed" type="checkbox" /> {{ t('app.backupFailedNotification') }}</label>
                  <label class="checkbox"><input v-model="builderForm.notifyOnPruneFailed" type="checkbox" /> {{ t('app.pruneFailedNotification') }}</label>
                  <label class="checkbox"><input v-model="builderForm.notifyOnPruneSuccess" type="checkbox" /> {{ t('app.pruneSuccessNotification') }}</label>
                  <label v-if="builderForm.runCheck" class="checkbox"><input v-model="builderForm.notifyOnCheckFailed" type="checkbox" /> {{ t('app.checkFailedNotification') }}</label>
                  <label class="checkbox"><input v-model="builderForm.notifyOnUnlock" type="checkbox" /> {{ t('app.unlockNotification') }}</label>
                </div>
              </div>
            </details>
          </div>
          <div class="panel-foot">
            <button v-if="editingScriptId || editingLegacyFile" class="ghost" type="button" :disabled="pending === 'generate'" @click="resetScriptEditor">{{ t('app.cancelEdit') }}</button>
            <button class="primary" type="submit" :disabled="pending === 'generate' || repositories.length === 0">{{ pending === 'generate' ? t('app.generating') : editingScriptId ? t('app.saveRegeneratedScript') : editingLegacyFile ? t('app.saveLegacyScriptCopy') : t('app.generate') }}</button>
          </div>
        </form>

        <section class="code-panel">
          <div v-if="selectedGeneratedFile" class="code-file-toolbar">
            <code>{{ selectedGeneratedFile.name }}</code>
            <button class="ghost small" type="button" @click="downloadGeneratedFile(selectedGeneratedFile)"><AppIcon name="download" />{{ t('app.download') }}</button>
          </div>
          <textarea v-if="selectedGeneratedFile" class="code-editor" :aria-label="selectedGeneratedFile.name" :value="selectedGeneratedFile.content" :readonly="pending === 'generate'" spellcheck="false" @input="updateGeneratedFileContent(($event.target as HTMLTextAreaElement).value)"></textarea>
          <div v-else class="code-empty"><AppIcon name="code" /><p>{{ scriptsLoading ? t('app.refreshing') : t('app.generatedFileEmptyHint') }}</p></div>
        </section>

        <section class="panel generated-list-panel">
          <header class="panel-head">
            <div><h2>{{ t('app.generatedScripts') }}</h2><p class="muted">{{ t('app.savedScriptsHint') }}</p></div>
            <div v-if="savedScripts.length || generatedFiles.length" class="action-row">
              <button class="ghost" type="button" :disabled="pending === 'generate'" @click="clearGeneratedFiles">{{ t('app.clear') }}</button>
              <button class="primary" type="button" @click="downloadAllScripts"><AppIcon name="download" />{{ t('app.downloadAll') }}</button>
            </div>
          </header>
          <div v-if="savedScripts.length" class="generated-file-grid">
            <article v-for="script in savedScripts" :key="script.id" :class="['saved-script-card', { active: editingScriptId === script.id }]">
              <div class="card-head"><strong>{{ repositories.find((item) => item.id === script.input.repositoryId)?.name || script.repositoryName || t('app.selectRepository') }}</strong><small class="type-chip">{{ script.input.scriptType }} · {{ t(script.input.mode === 'restore' ? 'app.restoreMode' : 'app.scriptBackupMode') }}</small></div>
              <p class="hint script-target">{{ script.input.mode === 'restore' ? script.input.restore.targetDir : script.input.sourceDirs.join(', ') }}</p>
              <div class="tabs">
                <button v-for="file in script.files" :key="file.name" type="button" :aria-pressed="selectedFile?.scriptId === script.id && selectedFile?.name === file.name" @click="selectGeneratedFile(file, script.id)">{{ file.name }}</button>
              </div>
              <div class="action-row">
                <button class="ghost small" type="button" :disabled="pending === 'generate'" @click="editSavedScript(script)">{{ t('app.editScriptSettings') }}</button>
                <button class="ghost small" type="button" @click="downloadGeneratedFiles(script.files)">{{ t('app.download') }}</button>
                <button class="ghost small danger" type="button" :disabled="pending === 'generate'" @click="deleteSavedScript(script)">{{ t('app.delete') }}</button>
              </div>
            </article>
          </div>
          <template v-if="generatedFiles.length">
            <h3>{{ t('app.legacyGeneratedFiles') }}</h3>
            <div class="generated-file-grid">
              <article v-for="file in generatedFiles" :key="file.name" :class="['generated-file-card', { active: selectedFile?.scriptId === '' && selectedFile?.name === file.name }]">
                <button type="button" @click="selectGeneratedFile(file)"><span>{{ file.name }}</span><small>{{ formatDate(file.savedAt) }}</small></button>
                <div class="action-row">
                  <button v-if="legacyScriptInputs.get(file.name)" class="ghost small" type="button" :disabled="pending === 'generate'" @click="editLegacyScript(file)">{{ t('app.editScriptSettings') }}</button>
                  <button class="ghost small" type="button" @click="downloadGeneratedFile(file)">{{ t('app.download') }}</button>
                  <button class="ghost small danger" type="button" :disabled="pending === 'generate'" @click="deleteGeneratedFile(file)">{{ t('app.delete') }}</button>
                </div>
              </article>
            </div>
          </template>
          <div v-if="scriptsLoading && !savedScripts.length" class="skeleton-rows" aria-hidden="true"><span></span><span></span></div>
          <p v-else-if="!savedScripts.length && !generatedFiles.length" class="empty-state">{{ t('app.noGeneratedFiles') }}</p>
        </section>
      </section>

      <!-- Notifications -->
      <section v-if="activeView === 'notifications'" class="page notifications-page">
        <div class="stack">
          <article v-for="item in notifications" :key="item.id" class="list-card">
            <div class="list-card-main"><span class="list-icon"><AppIcon :name="item.type === 'webhook' ? 'send' : 'bell'" /></span><div><h3>{{ item.name }}</h3><p>{{ item.type }}</p></div></div>
            <div class="action-row">
              <button class="ghost small" type="button" @click="editNotification(item)">{{ t('app.edit') }}</button>
              <button class="ghost small" type="button" :disabled="pending === `test-notification-${item.id}`" @click="sendTestNotification(item)">{{ pending === `test-notification-${item.id}` ? t('app.testing') : t('app.testSend') }}</button>
              <button class="ghost small danger" type="button" @click="deleteNotification(item)">{{ t('app.delete') }}</button>
            </div>
          </article>
          <div v-if="notifications.length === 0" class="empty-state">
            <AppIcon name="bell" /><p>{{ t('app.noNotifications') }}</p>
            <button class="primary" type="button" @click="openNewNotification"><AppIcon name="plus" />{{ t('app.createNotification') }}</button>
          </div>
        </div>
        <article class="panel notification-content">
          <header class="panel-head"><div><h2>{{ t('app.notificationContent') }}</h2><p class="muted">{{ t('app.notificationContentHint') }}</p></div></header>
          <div class="notification-events">
            <div><b>backup_success</b><span>{{ t('app.backupSuccessEvent') }}</span></div>
            <div><b>backup_failed</b><span>{{ t('app.backupFailedEvent') }}</span></div>
            <div><b>forget_prune_failed</b><span>{{ t('app.pruneFailedEvent') }}</span></div>
          </div>
          <p class="hint">{{ t('app.notificationPayloadHint') }} <code>{ event, title, details }</code>.</p>
        </article>

        <SideDrawer :open="notificationDrawerOpen" :title="editingNotificationId ? t('app.editNotification') : t('app.createNotification')" :subtitle="t('app.notificationFormHint')" :close-label="t('app.close')" @close="closeNotificationDrawer">
          <form class="form-stack" @submit.prevent="submitNotification">
            <label>{{ t('app.name') }}<input v-model="notificationForm.name" required /></label>
            <label>{{ t('app.type') }}<select v-model="notificationForm.type"><option v-for="template in notificationTemplates" :key="template.type" :value="template.type">{{ template.name }}</option></select></label>
            <div class="variable-box"><label v-for="field in activeNotificationTemplate?.fields || []" :key="field">{{ field }}<input v-model="notificationForm.settings[field]" :type="field.includes('token') || field === 'password' ? 'password' : 'text'" /></label></div>
            <div class="drawer-actions">
              <button class="ghost" type="button" @click="closeNotificationDrawer">{{ t('app.cancelEdit') }}</button>
              <button class="primary" type="submit" :disabled="pending === 'notification'">{{ editingNotificationId ? t('app.saveChanges') : t('app.save') }}</button>
            </div>
          </form>
        </SideDrawer>
      </section>

      <!-- Settings -->
      <section v-if="activeView === 'settings'" class="page settings-page">
        <nav class="segmented settings-tabs" :aria-label="t('app.settings')">
          <button v-for="section in settingsSections" :key="section.key" :class="{ active: activeSettingsSection === section.key }" :aria-pressed="activeSettingsSection === section.key" type="button" @click="setSettingsSection(section.key)">{{ t(`app.${section.labelKey}`) }}</button>
        </nav>

        <article v-if="activeSettingsSection === 'system'" class="panel settings-panel">
          <header class="panel-head"><h2>{{ t('app.system') }}</h2></header>
          <dl v-if="systemInfo" class="kv-list wide">
            <div><dt>Mode</dt><dd>{{ systemInfo.mode }}</dd></div>
            <div><dt>Version</dt><dd>{{ systemInfo.version }}</dd></div>
            <div><dt>Data</dt><dd>{{ systemInfo.dataDir }}</dd></div>
            <div><dt>DB</dt><dd>{{ systemInfo.databasePath }}</dd></div>
          </dl>
        </article>

        <form v-if="activeSettingsSection === 'freshness'" class="panel settings-panel" @submit.prevent="submitStaleSettings">
          <header class="panel-head"><div><h2>{{ t('app.settingsFreshness') }}</h2><p class="muted">{{ t('app.staleSettingsHint') }}</p></div></header>
          <label>{{ t('app.staleDefaultHours') }}<input v-model.number="staleForm.defaultHours" type="number" min="1" max="8784" required :disabled="staleLoading" /></label>
          <div class="retention-grid">
            <label v-for="item in repositories" :key="item.id">{{ item.name }}<input v-model.number="staleForm.repositories[item.id]" type="number" min="1" max="8784" :disabled="staleLoading" :placeholder="t('app.staleUseDefault', { hours: staleForm.defaultHours })" /></label>
          </div>
          <p v-if="repositories.length === 0" class="muted">{{ t('app.noRepositories') }}</p>
          <div class="panel-foot"><button class="primary" type="submit" :disabled="pending === 'stale-settings' || staleLoading">{{ pending === 'stale-settings' ? t('app.processing') : t('app.save') }}</button></div>
        </form>

        <article v-if="activeSettingsSection === 'rclone'" class="panel settings-panel">
          <header class="panel-head"><div><h2>{{ t('app.rcloneEnvironment') }}</h2><p class="muted">{{ t('app.rcloneEnvironmentHint') }}</p></div></header>
          <dl v-if="rcloneStatus" class="kv-list wide">
            <div><dt>Binary</dt><dd>{{ rcloneStatus.installed ? (rcloneStatus.version || t('app.installed')) : t('app.rcloneNotDetected') }}</dd></div>
            <div><dt>Config</dt><dd>{{ rcloneStatus.configPath }} · {{ rcloneStatus.configExists ? t('app.exists') : t('app.notCreated') }}</dd></div>
            <div><dt>Host Import</dt><dd>{{ rcloneStatus.importPath }} · {{ rcloneStatus.importPathExists ? t('app.mounted') : t('app.notFound') }}</dd></div>
            <div><dt>Cache</dt><dd>{{ rcloneStatus.cacheDir }}</dd></div>
          </dl>
          <div v-else class="skeleton-rows" aria-hidden="true"><span></span><span></span></div>
          <div class="action-row settings-actions">
            <button class="ghost" type="button" :disabled="pending === 'rclone-status'" @click="refreshRcloneStatus">{{ pending === 'rclone-status' ? t('app.refreshing') : t('app.refreshStatus') }}</button>
            <button class="ghost" type="button" :disabled="pending === 'rclone-update' || !rcloneStatus?.installed" @click="updateRclone">{{ pending === 'rclone-update' ? t('app.updating') : t('app.updateRclone') }}</button>
            <button class="primary" type="button" :disabled="pending === 'rclone-import'" @click="copyHostRcloneConfig">{{ pending === 'rclone-import' ? t('app.processing') : t('app.copyOrCreateConf') }}</button>
          </div>
          <p class="hint">{{ t('app.rcloneComposeHintPrefix') }} <code>/root/.config/rclone/rclone.conf:/host-rclone/rclone.conf:ro</code>. {{ t('app.rcloneComposeHintSuffix') }} <code>/app/data/rclone/rclone.conf</code>.</p>
          <details class="option-panel">
            <summary>{{ t('app.rcloneConfigItems') }}</summary>
            <p class="hint">{{ t('app.rcloneConfigItemsHint') }}</p>
            <div class="action-row settings-actions"><button class="ghost" type="button" :disabled="pending === 'rclone-remotes'" @click="refreshRcloneRemotes">{{ pending === 'rclone-remotes' ? t('app.refreshing') : t('app.refreshList') }}</button></div>
            <section class="rclone-remote-summary">
              <p>{{ t('app.remoteCount', { count: rcloneRemotes.length }) }}</p>
              <div v-if="rcloneRemotes.length" class="rclone-name-list">
                <code v-for="remote in rcloneRemotes" :key="remote.name">{{ remote.name }}</code>
              </div>
              <p v-if="rcloneRemotes.length === 0" class="empty-state">{{ t('app.noRcloneRemotes') }}</p>
            </section>
          </details>
        </article>

        <article v-if="activeSettingsSection === 'recovery'" class="panel settings-panel">
          <header class="panel-head"><div><h2>{{ t('app.importExportRecoveryPack') }}</h2><p class="muted">{{ t('app.recoveryPackHint') }}</p></div></header>
          <div class="field-grid compact">
            <label>{{ t('app.recoveryExportPassword') }}<input v-model="recoveryPackForm.exportPassword" type="password" minlength="8" autocomplete="new-password" :placeholder="t('app.recoveryPasswordPlaceholder')" /></label>
            <label>{{ t('app.recoveryExportPasswordConfirm') }}<input v-model="recoveryPackForm.exportPasswordConfirm" type="password" minlength="8" autocomplete="new-password" :placeholder="t('app.recoveryPasswordPlaceholder')" /></label>
            <label>{{ t('app.recoveryImportPassword') }}<input v-model="recoveryPackForm.importPassword" type="password" minlength="8" autocomplete="current-password" :placeholder="t('app.recoveryPasswordPlaceholder')" /></label>
          </div>
          <p class="hint">{{ t('app.recoveryPasswordHint') }}</p>
          <div class="action-row settings-actions">
            <button class="primary" type="button" :disabled="pending === 'export-config'" @click="exportSettings">{{ pending === 'export-config' ? t('app.exporting') : t('app.exportRecoveryJson') }}</button>
            <button class="ghost" type="button" :disabled="pending === 'import-config'" @click="chooseImportFile">{{ pending === 'import-config' ? t('app.importing') : t('app.importRecoveryJson') }}</button>
            <input ref="importFileInput" class="hidden-file" type="file" accept="application/json,.json" @change="importSettings" />
          </div>
          <p class="warning">{{ t('app.recoveryPackWarning') }}</p>
        </article>

        <form v-if="activeSettingsSection === 'password'" class="panel settings-panel" @submit.prevent="submitPasswordChange">
          <header class="panel-head"><h2>{{ t('app.changeWebPassword') }}</h2></header>
          <div class="field-grid compact">
            <label>{{ t('app.currentPassword') }}<input v-model="passwordForm.currentPassword" type="password" required autocomplete="current-password" /></label>
            <label>{{ t('app.newPassword') }}<input v-model="passwordForm.newPassword" type="password" required minlength="8" autocomplete="new-password" /></label>
            <label>{{ t('app.confirmNewPassword') }}<input v-model="passwordForm.confirmPassword" type="password" required minlength="8" autocomplete="new-password" /></label>
          </div>
          <div class="panel-foot"><button class="primary" type="submit" :disabled="pending === 'password'">{{ t('app.saveNewPassword') }}</button></div>
        </form>

        <article v-if="activeSettingsSection === 'logs'" class="panel settings-panel log-panel">
          <header class="panel-head"><div><h2 id="audit-heading">{{ t('app.systemLogs') }}</h2><p class="muted">{{ t('app.systemLogsHint') }}</p></div></header>
          <form class="log-toolbar" role="search" aria-labelledby="audit-heading" action="/settings" @submit.prevent="loadLogPage([0], { ...logFilters })">
            <label for="audit-query">{{ t('app.keyword') }}<input id="audit-query" v-model="logFilters.query" name="query" type="search" maxlength="200" spellcheck="false" :placeholder="t('app.logKeywordPlaceholder')" /></label>
            <div class="audit-filter">
              <label for="audit-category">{{ t('app.logCategory') }}</label>
              <select id="audit-category" v-model="logFilters.category" name="category">
                <option value="">{{ t('app.logAll') }}</option>
                <option v-for="category in logCategories" :key="category" :value="category">{{ t(`app.logCategories.${category}`) }}</option>
              </select>
            </div>
            <div class="audit-filter">
              <label for="audit-status">{{ t('app.logStatus') }}</label>
              <select id="audit-status" v-model="logFilters.status" name="status">
                <option value="">{{ t('app.logAll') }}</option>
                <option v-for="status in logStatuses" :key="status" :value="status">{{ t(`app.logStatuses.${status}`) }}</option>
              </select>
            </div>
            <button class="ghost" type="submit" :disabled="logLoading">{{ t('app.searchLogs') }}</button>
          </form>
          <div class="action-row">
            <label class="checkbox"><input v-model="logAutoRefresh" type="checkbox" @change="syncLogAutoRefresh" /> {{ t('app.logAutoRefresh') }}</label>
            <div class="pager">
              <button class="ghost small" type="button" :disabled="logLoading || logCursors.length <= 1" @click="loadLogPage(logCursors.slice(0, -1))">{{ t('app.previousPage') }}</button>
              <span class="page-indicator" aria-live="polite">{{ logCursors.length }}</span>
              <button class="ghost small" type="button" :disabled="logLoading || !nextLogCursor" @click="loadLogPage([...logCursors, nextLogCursor])">{{ t('app.nextPage') }}</button>
            </div>
          </div>
          <p v-if="logError" class="warning" role="alert">{{ logError }}</p>
          <section class="log-viewer" :aria-busy="logLoading" aria-labelledby="audit-heading">
            <div v-if="logEntries.length" class="log-line log-head" aria-hidden="true"><span>{{ t('app.logTime') }}</span><span>{{ t('app.logSourceIp') }}</span><span>{{ t('app.logEvent') }}</span></div>
            <div v-for="entry in logEntries" :key="entry.id" class="log-line">
              <time :datetime="entry.time">{{ formatDate(entry.time) }}</time>
              <span class="log-ip" :aria-label="t('app.logSourceIp')">{{ entry.ip || '—' }}</span>
              <div class="log-details">
                <strong :class="['log-status', { 'log-failed': entry.status === 'failed' }]">{{ t(`app.logStatuses.${entry.status}`) }}</strong>
                <span>{{ t(`app.logCategories.${entry.category}`) }}</span>
                <code>{{ entry.action }}</code>
                <p v-if="entry.message">{{ entry.message }}</p>
              </div>
            </div>
            <p v-if="!logLoading && !logError && !logEntries.length" class="empty-state">{{ t('app.noLogs') }}</p>
          </section>
        </article>
      </section>

      <!-- Snapshot dialog -->
      <div v-if="activeRepositoryModal" class="modal-backdrop" @mousedown.self="closeRepositorySnapshots">
        <section class="modal-card snapshot-modal" role="dialog" aria-modal="true" aria-labelledby="snapshot-modal-title">
          <header class="modal-head">
            <div><h2 id="snapshot-modal-title">{{ activeSnapshotRepository?.name }}</h2><p class="muted mono">{{ activeSnapshotRepository?.repoUrl }}</p></div>
            <div class="action-row"><button class="primary" type="button" :disabled="pending === 'snapshots' || snapshotDeleteBusy" @click="querySnapshots()"><AppIcon name="refresh" />{{ pending === 'snapshots' ? t('app.querying') : t('app.refresh') }}</button><button class="ghost" type="button" :disabled="snapshotDeleteBusy" @click="closeRepositorySnapshots">{{ t('app.close') }}</button></div>
          </header>
          <div class="snapshot-summary">
            <span>{{ t('app.snapshotCountSummary', { filtered: filteredSnapshots.length, total: snapshots.length }) }}</span>
            <span>{{ activeSnapshotRepository?.backend }}</span>
          </div>
          <div class="snapshot-tools">
            <label class="search-field"><AppIcon name="search" /><input :value="snapshotSearch" :placeholder="t('app.snapshotSearchPlaceholder')" @input="setSnapshotSearch(($event.target as HTMLInputElement).value)" /></label>
            <div class="pager"><button class="ghost small" type="button" :disabled="snapshotPage <= 1" @click="changeSnapshotPage(-1)">{{ t('app.previousPage') }}</button><span class="page-indicator">{{ snapshotPage }} / {{ snapshotPageCount }}</span><button class="ghost small" type="button" :disabled="snapshotPage >= snapshotPageCount" @click="changeSnapshotPage(1)">{{ t('app.nextPage') }}</button></div>
          </div>
          <div class="snapshot-bulk-actions action-row">
            <button class="ghost small" type="button" :disabled="snapshotDeleteBusy || !filteredSnapshots.length" @click="selectFilteredSnapshots">{{ t('app.selectFilteredSnapshots') }}</button>
            <button class="ghost small" type="button" :disabled="snapshotDeleteBusy || !selectedSnapshotIds.size" @click="selectedSnapshotIds = new Set()">{{ t('app.clearSnapshotSelection') }}</button>
            <span class="muted">{{ t('app.selectedSnapshots', { count: selectedSnapshotIds.size }) }}</span>
            <div class="toolbar-spacer"></div>
            <button class="ghost small danger" type="button" :disabled="snapshotDeleteBusy || pending === 'snapshots' || !selectedSnapshotIds.size" @click="deleteSnapshotSelection()">{{ t('app.deleteSelectedSnapshots') }}</button>
            <button class="ghost small danger" type="button" :disabled="snapshotDeleteBusy || pending === 'snapshots' || !snapshots.length" @click="deleteSnapshotSelection(snapshots.map(item => item.id), true)">{{ t('app.clearRepositorySnapshots') }}</button>
          </div>
          <p class="hint">{{ t('app.snapshotDeletionHint') }}</p>
          <p v-if="snapshotTaskMessage" class="hint task-status" role="status">{{ snapshotTaskMessage }}</p>
          <p v-if="snapshotTaskError" class="warning" role="alert">{{ snapshotTaskError }}</p>
          <div v-if="pending === 'snapshots' && !snapshots.length" class="skeleton-rows" aria-hidden="true"><span></span><span></span><span></span></div>
          <section class="snapshot-list">
            <article v-for="snapshot in pagedSnapshots" :key="snapshot.id" class="snapshot-row">
              <div class="snapshot-selectable-row">
                <input type="checkbox" :checked="selectedSnapshotIds.has(snapshot.id)" :disabled="snapshotDeleteBusy" :aria-label="t('app.selectSnapshot', { id: snapshot.shortId || snapshot.id })" @change="toggleSnapshotSelection(snapshot.id)" />
                <button class="snapshot-row-main" type="button" :aria-expanded="snapshotMatchesExpanded(snapshot)" @click="toggleSnapshotExpanded(snapshot)">
                  <span class="snapshot-id">{{ snapshot.shortId || snapshot.id }}</span>
                  <span>{{ formatDate(snapshot.time) }}</span>
                  <span>{{ snapshot.hostname || '-' }}</span>
                  <span>{{ (snapshot.tags || []).join(', ') || t('app.noTags') }}</span>
                  <span>{{ snapshot.paths[0] || '-' }}</span>
                </button>
              </div>
              <div v-if="snapshotMatchesExpanded(snapshot)" class="snapshot-expanded">
                <div class="card-head snapshot-card-head">
                  <h3 class="mono">{{ snapshot.shortId || snapshot.id }}</h3>
                  <button class="ghost small danger" type="button" :disabled="snapshotDeleteBusy || pending === 'snapshots'" @click="deleteSnapshot(snapshot)">{{ t('app.delete') }}</button>
                </div>
                <dl class="snapshot-meta">
                  <div><dt>{{ t('app.time') }}</dt><dd>{{ formatDate(snapshot.time) }}</dd></div>
                  <div><dt>Host</dt><dd>{{ snapshot.hostname || '-' }}</dd></div>
                  <div><dt>User</dt><dd>{{ snapshot.username || '-' }}</dd></div>
                  <div><dt>UID/GID</dt><dd>{{ snapshot.uid ?? '-' }} / {{ snapshot.gid ?? '-' }}</dd></div>
                  <div><dt>Tree</dt><dd><code>{{ snapshot.tree || '-' }}</code></dd></div>
                  <div><dt>ID</dt><dd><code>{{ snapshot.id }}</code></dd></div>
                  <div v-if="snapshot.programVersion"><dt>{{ t('app.version') }}</dt><dd>{{ snapshot.programVersion }}</dd></div>
                  <div v-if="snapshot.parent"><dt>Parent</dt><dd><code>{{ snapshot.parent }}</code></dd></div>
                </dl>
                <div class="tag-row"><span v-for="tag in snapshot.tags || []" :key="tag">{{ tag }}</span><span v-if="!snapshot.tags?.length" class="muted">{{ t('app.noTags') }}</span></div>
                <div class="path-list"><code v-for="path in snapshot.paths" :key="path">{{ path }}</code></div>
              </div>
            </article>
          </section>
          <p v-if="filteredSnapshots.length === 0 && pending !== 'snapshots'" class="empty-state">{{ t('app.noSnapshots') }}</p>
        </section>
      </div>
    </main>
  </div>
</template>
