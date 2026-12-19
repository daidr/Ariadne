import type { ProjectView } from '@ariadne/core'
import type { ProjectOrder } from './rpc-domain2'

const LEGACY_KEY = 'ariadne.projectOrder'
type Reorder = { ids: string[]; onlyIfUnset: boolean }

function legacyOrder(projects: readonly ProjectView[]): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(LEGACY_KEY) ?? 'null')
    if (!Array.isArray(saved)) return []
    const available = new Set(projects.map((project) => project.id))
    return saved.filter((id) => typeof id === 'string' && available.delete(id))
  } catch {
    return []
  }
}

export function createProjectOrder(
  save: (ids: string[], onlyIfUnset: boolean) => Promise<ProjectOrder>,
  changed: () => void,
  report: (error: unknown) => void,
) {
  let confirmed: ProjectOrder = { ids: [], revision: 0 }
  let pending: Reorder | undefined

  function receive(order: ProjectOrder) {
    if (order.revision <= confirmed.revision) return
    if (!confirmed.revision) {
      try {
        localStorage.removeItem(LEGACY_KEY)
      } catch {
        // Server preferences also work when browser storage is disabled.
      }
    }
    confirmed = order
    if (!pending) changed()
  }

  // Keep the latest drag visible while one write is in flight. If a save fails,
  // fall back to the newest confirmed snapshot, including other clients' edits.
  async function reorder(ids: string[], onlyIfUnset = false) {
    const saving = !!pending
    pending = { ids, onlyIfUnset }
    changed()
    if (saving) return
    while (pending) {
      const request: Reorder = pending
      try {
        receive(await save(request.ids, request.onlyIfUnset))
      } catch (error) {
        report(error)
      }
      if (pending === request) pending = undefined
    }
    changed()
  }

  function load(order: ProjectOrder, projects: readonly ProjectView[]) {
    receive(order)
    if (confirmed.revision || pending) return
    const ids = legacyOrder(projects)
    if (ids.length > 1) void reorder(ids, true)
  }

  function applyTo(projects: readonly ProjectView[]): ProjectView[] {
    const remaining = new Map(projects.map((project) => [project.id, project]))
    const ordered: ProjectView[] = []
    for (const id of (pending ?? confirmed).ids) {
      const project = remaining.get(id)
      if (!project) continue
      ordered.push(project)
      remaining.delete(id)
    }
    const added = [...remaining.values()].toSorted(
      (a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id),
    )
    return [...ordered, ...added]
  }

  return { load, receive, reorder, applyTo }
}
