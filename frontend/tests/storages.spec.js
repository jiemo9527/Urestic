import { test, expect } from '@playwright/test'
import { routeApi } from './api-fixture.js'

const browserErrors = new WeakMap()
test.beforeEach(async ({ page }) => {
  const errors = []
  browserErrors.set(page, errors)
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
})
test.afterEach(async ({ page }) => {
  expect(browserErrors.get(page)).toEqual([])
})

const backends = [
  { id: 'r2', name: 'Cloudflare R2', repoExample: 's3:<r2_s3_api>/<bucket>/<prefix>', fields: ['r2_s3_api', 'r2_account_id', 'r2_bucket', 'r2_prefix', 'r2_access_key_id', 'r2_secret_access_key'] },
  { id: 'b2', name: 'Backblaze B2', repoExample: 'b2:<bucket>:<prefix>', fields: ['b2_bucket', 'b2_prefix', 'b2_account_id', 'b2_account_key'] },
  { id: 'rclone', name: 'rclone', repoExample: 'rclone:<remote>:<path>', fields: ['rclone_path'] }
]

async function setup(page) {
  const state = {
    storages: [{ id: 'st-1', name: 'cf-main', backend: 'r2', variables: { r2_account_id: 'acc1', r2_access_key_id: 'id-1', r2_secret_access_key: '********' }, secretFields: ['r2_secret_access_key'], description: '', repositoryCount: 1 }],
    repositories: [{ id: 'repo-1', name: 'app', backend: 'r2', storageId: 'st-1', repoUrl: 's3:x/<bucket>', variables: { r2_bucket: 'bkt' }, secretFields: [], description: '' }],
    posts: []
  }
  await routeApi(page, async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const method = request.method()
    let data = { items: [] }
    let status = 200
    if (path.endsWith('/auth/me')) data = { username: 'fixture' }
    else if (path.endsWith('/system/info')) data = { name: 'Urestic fixture', version: 'test' }
    else if (path.endsWith('/settings/rclone')) data = { installed: false }
    else if (path.endsWith('/backends')) data = { items: backends }
    else if (path.endsWith('/storages') && method === 'GET') data = { items: state.storages }
    else if (path.endsWith('/storages') && method === 'POST') {
      const body = request.postDataJSON()
      state.posts.push({ path, body })
      const created = { id: 'st-' + (state.storages.length + 1), ...body, variables: { ...body.variables, r2_secret_access_key: body.variables.r2_secret_access_key ? '********' : '' }, secretFields: ['r2_secret_access_key'], repositoryCount: 0 }
      state.storages.push(created)
      data = created
      status = 201
    } else if (path.endsWith('/repositories') && method === 'GET') data = { items: state.repositories }
    else if (path.endsWith('/repositories') && method === 'POST') {
      const body = request.postDataJSON()
      state.posts.push({ path, body })
      data = { id: 'repo-2', ...body, secretFields: [] }
      status = 201
    } else if (path.endsWith('/insights')) data = { repositoryCount: 1, snapshotCount: 0, repositories: [], hosts: [], tags: [], paths: [], failures: [], totalSize: 0, generatedAt: new Date().toISOString(), cached: false, refreshing: false }
    await route.fulfill({ status, json: { success: true, data } })
  })
  return state
}

test('rclone storage saves a remote and can be selected by a repository', async ({ page }) => {
  const state = await setup(page)
  await page.goto('/storages')
  await page.getByRole('button', { name: '新建存储对象' }).click()
  await page.getByLabel('后端', { exact: true }).selectOption('rclone')
  await expect(page.getByText('凭据仍保存在 rclone.conf')).toBeVisible()
  await page.getByLabel('存储对象名称').fill('drive-main')
  await page.getByLabel('rclone_remote', { exact: true }).fill('my-drive')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(state.posts.at(-1).body).toMatchObject({ backend: 'rclone', variables: { rclone_remote: 'my-drive' } })
  await page.goto('/repositories')
  await page.getByRole('button', { name: '新建仓库' }).click()
  await page.getByLabel('后端', { exact: true }).selectOption('rclone')
  await expect(page.getByLabel('存储对象', { exact: true })).toHaveValue('st-2')
  await expect(page.getByLabel('Repository URL')).toHaveValue('rclone:<remote>:<path>')
  await page.getByLabel('rclone_path', { exact: true }).fill('backups/app')
  await page.getByLabel('仓库名称').fill('drive-app')
  await page.getByLabel('restic 仓库密码').fill('fixture-pass')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(state.posts.at(-1).body).toMatchObject({ storageId: 'st-2', backend: 'rclone', variables: { rclone_path: 'backups/app' } })
})

test('storage objects hold credentials and repositories only pick one', async ({ page }) => {
  const state = await setup(page)
  await page.goto('/storages')
  const card = page.locator('.repo-card').filter({ hasText: 'cf-main' })
  await expect(card).toContainText('********')
  await expect(card.getByRole('button', { name: '删除' })).toBeDisabled()

  // Second Cloudflare account of the same type.
  await page.getByRole('button', { name: '新建存储对象' }).click()
  await page.getByLabel('存储对象名称').fill('cf-second')
  await page.getByLabel('r2_account_id').fill('acc2')
  await page.getByLabel('r2_access_key_id').fill('id-2')
  await page.getByLabel('r2_secret_access_key').fill('fixture-secret')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page.getByText('存储对象已保存。')).toBeVisible()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(state.posts.at(-1).body).toMatchObject({ name: 'cf-second', backend: 'r2', variables: { r2_account_id: 'acc2', r2_secret_access_key: 'fixture-secret' } })
  await expect(page.locator('.repo-card').filter({ hasText: 'cf-second' })).toBeVisible()

  // Repository form: no credential inputs, only storage selection + bucket/prefix.
  await page.goto('/repositories')
  await expect(page.locator('.repo-card').filter({ hasText: 'app' })).toContainText('存储对象 · cf-main')
  await page.getByRole('button', { name: '新建仓库' }).click()
  await expect(page.getByLabel('r2_secret_access_key')).toHaveCount(0)
  await expect(page.getByLabel('r2_access_key_id')).toHaveCount(0)
  await expect(page.getByLabel('r2_bucket')).toBeVisible()
  const select = page.getByLabel('存储对象', { exact: true })
  await select.selectOption({ label: 'cf-second' })
  await page.getByLabel('仓库名称').fill('new-repo')
  await page.getByLabel('Repository URL').fill('s3:x/<bucket>')
  await page.getByLabel('restic 仓库密码').fill('repo-pass')
  await page.getByLabel('r2_bucket').fill('bucket-2')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  const posted = state.posts.find((item) => item.path.endsWith('/repositories')).body
  expect(posted.storageId).toBe('st-2')
  expect(posted.variables).toEqual({ r2_bucket: 'bucket-2' })

  // B2 has no storage yet: the picker says so.
  await page.getByRole('button', { name: '新建仓库' }).click()
  await page.getByLabel('后端', { exact: true }).selectOption('b2')
  await expect(select.locator('option').first()).toHaveText('该类型还没有存储对象，请先添加')
})
