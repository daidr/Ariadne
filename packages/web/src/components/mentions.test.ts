// @vitest-environment happy-dom
import { effectScope, ref } from 'vue'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { api, type SkillView } from '../api'
import { useSkills } from '../review/skills'
import { useMentions } from './mentions'

let finish: () => void
vi.mock('../store', () => ({
  state: {
    detail: { project: { id: 'p' }, threads: [{ id: 't', title: 'app.ts' }] },
    artifacts: [],
  },
  onLiveEvent(listener: (event: unknown) => void) {
    finish = () => listener({ type: 'turn.finished', data: { conversationId: 'c' } })
    return () => {}
  },
}))

let scope: ReturnType<typeof effectScope>
beforeEach(() => {
  scope = effectScope()
  vi.useFakeTimers()
})
afterEach(() => {
  scope.stop()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

function input() {
  const draft = ref('')
  const mentions = scope.run(() =>
    useMentions(
      draft,
      () => draft.value.length,
      () => 'c',
    ),
  )!
  async function type(text: string) {
    draft.value = text
    await vi.advanceTimersByTimeAsync(160)
  }
  return { mentions, type }
}

test('a file and a thread with the same name can both be selected', async () => {
  vi.spyOn(api, 'mentionFiles').mockResolvedValue({ files: ['app.ts'] })
  const { mentions, type } = input()
  await type('@app')
  const [thread, file] = mentions.options.value
  mentions.pick(file!)
  mentions.pick(thread!)
  expect(mentions.inText(`@${file!.value} @${thread!.value}`)).toEqual([
    { kind: 'file', path: 'app.ts' },
    { kind: 'thread', id: 't' },
  ])
})

test('a late search failure leaves newer files available', async () => {
  const first = Promise.withResolvers<{ files: string[] }>()
  vi.spyOn(api, 'mentionFiles')
    .mockReturnValueOnce(first.promise)
    .mockResolvedValue({ files: ['b.ts'] })
  const { mentions, type } = input()
  await type('@a')
  await type('@b')
  first.reject(new Error('late'))
  await vi.advanceTimersByTimeAsync(0)
  expect(mentions.options.value.map((o) => o.value)).toContain('b.ts')
})

test('a late initial skill list cannot replace the list refreshed after a turn', async () => {
  const first = Promise.withResolvers<{ skills: SkillView[] }>()
  vi.spyOn(api, 'getSkills')
    .mockReturnValueOnce(first.promise)
    .mockResolvedValue({ skills: [{ name: 'fresh', source: 'repo', when: '' }] })
  const skills = scope.run(() => useSkills(() => 'c'))!
  finish()
  await vi.advanceTimersByTimeAsync(0)
  first.resolve({ skills: [] })
  await vi.advanceTimersByTimeAsync(0)
  expect(skills.options.value.map((o) => o.label)).toEqual(['fresh'])
})
