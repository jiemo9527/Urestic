import { test, expect } from '@playwright/test'
import { routeApi } from './api-fixture.js'

const initialRepo = { id: 'repo-fixture', name: 'fixture', backend: 'r2', repoUrl: 's3:https://example.invalid/fixture', variables: { r2_bucket: 'fixture', r2_secret_access_key: '********' }, secretFields: ['r2_secret_access_key'], description: 'before' }
const channel = { id: 'channel-fixture', name: '通知示例', type: 'telegram' }
const endpoints = [{ id: 'r2', name: 'R2', repoExample: 's3:<bucket>', fields: ['r2_bucket', 'r2_secret_access_key'] }]

async function fixture(page) {
  let repository = structuredClone(initialRepo)
  const updates = []
  const generations = []
  const server = { scripts: [], legacy: [], migrations: [] }
  let nextId = 1
  const filesFor = (params) => [{ name: `fixture-backup.${params.scriptType === 'js' ? 'js' : 'py'}`, language: 'text', content: `main:${params.sourceDirs.join(',')}` }, { name: 'fixture-config.json', language: 'json', content: JSON.stringify({ source_dirs: params.sourceDirs }) }]
  await routeApi(page, async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    let data = { items: [] }
    if (path.endsWith('/auth/me')) data = { username: 'fixture' }
    if (path.endsWith('/backends')) data = { items: endpoints }
    if (path.endsWith('/repositories')) data = { items: [repository] }
    if (path.endsWith(`/repositories/${repository.id}`) && request.method() === 'PUT') {
      const changes = request.postDataJSON()
      updates.push(changes)
      repository = { ...repository, name: changes.name, description: changes.description }
      data = repository
    }
    if (path.endsWith('/notifications')) data = { items: [channel] }
    const method = request.method()
    const scriptMatch = path.match(/\/scripts\/([0-9a-f]{32})$/)
    if (path.endsWith('/api/v1/scripts') && method === 'GET') data = { items: server.scripts, legacyFiles: server.legacy }
    if (path.endsWith('/api/v1/scripts') && method === 'DELETE') { server.scripts = []; server.legacy = []; data = { cleared: true } }
    if ((path.endsWith('/api/v1/scripts') && method === 'POST') || (scriptMatch && method === 'PUT')) {
      const params = request.postDataJSON()
      generations.push(params)
      const id = scriptMatch?.[1] || String(nextId++).padStart(32, '0')
      const { resticPassword, ...input } = params
      data = { id, repositoryName: repository.name, savedAt: new Date().toISOString(), input, files: filesFor(params) }
      server.scripts = [data, ...server.scripts.filter((item) => item.id !== id)]
    }
    if (path.endsWith('/scripts/migrate')) {
      const body = request.postDataJSON()
      server.migrations.push(body)
      let imported = 0
      for (const item of body.scripts) if (!server.scripts.some((saved) => saved.id === item.id)) { server.scripts.push({ ...item, repositoryName: repository.name }); imported++ }
      for (const file of body.legacyFiles) if (!server.legacy.some((saved) => saved.name === file.name)) server.legacy.push(file)
      data = { imported, legacyImported: body.legacyFiles.length }
    }
    await route.fulfill({ json: { success: true, data } })
  })
  return { updates, generations, server }
}

