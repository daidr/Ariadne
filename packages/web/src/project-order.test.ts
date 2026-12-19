// @vitest-environment happy-dom
import type { ProjectView } from '@ariadne/core'
import { afterEach, expect, test, vi } from 'vitest'
import { createProjectOrder } from './project-order'
import type { ProjectOrder } from './rpc-domain2'

const projects = ['a', 'b', 'c'].map((id, createdAt) => ({ id, createdAt }) as ProjectView)
const key = 'ariadne.projectOrder'
const empty = { ids: [], revision: 0 }

afterEach(() => localStorage.removeItem(key))

test('imports existing browser rows once, skipping deleted and duplicate IDs', async () => {
  localStorage.setItem(key, JSON.stringify(['b', 'gone', 'b', 'a']))
  const save = vi.fn(async (ids: string[]) => ({ ids, revision: 1 }))
  const order = createProjectOrder(save, vi.fn(), vi.fn())
  order.load(empty, projects)
  expect(save).toHaveBeenCalledWith(['b', 'a'], true)
  expect(order.applyTo(projects).map((row) => row.id)).toEqual(['b', 'a', 'c'])
  await Promise.resolve()
  expect(localStorage.getItem(key)).toBeNull()
  order.load(empty, projects)
  expect(save).toHaveBeenCalledTimes(1)
})

test('a saved order wins over stale browser storage, partial lists and late snapshots', () => {
  localStorage.setItem(key, JSON.stringify(['a', 'b']))
  const save = vi.fn()
  const order = createProjectOrder(save, vi.fn(), vi.fn())
  order.load({ ids: ['b', 'c', 'a'], revision: 2 }, projects)
  expect(save).not.toHaveBeenCalled()
  expect(localStorage.getItem(key)).toBeNull()
  expect(order.applyTo(projects.slice(0, 2)).map((row) => row.id)).toEqual(['b', 'a'])
  order.receive({ ids: ['c', 'b', 'a'], revision: 4 })
  order.load({ ids: ['a', 'b'], revision: 3 }, projects)
  expect(order.applyTo(projects).map((row) => row.id)).toEqual(['c', 'b', 'a'])
})

test('serializes rapid drags, showing the last one through older acknowledgements', async () => {
  const first = Promise.withResolvers<ProjectOrder>()
  const save = vi
    .fn(async (ids: string[]) => ({ ids, revision: 3 }))
    .mockReturnValueOnce(first.promise)
  const order = createProjectOrder(save, vi.fn(), vi.fn())
  const done = order.reorder(['b', 'a', 'c'])
  void order.reorder(['b', 'c', 'a'])
  void order.reorder(['c', 'b', 'a'])
  expect(save).toHaveBeenCalledTimes(1)
  order.receive({ ids: ['b', 'a', 'c'], revision: 2 })
  expect(order.applyTo(projects).map((row) => row.id)).toEqual(['c', 'b', 'a'])
  first.resolve({ ids: ['b', 'a', 'c'], revision: 2 })
  await done
  expect(save).toHaveBeenCalledTimes(2)
  expect(save).toHaveBeenLastCalledWith(['c', 'b', 'a'], false)
  expect(order.applyTo(projects).map((row) => row.id)).toEqual(['c', 'b', 'a'])
})

test('a failed write restores the latest remote order and reports the error', async () => {
  const error = new Error('offline')
  const report = vi.fn()
  const order = createProjectOrder(vi.fn().mockRejectedValue(error), vi.fn(), report)
  const done = order.reorder(['b', 'a', 'c'])
  order.receive({ ids: ['c', 'a', 'b'], revision: 2 })
  await done
  expect(report).toHaveBeenCalledWith(error)
  expect(order.applyTo(projects).map((row) => row.id)).toEqual(['c', 'a', 'b'])
})
