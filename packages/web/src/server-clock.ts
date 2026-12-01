import {
  computed,
  onScopeDispose,
  shallowRef,
  toValue,
  watch,
  type ComputedRef,
  type MaybeRefOrGetter,
} from 'vue'

const origin = shallowRef<number | null>(null)
const tick = shallowRef(0)
const secondTick = shallowRef(0)

const now = computed(() => {
  void tick.value
  return currentServerNow()
})

const secondNow = computed(() => {
  void secondTick.value
  return currentServerNow()
})

let clock: ReturnType<typeof setInterval> | undefined
let secondClock: ReturnType<typeof setInterval> | undefined
let readers = 0
let secondReaders = 0
let listeningVisibility = false

function isPageHidden(): boolean {
  return typeof document !== 'undefined' && document.hidden
}

function startSlowClock() {
  if (clock !== undefined || readers <= 0 || isPageHidden()) return
  clock = setInterval(() => tick.value++, 10_000)
}

function stopSlowClock() {
  if (clock === undefined) return
  clearInterval(clock)
  clock = undefined
}

function startSecondClock() {
  if (secondClock !== undefined || secondReaders <= 0 || isPageHidden()) return
  secondClock = setInterval(() => secondTick.value++, 1_000)
}

function stopSecondClock() {
  if (secondClock === undefined) return
  clearInterval(secondClock)
  secondClock = undefined
}

function onVisibilityChange() {
  if (isPageHidden()) {
    stopSlowClock()
    stopSecondClock()
    return
  }
  if (readers > 0) {
    tick.value++
    startSlowClock()
  }
  if (secondReaders > 0) {
    secondTick.value++
    startSecondClock()
  }
}

function syncVisibilityListener() {
  if (typeof document === 'undefined') return
  const needed = readers + secondReaders > 0
  if (needed && !listeningVisibility) {
    document.addEventListener('visibilitychange', onVisibilityChange)
    listeningVisibility = true
  } else if (!needed && listeningVisibility) {
    document.removeEventListener('visibilitychange', onVisibilityChange)
    listeningVisibility = false
  }
}

export function synchronizeServerClock(value: string | null) {
  const time = Number(value)
  if (!Number.isFinite(time) || time <= 0) return
  const sample = time - performance.now()
  // Short requests can arrive a few milliseconds apart. Keep the shared ticker stable.
  if (origin.value === null || Math.abs(sample - origin.value) >= 1_000) {
    origin.value = sample
  }
}

export function currentServerNow(): number {
  const base = origin.value
  return base === null ? Date.now() : Math.floor(base + performance.now())
}

export function useServerNow(): ComputedRef<number> {
  if (++readers === 1) {
    tick.value++
    startSlowClock()
    syncVisibilityListener()
  }
  onScopeDispose(() => {
    if (--readers === 0) {
      stopSlowClock()
      syncVisibilityListener()
    }
  })
  return now
}

/**
 * Shared 1-second server clock that runs a single interval only while at least one caller is
 * active and the page is visible. Idle callers keep zero timers running.
 */
export function useServerSecond(active: MaybeRefOrGetter<boolean> = true): ComputedRef<number> {
  let subscribed = false

  const subscribe = () => {
    if (subscribed) return
    subscribed = true
    secondReaders++
    secondTick.value++
    if (secondReaders === 1) {
      startSecondClock()
      syncVisibilityListener()
    }
  }

  const unsubscribe = () => {
    if (!subscribed) return
    subscribed = false
    if (--secondReaders === 0) {
      stopSecondClock()
      syncVisibilityListener()
    }
  }

  watch(
    () => Boolean(toValue(active)),
    (enabled) => {
      if (enabled) subscribe()
      else unsubscribe()
    },
    { immediate: true, flush: 'sync' },
  )

  onScopeDispose(unsubscribe)
  return secondNow
}