test('saved repository edits in place with blank protected inputs and a working cancel', async ({ page }) => {
  const { updates } = await fixture(page)
  await page.goto('/repositories')
  const edit = page.getByRole('button', { name: '修改', exact: true })
  await edit.click()
  await expect(page.getByRole('heading', { name: '修改仓库' })).toBeVisible()
  await expect(page.getByLabel('r2_bucket')).toHaveValue('fixture')
  // Account credentials now live on storage objects, not on the repository form.
  await expect(page.getByLabel('r2_secret_access_key')).toHaveCount(0)
  const form = page.locator('.repository-form')
  await expect(form.locator('input[type=password]').first()).toHaveValue('')
  await form.locator('input').first().fill('discard me')
  await form.getByRole('button', { name: '取消编辑' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(updates).toHaveLength(0)
  await edit.click()
  await form.locator('input').first().fill('fixture-renamed')
  await form.getByRole('button', { name: '保存修改' }).click()
  await expect(page.getByRole('heading', { name: 'fixture-renamed' })).toBeVisible()
  expect(updates).toHaveLength(1)
  expect(updates[0]).toMatchObject({ name: 'fixture-renamed', password: '', variables: { r2_bucket: 'fixture' } })
  expect(JSON.stringify(updates[0])).not.toContain('********')
})

test('repositories switch between card and list view, filter, and remember the choice', async ({ page }) => {
  await fixture(page)
  await page.goto('/repositories')
  await expect(page.locator('.repo-card')).toHaveCount(1)
  await page.getByRole('button', { name: '列表' }).click()
  await expect(page.locator('.repo-card')).toHaveCount(0)
  const row = page.getByRole('row').filter({ hasText: 'fixture' })
  await expect(row).toContainText('s3:https://example.invalid/fixture')
  await page.getByRole('searchbox', { name: '搜索名称、地址、存储对象…' }).fill('no-such-repo')
  await expect(row).toHaveCount(0)
  await expect(page.getByText('没有符合条件的仓库。')).toBeVisible()
  await page.getByRole('searchbox', { name: '搜索名称、地址、存储对象…' }).fill('')
  await page.reload()
  await expect(page.getByRole('button', { name: '列表' })).toHaveAttribute('aria-pressed', 'true')
  await row.getByRole('button', { name: '修改 fixture' }).click()
  await expect(page.getByRole('dialog')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('button', { name: '卡片' }).click()
  await expect(page.locator('.repo-card')).toHaveCount(1)
})

test('script generation rejects empty or abnormal source directories before calling the server', async ({ page }) => {
  const { generations } = await fixture(page)
  await page.goto('/scripts')
  const form = page.locator('.config-panel')
  const submit = form.locator('button[type=submit]')
  const error = page.locator('.message-stack .error')
  await form.locator('textarea').first().fill(' , ')
  await submit.click()
  await expect(error).toHaveText('备份源目录不能为空。')
  await form.locator('textarea').first().fill('/ok, relative/dir')
  await submit.click()
  await expect(error).toContainText('必须是绝对路径')
  await form.locator('textarea').first().fill('/var/../etc')
  await submit.click()
  await expect(error).toContainText('.. 路径段')
  expect(generations).toHaveLength(0)
  await form.locator('textarea').first().fill('/var/www, D:\\data')
  await submit.click()
  await expect(page.locator('.saved-script-card')).toHaveCount(1)
  expect(generations.at(-1).sourceDirs).toEqual(['/var/www', 'D:\\data'])
})

test('saved script opens visual settings after reload and updates only its own files', async ({ page }) => {
  const { generations } = await fixture(page)
  await page.goto('/scripts')
  const form = page.locator('.config-panel')
  await form.locator('textarea').first().fill('/before')
  await form.getByLabel('keepLast', { exact: true }).fill('3')
  await form.getByLabel(/通知示例/).check()
  await form.locator('button[type=submit]').click()
  await expect(page.locator('.saved-script-card').getByText('fixture-backup.py', { exact: true })).toBeVisible()
  const downloadPromise = page.waitForEvent('download')
  await page.locator('.code-panel').getByRole('button').click()
  expect((await downloadPromise).suggestedFilename()).toBe('fixture-backup.py')
  await form.locator('textarea').first().fill('/other')
  await form.locator('button[type=submit]').click()
  let cards = page.locator('.saved-script-card')
  await expect(cards).toHaveCount(2)
  await page.reload()
  cards = page.locator('.saved-script-card')
  await cards.filter({ hasText: '/before' }).getByRole('button', { name: '修改配置' }).click()
  await expect(form.locator('textarea').first()).toHaveValue('/before')
  await expect(form.getByLabel('keepLast', { exact: true })).toHaveValue('3')
  await expect(form.getByLabel(/通知示例/)).toBeChecked()
  await form.locator('textarea').first().fill('/after')
  await form.getByLabel('keepLast', { exact: true }).fill('4')
  await form.getByLabel(/通知示例/).uncheck()
  await form.getByLabel('脚本类型', { exact: true }).selectOption('js')
  page.once('dialog', (dialog) => dialog.accept())
  await form.getByRole('button', { name: '保存并重新生成' }).click()
  await expect(cards.filter({ hasText: '/after' })).toContainText('fixture-backup.js')
  await expect(cards.filter({ hasText: '/after' })).not.toContainText('fixture-backup.py')
  await expect(cards.filter({ hasText: '/other' })).toContainText('fixture-backup.py')
  expect(generations.at(-1)).toMatchObject({ sourceDirs: ['/after'], retention: { keepLast: 4 }, notify: { enabled: false } })
  await page.reload()
  await expect(cards.filter({ hasText: '/after' })).toContainText('fixture-backup.js')
})

test('browser-only scripts migrate to the server once and legacy edits keep the original files', async ({ page }) => {
  const { server } = await fixture(page)
  await page.addInitScript(({ repo }) => {
    if (sessionStorage.getItem('fixture-seeded')) return
    sessionStorage.setItem('fixture-seeded', '1')
    const config = { mode: 'backup', restic_repository: repo.repoUrl, restic_password: 'fixture-private-old-password', source_dirs: ['/legacy'], tags: ['old'], retention: { keepLast: 6 }, notify: { channelIds: ['channel-fixture'], events: ['backup_failed'], channels: [{ settings: { bot_token: 'fixture-private-token' } }] } }
    localStorage.setItem('urestic.generatedFiles', JSON.stringify([{ name: 'fixture-backup.py', language: 'python', content: 'legacy code' }, { name: 'fixture-config.json', language: 'json', content: JSON.stringify(config) }, { name: 'fixture-crontab.txt', language: 'text', content: '0 2 * * * /bin/sh -c example' }]))
  }, { repo: initialRepo })
  await page.goto('/scripts')
  const form = page.locator('.config-panel')
  await page.locator('.generated-file-card').filter({ hasText: 'fixture-backup.py' }).getByRole('button', { name: '修改配置' }).click()
  await expect(form.locator('textarea').first()).toHaveValue('/legacy')
  await expect(form.getByLabel('keepLast', { exact: true })).toHaveValue('6')
  await expect(form.getByLabel(/通知示例/)).toBeChecked()
  await form.locator('button[type=submit]').click()
  await expect(page.locator('.saved-script-card')).toHaveCount(1)
  await expect(page.locator('.generated-file-card').filter({ hasText: 'fixture-crontab.txt' })).toBeVisible()
  expect(server.migrations).toHaveLength(1)
  expect(server.legacy.map((file) => file.name)).toContain('fixture-backup.py')
  expect(await page.evaluate(() => [localStorage.getItem('urestic.generatedFiles'), localStorage.getItem('urestic.savedScripts')])).toEqual([null, null])
  const saved = JSON.stringify(server.scripts.map((item) => item.input))
  expect(saved).not.toContain('fixture-private-old-password')
  expect(saved).not.toContain('fixture-private-token')
  await page.reload()
  await expect(page.locator('.saved-script-card')).toHaveCount(1)
  expect(server.migrations).toHaveLength(1)
})

test('old recovery pack scripts are uploaded with references reconnected to new IDs', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const { server } = await fixture(page)
  const client = {
    savedScripts: [{ id: 'abcdefabcdefabcdefabcdefabcdef12', repositoryName: initialRepo.name, savedAt: '2026-12-02T00:00:00Z', input: {
      repositoryId: 'old-repo-id', mode: 'restore', scriptType: 'python', secretMode: 'placeholder',
      tags: ['restore-tag'], options: { host: 'restore-host' }, restore: { snapshotId: 'abcdef12', targetDir: '/restore/into', includePaths: ['/input/data'] },
      notify: { enabled: true, channelIds: ['old-channel-id'], events: ['backup_failed'] }
    }, files: [{ name: 'restored.py', content: 'restored fixture', language: 'python' }] }],
    generatedFiles: [],
    scriptNotificationRefs: { 'old-channel-id': { name: channel.name, type: channel.type } }
  }
  await page.route('**/api/v1/settings/import', async route => {
    await route.fulfill({ json: { success: true, data: { client } } })
  })
  await page.goto('/settings')
  await page.getByRole('button', { name: '恢复包', exact: true }).click()
  await page.getByLabel('导入密码', { exact: true }).fill('fixture-import-password')
  page.once('dialog', (dialog) => dialog.accept())
  await page.locator('input[type=file]').setInputFiles({ name: 'fixture.json', mimeType: 'application/json', buffer: Buffer.from('{}') })
  await expect.poll(() => server.scripts[0]?.input).toMatchObject({
    repositoryId: initialRepo.id,
    notify: { channelIds: [channel.id] }
  })
  await page.goto('/scripts')
  await page.locator('.saved-script-card').getByRole('button', { name: '修改配置' }).click()
  const form = page.locator('.config-panel')
  await expect(form.getByLabel('目标仓库', { exact: true })).toHaveValue(initialRepo.id)
  await expect(form.getByLabel('恢复目标目录', { exact: true })).toHaveValue('/restore/into')
  await expect(form.getByLabel('Snapshot ID', { exact: true })).toHaveValue('abcdef12')
  await expect(form.getByRole('button', { name: '保存并重新生成' })).toBeEnabled()
})
