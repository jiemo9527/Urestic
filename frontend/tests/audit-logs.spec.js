import { test, expect } from '@playwright/test'
import { routeApi } from './api-fixture.js'

const timestamp = '2026-12-02T11:00:00Z'
const failure = { id: 103, time: timestamp, category: 'snapshot', action: 'delete_snapshots', status: 'failed', ip: '198.51.100.7', message: 'job_id="job-fixture" stage="prune" forgotten="true"' }
const success = { id: 102, time: timestamp, category: 'repository', action: 'create_repository', status: 'success', message: 'name="测试仓库"' }
const previous = { ...success, id: 101, action: 'update_repository' }

test('audit history filters server-side and pages without offering deletion', async ({ page }) => {
  const errors = []
  let sessionExpired = false
  page.on('pageerror', error => errors.push(error.message))
  await routeApi(page, async route => {
    const url = new URL(route.request().url())
    let data = { items: [] }
    if (url.pathname.endsWith('/auth/me')) data = { username: 'fixture' }
    if (url.pathname.endsWith('/settings/logs')) {
      if (sessionExpired) {
        await route.fulfill({ status: 401, json: { success: false, error: { code: 'UNAUTHENTICATED', message: '请先登录管理员账号。' } } })
        return
      }
      const filters = url.searchParams
      if (filters.get('beforeId') === '102') data = { items: [previous] }
      else if (filters.get('category') === 'snapshot' && filters.get('status') === 'failed' && filters.get('query') === 'job-fixture') data = { items: [failure] }
      else data = { items: [failure, success], nextBeforeId: 102 }
    }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.goto('/settings')
  await page.getByRole('button', { name: '日志', exact: true }).click()
  await expect(page.getByRole('heading', { name: '操作与异常日志' })).toBeVisible()
  await expect(page.getByText('create_repository', { exact: true })).toBeVisible()
  await expect(page.getByText('来源 IP', { exact: true })).toBeVisible()
  await expect(page.getByText('198.51.100.7', { exact: true })).toBeVisible()
  // Entries recorded before the IP column existed carry no address.
  await expect(page.getByText('—', { exact: true })).toHaveCount(1)
  await expect(page.getByRole('button', { name: '清除日志' })).toHaveCount(0)
  await page.getByRole('button', { name: '下一页' }).click()
  await expect(page.getByText('update_repository', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '上一页' }).click()
  await expect(page.getByText('create_repository', { exact: true })).toBeVisible()
  await page.getByLabel('类别', { exact: true }).selectOption('snapshot')
  await page.getByLabel('结果', { exact: true }).selectOption('failed')
  await page.getByRole('searchbox', { name: '关键词' }).fill('job-fixture')
  await page.getByRole('button', { name: '查询日志' }).click()
  await expect(page.getByText('create_repository', { exact: true })).toHaveCount(0)
  await expect(page.getByText('失败', { exact: true }).last()).toBeVisible()
  await expect(page.getByText(/stage="prune"/)).toBeVisible()
  await expect(page.getByRole('button', { name: '下一页' })).toBeDisabled()
  sessionExpired = true
  await page.getByRole('button', { name: '查询日志' }).click()
  await expect(page.getByText(/stage="prune"/)).toHaveCount(0)
  await expect(page.getByText('请先登录管理员账号。')).toBeVisible()
  expect(errors).toEqual([])
})
