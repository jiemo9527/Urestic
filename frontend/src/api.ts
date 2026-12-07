export interface ApiResponse<T> {
  success: boolean
  data?: T
  message?: string
  error?: {
    code: string
    message: string
  }
}

export class ApiRequestError extends Error {
  status: number
  code: string

  constructor(message: string, status: number, code: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export interface AuthUser {
  username: string
}

export interface LoginResult {
  user: AuthUser
  token: string
  expiresAt: string
}

export interface SystemInfo {
  name: string
  version: string
  mode: string
  language: string
  dataDir: string
  databasePath: string
  authEnabled: boolean
  adminUsername: string
}

export interface RcloneStatus {
  installed: boolean
  version: string
  message: string
  configPath: string
  configExists: boolean
  importPath: string
  importPathExists: boolean
  cacheDir: string
}

export interface RcloneOperationResult {
  updated?: boolean
  imported?: boolean
  createdEmpty?: boolean
  output?: string
  status: RcloneStatus
}

export interface RcloneRemote {
  name: string
  type: string
  settings: Record<string, string>
  secretFields: string[]
}

export interface AppLogEntry {
  id: number
  time: string
  category: string
  action: string
  status: string
  ip?: string
  message: string
}

export interface AppLogFilters {
  query: string
  category: string
  status: string
}

interface AppLogPage {
  items: AppLogEntry[]
  nextBeforeId?: number
}

export interface BackendTemplate {
  id: string
  name: string
  repoExample: string
  fields: string[]
}

export interface Repository {
  id: string
  name: string
  backend: string
  storageId: string
  repoUrl: string
  variables: Record<string, string>
  secretFields: string[]
  description: string
  createdAt: string
  updatedAt: string
}

export interface RepositoryInput {
  name: string
  backend: string
  storageId: string
  repoUrl: string
  password: string
  variables: Record<string, string>
  description: string
}

export interface Retention {
  keepLast: number
  keepDaily: number
  keepWeekly: number
  keepMonthly: number
  keepYearly: number
  keepWithin: string
  prune: boolean
}

export interface ScriptGenerateInput {
  repositoryId: string
  scriptType: string
  secretMode: string
  mode: string
  sourceDirs: string[]
  tags: string[]
  cron: string
  options: BackupOptions
  retention: Retention
  restore: RestoreOptions
  notify: {
    enabled: boolean
    channel: string
    channelIds: string[]
    events: string[]
  }
}

export interface RestoreOptions {
  snapshotId: string
  targetDir: string
  includePaths: string[]
}

export interface BackupOptions {
  initIfMissing: boolean
  excludePatterns: string[]
  excludeExtensions: string[]
  excludeIfPresent: string[]
  excludeLargerThan: string
  excludeCaches: boolean
  excludeCloudFiles: boolean
  oneFileSystem: boolean
  useFsSnapshot: boolean
  compression: string
  uploadLimitKB: number
  downloadLimitKB: number
  readConcurrency: number
  host: string
  dryRun: boolean
  runCheck: boolean
  checkReadDataSubset: string
}

export interface GeneratedFile {
  name: string
  language: string
  content: string
}

export interface ScriptGenerateResult {
  files: GeneratedFile[]
}

export interface Snapshot {
  id: string
  shortId?: string
  time: string
  tree?: string
  paths: string[]
  hostname?: string
  username?: string
  uid?: number
  gid?: number
  tags?: string[]
  programVersion?: string
  parent?: string
}

export interface InsightSummary {
  repositoryCount: number
  snapshotCount: number
  staleHours: number
  repositories: RepositoryInsight[]
  hosts: InsightItem[]
  tags: InsightItem[]
  paths: InsightItem[]
  failures: Array<{ repository: string; error: string }>
  totalSize: number
  generatedAt: string
  cached: boolean
  refreshing: boolean
}

export interface RepositoryStats {
  totalSize: number
  uncompressedSize: number
  compressionRatio: number
  snapshotCount: number
  checkedAt: string
}

export interface RepositoryInsight {
  id: string
  name: string
  backend: string
  snapshotCount: number
  lastBackup: string | null
  ageHours: number
  staleHours: number
  stale: boolean
  error?: string
  stats?: RepositoryStats
  statsError?: string
}

export interface StaleSettings {
  defaultHours: number
  repositories: Record<string, number>
}

export interface InsightItem {
  name: string
  lastBackup: string
  ageHours: number
  stale: boolean
  staleHours: number
}

export interface NotificationChannel {
  id: string
  name: string
  type: string
  settings: Record<string, string>
  secretFields: string[]
  createdAt: string
  updatedAt: string
}

export interface NotificationInput {
  name: string
  type: string
  settings: Record<string, string>
}

export interface NotificationTemplate {
  type: string
  name: string
  fields: string[]
  secretFields: string[]
}

export interface ConfigExport {
  formatVersion: number
  exportedAt: string
  repositories: RepositoryExport[]
  notifications: NotificationExport[]
  defaultVariables?: Record<string, string>
  rcloneConfig?: RcloneConfigExport
  client?: ClientConfigExport
}

export interface EncryptedRecoveryPack {
  formatVersion: number
  kind: string
  exportedAt: string
  encryption: {
    algorithm: string
    kdf: string
    iterations: number
    salt: string
    nonce: string
  }
  payload: string
}

export interface RepositoryExport {
  name: string
  backend: string
  repoUrl: string
  password: string
  variables: Record<string, string>
  description: string
}

export interface NotificationExport {
  name: string
  type: string
  settings: Record<string, string>
}

export interface RcloneConfigExport {
  included: boolean
  path: string
  content: string
}

export interface ClientConfigExport {
  // Older recovery packs carried browser-local scripts; new packs store them server-side.
  savedScripts?: unknown[]
  scriptNotificationRefs?: Record<string, { name: string; type: string }>
  generatedFiles?: GeneratedFile[]
  selectedGeneratedFileName?: string
  theme?: string
  locale?: string
}

export interface ConfigImportResult {
  repositoriesCreated: number
  repositoriesUpdated: number
  repositoriesDeleted: number
  repositoriesSkipped: number
  notificationsCreated: number
  notificationsUpdated: number
  notificationsDeleted: number
  notificationsSkipped: number
  defaultVariablesRestored: number
  defaultVariablesDeleted: number
  rcloneConfigRestored: boolean
  rcloneConfigRemoved: boolean
  scriptsIncluded?: boolean
  client?: ClientConfigExport
}

export async function loginAdmin(username: string, password: string): Promise<LoginResult> {
  return request<LoginResult>('/api/v1/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password })
  })
}

export async function logoutAdmin(): Promise<void> {
  await request<{ loggedOut: boolean }>('/api/v1/auth/logout', { method: 'POST' })
}

export async function getCurrentUser(): Promise<AuthUser> {
  return request<AuthUser>('/api/v1/auth/me')
}

// Everything the first screen needs in one round trip. `insights` is null until
// the server has built an overview once; then fetch /insights.
export interface BootstrapData {
  user: AuthUser
  system: SystemInfo
  backends: BackendTemplate[]
  notificationTemplates: NotificationTemplate[]
  repositories: Repository[]
  storages: StorageProfile[]
  notifications: NotificationChannel[]
  insights: InsightSummary | null
}

export async function getBootstrap(): Promise<BootstrapData> {
  return request<BootstrapData>('/api/v1/bootstrap')
}

export async function getSystemInfo(): Promise<SystemInfo> {
  return request<SystemInfo>('/api/v1/system/info')
}

export async function getRcloneStatus(): Promise<RcloneStatus> {
  return request<RcloneStatus>('/api/v1/settings/rclone')
}

export async function updateRcloneBinary(): Promise<RcloneOperationResult> {
  return request<RcloneOperationResult>('/api/v1/settings/rclone/update', { method: 'POST' })
}

export async function importRcloneConfig(): Promise<RcloneOperationResult> {
  return request<RcloneOperationResult>('/api/v1/settings/rclone/import-config', { method: 'POST' })
}

export async function listRcloneRemotes(): Promise<RcloneRemote[]> {
  const response = await request<{ items: RcloneRemote[] }>('/api/v1/settings/rclone/remotes')
  return response.items
}

export async function listBackends(): Promise<BackendTemplate[]> {
  const response = await request<{ items: BackendTemplate[] }>('/api/v1/backends')
  return response.items
}

export async function listRepositories(): Promise<Repository[]> {
  const response = await request<{ items: Repository[] }>('/api/v1/repositories')
  return response.items
}

export async function createRepository(input: RepositoryInput): Promise<Repository> {
  return request<Repository>('/api/v1/repositories', jsonInit('POST', input))
}

export async function updateRepository(id: string, input: RepositoryInput): Promise<Repository> {
  return request<Repository>(`/api/v1/repositories/${encodeURIComponent(id)}`, jsonInit('PUT', input))
}

export interface StorageProfile {
  id: string
  name: string
  backend: string
  variables: Record<string, string>
  secretFields: string[]
  description: string
  repositoryCount: number
  createdAt: string
  updatedAt: string
}

export interface StorageInput {
  name: string
  backend: string
  variables: Record<string, string>
  description: string
}

export async function listStorages(): Promise<StorageProfile[]> {
  const response = await request<{ items: StorageProfile[] }>('/api/v1/storages')
  return response.items
}

export async function createStorage(input: StorageInput): Promise<StorageProfile> {
  return request<StorageProfile>('/api/v1/storages', jsonInit('POST', input))
}

export async function updateStorage(id: string, input: StorageInput): Promise<StorageProfile> {
  return request<StorageProfile>(`/api/v1/storages/${encodeURIComponent(id)}`, jsonInit('PUT', input))
}

export async function removeStorage(id: string): Promise<void> {
  await request<{ deleted: boolean }>(`/api/v1/storages/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export async function removeRepository(id: string): Promise<void> {
  await request<{ deleted: boolean }>(`/api/v1/repositories/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export interface ServerScript {
  id: string
  repositoryName: string
  savedAt: string
  input?: unknown
  files: GeneratedFile[]
}

export interface ServerScriptList {
  items: ServerScript[]
  legacyFiles: GeneratedFile[]
}

export async function generateScript(input: ScriptGenerateInput): Promise<ScriptGenerateResult> {
  return request<ScriptGenerateResult>('/api/v1/scripts/generate', jsonInit('POST', input))
}

export async function listScripts(): Promise<ServerScriptList> {
  return request<ServerScriptList>('/api/v1/scripts')
}

// Generates files and stores them on the server; an id regenerates that record.
export async function saveScript(input: ScriptGenerateInput, id = ''): Promise<ServerScript> {
  return id
    ? request<ServerScript>(`/api/v1/scripts/${encodeURIComponent(id)}`, jsonInit('PUT', input))
    : request<ServerScript>('/api/v1/scripts', jsonInit('POST', input))
}

export async function updateScriptFile(id: string, name: string, content: string): Promise<void> {
  await request<{ saved: boolean }>(`/api/v1/scripts/${encodeURIComponent(id)}/file`, jsonInit('PUT', { name, content }))
}

export async function deleteScript(id: string): Promise<void> {
  await request<{ deleted: boolean }>(`/api/v1/scripts/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export async function deleteLegacyScriptFile(name: string): Promise<void> {
  await request<{ deleted: boolean }>(`/api/v1/scripts/legacy/file?name=${encodeURIComponent(name)}`, { method: 'DELETE' })
}

export async function clearScripts(): Promise<void> {
  await request<{ cleared: boolean }>('/api/v1/scripts', { method: 'DELETE' })
}

export async function migrateBrowserScripts(scripts: unknown[], legacyFiles: GeneratedFile[]): Promise<{ imported: number; legacyImported: number }> {
  return request<{ imported: number; legacyImported: number }>('/api/v1/scripts/migrate', jsonInit('POST', { scripts, legacyFiles }))
}

export async function listSnapshots(repositoryId: string): Promise<Snapshot[]> {
  const response = await request<{ items: Snapshot[] }>(`/api/v1/snapshots?repositoryId=${encodeURIComponent(repositoryId)}`)
  return response.items
}

export interface SnapshotDeletion {
  id: string
  repositoryId: string
  status: 'verifying' | 'forgetting' | 'pruning' | 'succeeded' | 'failed'
  count: number
  forgotten: boolean
  message?: string
  createdAt: string
}

export async function removeSnapshots(repositoryId: string, snapshotIds: string[], clearAll = false, confirmation = ''): Promise<SnapshotDeletion> {
  return request<SnapshotDeletion>('/api/v1/snapshots/delete', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ repositoryId, snapshotIds, clearAll, confirmation })
  })
}

export async function latestSnapshotDeletion(repositoryId: string): Promise<SnapshotDeletion | null> {
  const result = await request<{ job: SnapshotDeletion | null }>(`/api/v1/snapshot-deletions?repositoryId=${encodeURIComponent(repositoryId)}`)
  return result.job
}

export async function getSnapshotDeletion(id: string): Promise<SnapshotDeletion> {
  return request<SnapshotDeletion>(`/api/v1/snapshot-deletions/${encodeURIComponent(id)}`)
}

export async function getInsights(refresh = false): Promise<InsightSummary> {
  return request<InsightSummary>('/api/v1/insights' + (refresh ? '?refresh=1' : ''))
}

export async function getStaleSettings(): Promise<StaleSettings> {
  return request<StaleSettings>('/api/v1/settings/stale-hours')
}

export async function saveStaleSettings(settings: StaleSettings): Promise<StaleSettings> {
  return request<StaleSettings>('/api/v1/settings/stale-hours', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(settings) })
}

export async function listNotificationTemplates(): Promise<NotificationTemplate[]> {
  const response = await request<{ items: NotificationTemplate[] }>('/api/v1/notifications/templates')
  return response.items
}

export async function listNotifications(): Promise<NotificationChannel[]> {
  const response = await request<{ items: NotificationChannel[] }>('/api/v1/notifications')
  return response.items
}

export async function createNotification(input: NotificationInput): Promise<NotificationChannel> {
  return request<NotificationChannel>('/api/v1/notifications', jsonInit('POST', input))
}

export async function updateNotification(id: string, input: NotificationInput): Promise<NotificationChannel> {
  return request<NotificationChannel>(`/api/v1/notifications/${encodeURIComponent(id)}`, jsonInit('PUT', input))
}

export async function testNotification(id: string): Promise<void> {
  await request<{ tested: boolean }>(`/api/v1/notifications/${encodeURIComponent(id)}/test`, { method: 'POST' })
}

export async function removeNotification(id: string): Promise<void> {
  await request<{ deleted: boolean }>(`/api/v1/notifications/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export async function getDefaultVariables(): Promise<Record<string, string>> {
  const response = await request<{ variables: Record<string, string> }>('/api/v1/settings/default-variables')
  return response.variables
}

export async function saveDefaultVariables(variables: Record<string, string>): Promise<Record<string, string>> {
  const response = await request<{ variables: Record<string, string> }>('/api/v1/settings/default-variables', jsonInit('PUT', { variables }))
  return response.variables
}

export async function listAppLogs(filters: AppLogFilters, beforeId: number, signal: AbortSignal): Promise<AppLogPage> {
  const params = new URLSearchParams({ limit: '50' })
  if (filters.query.trim()) params.set('query', filters.query.trim())
  if (filters.category) params.set('category', filters.category)
  if (filters.status) params.set('status', filters.status)
  if (beforeId) params.set('beforeId', String(beforeId))
  return request<AppLogPage>(`/api/v1/settings/logs?${params.toString()}`, { signal })
}

export async function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  await request<{ changed: boolean }>('/api/v1/settings/password', jsonInit('POST', { currentPassword, newPassword }))
}

export async function exportConfig(password: string, client: ClientConfigExport): Promise<EncryptedRecoveryPack> {
  return request<EncryptedRecoveryPack>('/api/v1/settings/export', jsonInit('POST', { password, client }))
}

export async function importConfig(pack: unknown, password: string): Promise<ConfigImportResult> {
  return request<ConfigImportResult>('/api/v1/settings/import', jsonInit('POST', { password, pack }))
}

function jsonInit(method: string, body: unknown): RequestInit {
  return {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, { ...init, credentials: 'same-origin' })
  const body = (await response.json().catch(() => ({ success: false }))) as ApiResponse<T>
  if (!response.ok || !body.success || body.data === undefined) {
    throw new ApiRequestError(body.error?.message || `Request failed: ${response.status}`, response.status, body.error?.code || 'REQUEST_FAILED')
  }
  return body.data
}
