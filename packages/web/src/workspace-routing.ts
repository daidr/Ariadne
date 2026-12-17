import { onMounted, onScopeDispose, watch } from 'vue'
import { useRouter, type RouteLocationNormalized, type Router } from 'vue-router'
import { captureWorkspace, report, restoreWorkspace, start } from './store'
import { workspaceAddress, workspaceLocation, type WorkspaceSnapshot } from './workspace-route'

const HISTORY_KEY = 'ariadneWorkspace'
const snapshotWithoutSplitWidths = (snapshot: WorkspaceSnapshot) =>
  JSON.stringify(snapshot, function (key, value) {
    return key === 'size' && this.type === 'split' ? undefined : value
  })

export function connectWorkspaceRouter(router: Router) {
  const history = router.options.history
  let ready = false
  let stopped = false
  let restoring: symbol | undefined
  let writing: string | undefined
  let pendingResize: { path: string; entry: string } | undefined
  let resizeTimer: ReturnType<typeof setTimeout> | undefined

  function clearResize() {
    clearTimeout(resizeTimer)
    resizeTimer = undefined
    pendingResize = undefined
  }

  function saveResize() {
    const next = pendingResize
    clearResize()
    if (next?.path === history.location) history.replace(next.path, { [HISTORY_KEY]: next.entry })
  }

  function write(replace = false) {
    if (stopped || !ready || restoring || writing) return
    const { location, snapshot, automaticTab } = captureWorkspace()
    const address = workspaceAddress(location)
    const path = router.resolve(address).fullPath
    const entry = JSON.stringify({ path, snapshot })
    const from = router.currentRoute.value
    const withinUsage = from.name === 'usage' && address.name === 'usage'
    // Re-entering from project settings creates a new visit even when its
    // URL matches the previous analysis. Filter changes stay on one entry.
    const saved = savedFor(from.fullPath)
    const visitDelta = withinUsage && saved ? snapshot.mainTrail.length - saved.mainTrail.length : 0
    if (path === from.fullPath && !visitDelta) {
      if (history.state[HISTORY_KEY] === entry) {
        clearResize()
        return
      }
      // Splitters can emit on every pointermove. Tabs and other state still save immediately.
      if (saved && snapshotWithoutSplitWidths(saved) === snapshotWithoutSplitWidths(snapshot)) {
        pendingResize = { path, entry }
        resizeTimer ??= setTimeout(saveResize, 400)
        return
      }
      clearResize()
      history.replace(path, { [HISTORY_KEY]: entry })
      return
    }
    saveResize()
    // A direct link need not have its parent in history. Close it in place
    // in that case, so pressing Back won't reopen the dismissed drawer.
    const sameVisit = withinUsage && visitDelta === 0
    const closingLayer =
      visitDelta < 0 ||
      (sameVisit && !!from.query.trace && !address.query?.trace) ||
      (sameVisit && !!from.query.conversation && !address.query?.conversation)
    if (
      !replace &&
      from.name === 'usage' &&
      (!withinUsage || closingLayer) &&
      history.state.back === path
    ) {
      router.back()
      return
    }
    writing = path
    const sameLayer =
      sameVisit &&
      from.query.conversation === address.query?.conversation &&
      from.query.trace === address.query?.trace
    // The default tab can change from plan to threads after a project's
    // first fetch. Only a user-selected tab should add a history entry.
    const settlingTab =
      automaticTab &&
      from.name === 'workspace' &&
      address.name === 'workspace' &&
      from.query.tab !== address.query?.tab &&
      router.resolve({ ...address, query: { ...address.query, tab: from.query.tab } }).fullPath ===
        from.fullPath
    const route = {
      ...address,
      replace: replace || sameLayer || closingLayer || settlingTab,
      force: visitDelta > 0,
      state: { [HISTORY_KEY]: entry },
    }
    void router.push(route).then(
      (failure) => {
        writing = undefined
        if (!failure) write()
      },
      (error) => {
        writing = undefined
        report(error)
      },
    )
  }

  function savedFor(path: string): WorkspaceSnapshot | undefined {
    const entry = history.state[HISTORY_KEY]
    if (typeof entry !== 'string') return
    try {
      const saved = JSON.parse(entry) as { path?: string; snapshot?: WorkspaceSnapshot }
      if (saved?.path === path) return saved.snapshot
    } catch {
      // The URL still opens when the browser no longer has the saved layout.
    }
  }

  async function restore(route = router.currentRoute.value as RouteLocationNormalized) {
    if (stopped) return
    ready = true
    const current = (restoring = Symbol())
    try {
      await restoreWorkspace(workspaceLocation(route), savedFor(route.fullPath))
    } finally {
      if (current === restoring) {
        restoring = undefined
        write(true)
      }
    }
  }

  const stopWatching = watch(
    () => JSON.stringify(captureWorkspace()),
    () => write(),
    { flush: 'post' },
  )
  const stopRouting = router.afterEach((to, _from, failure) => {
    if (ready && !failure && to.fullPath !== writing) void restore(to).catch(report)
  })
  if (typeof window !== 'undefined') window.addEventListener('pagehide', saveResize)
  return {
    restore,
    stop() {
      stopped = true
      saveResize()
      if (typeof window !== 'undefined') window.removeEventListener('pagehide', saveResize)
      stopWatching()
      stopRouting()
    },
  }
}

export function useWorkspaceRouting() {
  const router = useRouter()
  const binding = connectWorkspaceRouter(router)
  onMounted(() => void start(binding.restore))
  onScopeDispose(binding.stop)
}
