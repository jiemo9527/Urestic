import { test, expect } from '@playwright/test'
import { routeApi } from './api-fixture.js'

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  for (const locale of ['zh-CN', 'en-US']) {
    test(`GitHub repository link opens safely at ${viewport.width}px in ${locale}`, async ({ page, context }) => {
      await page.setViewportSize(viewport)
      const errors = []
      page.on('pageerror', error => errors.push(error.message))
      await page.addInitScript(locale => localStorage.setItem('urestic.locale', locale), locale)
      await routeApi(page, async route => {
        const path = new URL(route.request().url()).pathname
        const data = path.endsWith('/auth/me') ? { username: 'fixture' }
          : path.endsWith('/system/info') ? { name: 'Urestic', version: 'test' }
          : { items: [] }
        await route.fulfill({ json: { success: true, data } })
      })
      // Exercise the outbound navigation without contacting GitHub.
      await context.route('https://github.com/jiemo9527/Urestic', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>Repository target fixture</title>' }))
      await page.goto('/storages')
      const link = page.getByRole('link', { name: locale === 'zh-CN' ? 'GitHub 仓库（新标签页打开）' : 'GitHub repository (opens in a new tab)', exact: true })
      await expect(link).toBeVisible()
      await expect(link).toHaveAttribute('href', 'https://github.com/jiemo9527/Urestic')
      await expect(link).toHaveAttribute('target', '_blank')
      await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
      await expect(link.locator('svg path')).not.toHaveCount(0)
      await link.focus()
      await expect(link).toBeFocused()
      const popupPromise = page.waitForEvent('popup')
      await link.press('Enter')
      const popup = await popupPromise
      await popup.waitForLoadState()
      await expect(popup).toHaveURL('https://github.com/jiemo9527/Urestic')
      expect(await popup.evaluate(() => window.opener === null && document.referrer === '')).toBe(true)
      await expect(page).toHaveURL(/\/storages$/)
      await popup.close()
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0)
      expect(errors).toEqual([])
    })
  }
}
