// Routes /api/v1/** to a spec's handler and answers /bootstrap by asking that
// same handler for each first-screen endpoint, so fixtures only describe the
// individual resources once.
const parts = {
  user: '/auth/me',
  system: '/system/info',
  backends: '/backends',
  notificationTemplates: '/notifications/templates',
  repositories: '/repositories',
  storages: '/storages',
  notifications: '/notifications',
  insights: '/insights'
}
const lists = new Set(['backends', 'notificationTemplates', 'repositories', 'storages', 'notifications'])

export async function routeApi(page, handler) {
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    if (!url.pathname.endsWith('/api/v1/bootstrap')) return handler(route)
    const data = {}
    for (const [key, path] of Object.entries(parts)) {
      let reply
      const fakeUrl = `${url.origin}/api/v1${path}`
      await handler({
        request: () => ({ url: () => fakeUrl, method: () => 'GET', postDataJSON: () => null, postData: () => null, headers: () => ({}) }),
        fulfill: async (value) => { reply = value },
        continue: async () => {},
        fallback: async () => {}
      })
      if (key === 'user' && reply?.status && reply.status !== 200) {
        await route.fulfill(reply)
        return
      }
      const body = reply?.json?.data
      data[key] = lists.has(key) ? (Array.isArray(body?.items) ? body.items : []) : (body && Object.keys(body).length && !Array.isArray(body.items) ? body : null)
    }
    data.system = data.system || { name: 'Urestic fixture', version: 'test' }
    await route.fulfill({ status: 200, json: { success: true, data } })
  })
}
