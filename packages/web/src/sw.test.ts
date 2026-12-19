import { afterEach, expect, test, vi } from 'vitest'

afterEach(() => {
  vi.unstubAllGlobals()
})

async function worker() {
  const origin = 'https://app.example'
  const cache = {
    match: vi.fn<Cache['match']>().mockResolvedValue(undefined),
    put: vi.fn<Cache['put']>().mockResolvedValue(undefined),
    keys: vi.fn().mockResolvedValue([]),
  }
  const caches = {
    open: vi.fn().mockResolvedValue(cache),
    keys: vi.fn().mockResolvedValue([]),
    delete: vi.fn().mockResolvedValue(true),
  }
  const fetch = vi.fn().mockResolvedValue(new Response('new'))
  const claim = vi.fn()
  const listeners = new Map<string, (event: unknown) => void>()
  vi.stubGlobal('fetch', fetch)
  vi.stubGlobal('self', {
    location: { origin },
    caches,
    clients: { claim },
    skipWaiting: vi.fn(),
    addEventListener: (type: string, listener: (event: unknown) => void) =>
      listeners.set(type, listener),
  })
  vi.resetModules()
  await import('./sw')

  function request(path: string) {
    const { promise, resolve } = Promise.withResolvers<Response>()
    listeners.get('fetch')!({
      request: { url: origin + path, method: 'GET', mode: path === '/' ? 'navigate' : 'cors' },
      respondWith: resolve,
    })
    return promise
  }
  function activate() {
    const { promise, resolve } = Promise.withResolvers<void>()
    listeners.get('activate')!({ waitUntil: resolve })
    return promise
  }
  return { cache, caches, fetch, request, activate, claim }
}

test('a failed navigation write cannot replace a fresh response with a stale page', async () => {
  const { cache, fetch, request } = await worker()
  cache.match.mockResolvedValue(new Response('old'))
  cache.put.mockRejectedValue(new Error('quota'))
  expect(await (await request('/')).text()).toBe('new')
  expect(fetch).toHaveBeenCalledTimes(1)
})

test('an uncached asset remains available when writing it fails', async () => {
  const { cache, request } = await worker()
  cache.put.mockRejectedValue(new Error('quota'))
  expect(await (await request('/assets/main.js')).text()).toBe('new')
})

test.each(['/', '/assets/main.js'])('serves %s online when cache open fails', async (path) => {
  const { caches, request } = await worker()
  caches.open.mockRejectedValue(new Error('storage unavailable'))
  expect(await (await request(path)).text()).toBe('new')
})

test('activation only deletes obsolete Ariadne precaches', async () => {
  const { caches, activate, claim } = await worker()
  caches.keys.mockResolvedValue([
    'ariadne-precache-v0',
    'ariadne-precache-v1',
    'ariadne-pages',
    'ariadne-assets',
    'other-app-v1',
    'ariadne-plugin-data',
  ])
  await activate()
  expect(caches.delete.mock.calls).toEqual([['ariadne-precache-v0']])
  expect(claim).toHaveBeenCalledOnce()
})

test('offline navigation still uses the cached home page', async () => {
  const { cache, fetch, request } = await worker()
  fetch.mockRejectedValue(new Error('offline'))
  cache.match.mockResolvedValueOnce(undefined).mockResolvedValueOnce(new Response('home'))
  expect(await (await request('/')).text()).toBe('home')
  expect(cache.match).toHaveBeenLastCalledWith('/')
})

test('cached assets still bypass the network', async () => {
  const { cache, fetch, request } = await worker()
  cache.match.mockResolvedValue(new Response('cached'))
  expect(await (await request('/assets/main.js')).text()).toBe('cached')
  expect(fetch).not.toHaveBeenCalled()
})

test('a cache lookup error does not block the asset request', async () => {
  const { cache, request } = await worker()
  cache.match.mockRejectedValue(new Error('storage unavailable'))
  expect(await (await request('/assets/main.js')).text()).toBe('new')
})

test('activation still claims clients if cache storage is unavailable', async () => {
  const { caches, activate, claim } = await worker()
  caches.keys.mockRejectedValue(new Error('storage unavailable'))
  await activate()
  expect(claim).toHaveBeenCalledOnce()
})
