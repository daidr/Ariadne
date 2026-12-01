import { afterEach, expect, it, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { synchronizeServerClock, useServerNow, useServerSecond } from './server-clock'

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

it('uses the server time and advances even when the browser wall clock is wrong', () => {
  vi.useFakeTimers({ toFake: ['Date', 'performance', 'setInterval', 'clearInterval'] })
  const local = 1_800_000_000_000
  vi.setSystemTime(local)
  const server = local + 3 * 60_000
  synchronizeServerClock(String(server))
  const list = effectScope()
  try {
    const now = list.run(useServerNow)!
    expect(now.value).toBe(server)

    vi.setSystemTime(local - 60_000)
    vi.advanceTimersByTime(10_000)
    expect(now.value).toBe(server + 10_000)
  } finally {
    list.stop()
  }
  expect(vi.getTimerCount()).toBe(0)
})

it('runs a single shared 1-second timer only while active callers exist', () => {
  vi.useFakeTimers({ toFake: ['Date', 'performance', 'setInterval', 'clearInterval'] })
  const local = 1_800_000_000_000
  vi.setSystemTime(local)
  const server = local + 5_000
  synchronizeServerClock(String(server))

  const activeA = ref(false)
  const activeB = ref(false)
  const scopeA = effectScope()
  const scopeB = effectScope()
  try {
    const nowA = scopeA.run(() => useServerSecond(activeA))!
    const nowB = scopeB.run(() => useServerSecond(activeB))!
    expect(vi.getTimerCount()).toBe(0)

    activeA.value = true
    expect(vi.getTimerCount()).toBe(1)
    expect(nowA.value).toBe(server)

    activeB.value = true
    // Two active callers still share a single 1-second timer.
    expect(vi.getTimerCount()).toBe(1)

    vi.advanceTimersByTime(3_000)
    expect(nowA.value).toBe(server + 3_000)
    expect(nowB.value).toBe(server + 3_000)

    activeA.value = false
    expect(vi.getTimerCount()).toBe(1)

    activeB.value = false
    expect(vi.getTimerCount()).toBe(0)
  } finally {
    scopeA.stop()
    scopeB.stop()
  }
  expect(vi.getTimerCount()).toBe(0)
})

it('pauses shared timers while the document is hidden and resumes on visibilitychange', () => {
  vi.useFakeTimers({ toFake: ['Date', 'performance', 'setInterval', 'clearInterval'] })
  const local = 1_800_000_000_000
  vi.setSystemTime(local)
  const server = local + 12_000
  synchronizeServerClock(String(server))

  let hidden = false
  const listeners = new Set<() => void>()
  vi.stubGlobal('document', {
    get hidden() {
      return hidden
    },
    addEventListener(event: string, listener: () => void) {
      if (event === 'visibilitychange') listeners.add(listener)
    },
    removeEventListener(event: string, listener: () => void) {
      if (event === 'visibilitychange') listeners.delete(listener)
    },
  })

  const scope = effectScope()
  try {
    const slow = scope.run(useServerNow)!
    const fast = scope.run(() => useServerSecond(true))!
    expect(vi.getTimerCount()).toBe(2)
    expect(slow.value).toBe(server)
    expect(fast.value).toBe(server)

    hidden = true
    for (const listener of listeners) listener()
    expect(vi.getTimerCount()).toBe(0)

    vi.advanceTimersByTime(30_000)
    // No ticks ran while hidden.
    expect(slow.value).toBe(server)
    expect(fast.value).toBe(server)

    hidden = false
    for (const listener of listeners) listener()
    expect(vi.getTimerCount()).toBe(2)
    expect(slow.value).toBe(server + 30_000)
    expect(fast.value).toBe(server + 30_000)
  } finally {
    scope.stop()
    vi.unstubAllGlobals()
  }
  expect(listeners.size).toBe(0)
  expect(vi.getTimerCount()).toBe(0)
})
