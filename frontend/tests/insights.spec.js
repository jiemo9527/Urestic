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

const repositories = [
  { id: 'repo-daily', name: 'daily-r2', backend: 'r2', repoUrl: 's3:fixture/daily', variables: {}, secretFields: [] },
  { id: 'repo-weekly', name: 'weekly-b2', backend: 'b2', repoUrl: 'b2:fixture:weekly', variables: {}, secretFields: [] },
  { id: 'repo-broken', name: 'broken-s3', backend: 's3', repoUrl: 's3:fixture/broken', variables: {}, secretFields: [] }
]

function insights(weeklyHours) {
  const now = Date.now()
  const iso = hoursAgo => new Date(now - hoursAgo * 3600e3).toISOString()
  return {
    repositoryCount: 3, snapshotCount: 12, staleHours: 48, totalSize: 3 * 1024 ** 3 + 512 * 1024 ** 2,
    generatedAt: new Date(now).toISOString(), cached: false,
    repositories: [
      { id: 'repo-daily', name: 'daily-r2', backend: 'r2', snapshotCount: 10, lastBackup: iso(5), ageHours: 5, staleHours: 48, stale: false,
        stats: { totalSize: 3 * 1024 ** 3, uncompressedSize: 6 * 1024 ** 3, compressionRatio: 2, snapshotCount: 10, checkedAt: iso(0) } },
      { id: 'repo-weekly', name: 'weekly-b2', backend: 'b2', snapshotCount: 2, lastBackup: iso(100), ageHours: 100, staleHours: weeklyHours, stale: 100 > weeklyHours,
        stats: { totalSize: 512 * 1024 ** 2, uncompressedSize: 0, compressionRatio: 0, snapshotCount: 2, checkedAt: iso(0) } },
      { id: 'repo-broken', name: 'broken-s3', backend: 's3', snapshotCount: 0, lastBackup: null, ageHours: 0, staleHours: 48, stale: false, error: 'restic 执行失败' }
    ],
    hosts: [{ name: 'weekly-host', lastBackup: iso(100), ageHours: 100, stale: 100 > weeklyHours, staleHours: weeklyHours }],
    tags: [{ name: 'nightly', lastBackup: iso(5), ageHours: 5, stale: false, staleHours: 48 }],
    paths: [],
    failures: [{ repository: 'broken-s3', error: 'restic 执行失败' }]
  }
}

async function setup(page) {
  let stale = { defaultHours: 48, repositories: {} }
  const saved = []
  const insightQueries = []
  await routeApi(page, async route => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    let data = { items: [] }
    if (path.endsWith('/auth/me')) data = { username: 'fixture' }
    else if (path.endsWith('/system/info')) data = { name: 'Urestic fixture', version: '261206.2', mode: 'test', dataDir: '/d', databasePath: '/d/db' }
    else if (path.endsWith('/settings/rclone')) data = { installed: false }
    else if (path.endsWith('/repositories')) data = { items: repositories }
    else if (path.endsWith('/notifications')) data = { items: [
      { id: 'tg-1', name: 'ops-telegram', type: 'telegram', config: {} },
      { id: 'mail-1', name: 'ops-mail', type: 'email', config: {} }
    ] }
    else if (path.endsWith('/settings/stale-hours')) {
      if (request.method() === 'PUT') { stale = request.postDataJSON(); saved.push(stale) }
      data = stale
    } else if (path.endsWith('/insights')) {
      insightQueries.push(url.search)
      data = insights(stale.repositories['repo-weekly'] || stale.defaultHours)
    }
    await route.fulfill({ status: 200, json: { success: true, data } })
  })
  return { saved, insightQueries }
}

test('dashboard shows per-repository storage, freshness and failures', async ({ page }) => {
  await setup(page)
  await page.goto('/dashboard')
  await expect(page.locator('.version-chip')).toHaveText('v261206.2')
  await expect(page.getByText('3.50 GiB', { exact: true })).toBeVisible()
  const daily = page.getByRole('row').filter({ hasText: 'daily-r2' })
  await expect(daily).toContainText('3.00 GiB')
  await expect(daily).toContainText('6.00 GiB')
  await expect(daily).toContainText('2.00×')
  const weekly = page.getByRole('row').filter({ hasText: 'weekly-b2' })
  await expect(weekly).toContainText('512.00 MiB')
  await expect(weekly.locator('.bad')).toBeVisible()
  await expect(page.getByRole('row').filter({ hasText: 'broken-s3' })).toContainText('查询失败')
  await expect(page.locator('.mini-row').filter({ hasText: '仓库 · weekly-b2' })).toBeVisible()
})

test('per-repository stale threshold is saved and forces a recompute', async ({ page }) => {
  const { saved, insightQueries } = await setup(page)
  await page.goto('/settings')
  await page.getByRole('button', { name: '过期阈值', exact: true }).click()
  await page.getByLabel('weekly-b2').fill('192')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page.getByText('过期阈值已保存。')).toBeVisible()
  expect(saved.at(-1)).toEqual({ defaultHours: 48, repositories: { 'repo-weekly': 192 } })
  await expect.poll(() => insightQueries.includes('?refresh=1')).toBe(true)
  await page.goto('/dashboard')
  const weekly = page.getByRole('row').filter({ hasText: 'weekly-b2' })
  await expect(weekly).toContainText('/ 192h')
  await expect(weekly.locator('.bad')).toHaveCount(0)
})

test('saved repository cards show stored size and last backup', async ({ page }) => {
  await setup(page)
  await page.goto('/repositories')
  const daily = page.locator('.repo-card').filter({ hasText: 'daily-r2' })
  await expect(daily.locator('.repo-usage')).toContainText('3.00 GiB · 2.00×')
  await expect(daily.locator('.repo-usage')).toContainText('10 个快照')
  const weekly = page.locator('.repo-card').filter({ hasText: 'weekly-b2' })
  await expect(weekly.locator('.repo-usage')).toContainText('512.00 MiB')
  await expect(weekly.locator('.repo-usage dd.bad')).toBeVisible()
  await expect(page.locator('.repo-card').filter({ hasText: 'broken-s3' }).locator('.repo-usage')).toContainText('查询失败')
})

test('new script preselects Telegram and keeps check optional', async ({ page }) => {
  await setup(page)
  await page.goto('/scripts')
  await expect(page.getByRole('checkbox', { name: 'ops-telegram · telegram' })).toBeChecked()
  await expect(page.getByRole('checkbox', { name: 'ops-mail · email' })).not.toBeChecked()
  const check = page.getByRole('checkbox', { name: '备份后执行 restic check（可选）' })
  await expect(check).not.toBeChecked()
  await expect(page.getByRole('checkbox', { name: 'check 异常通知' })).toHaveCount(0)
  await check.check()
  await expect(page.getByRole('checkbox', { name: 'check 异常通知' })).toBeChecked()
  await expect(page.getByText('默认不执行')).toBeVisible()
})
