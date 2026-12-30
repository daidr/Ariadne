import type { PluginDraft } from '@ariadne/proto'
import { toast } from 'dou-ui'
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api, ApiError, type StatusBarItemView } from '../api'
import { t, tm } from '../i18n'

export function usePluginDraft(initial: PluginDraft, published: () => void) {
  const draft = shallowRef(initial)
  const source = ref(initial.source)
  const dirty = computed(() => source.value !== draft.value.source)
  const changed = computed(() => source.value !== draft.value.active)
  const busy = ref(false)
  const saveFailed = ref(false)
  const conflict = shallowRef<PluginDraft>()
  const oldCode = ref<string>()
  const prompt = ref('')
  const sending = ref('')
  const diagnostic = ref('')
  const speed = ref(16.4)
  const view = ref<'active' | 'draft'>('draft')
  const name = ref(initial.name)
  const items = shallowRef<StatusBarItemView[]>([])
  const tested = ref('')
  const checking = ref(false)
  const ready = computed(
    () =>
      !dirty.value &&
      !!tested.value &&
      tested.value === draft.value.revision &&
      !conflict.value &&
      !diagnostic.value,
  )
  let saving: Promise<boolean> | undefined
  let abortChat: AbortController | undefined
  let disposed = false

  async function handleError(e: unknown) {
    if (disposed) return
    if (e instanceof ApiError && e.localized.key === 'plugins.conflict') {
      try {
        const latest = (await api.openPluginDraft(initial.id)).draft
        if (latest.source === source.value || !dirty.value) {
          draft.value = latest
          source.value = latest.source
          saveFailed.value = false
          oldCode.value = undefined
          view.value = 'draft'
          if (latest.failure) toast.danger(t('plugins.rolledBack', { reason: latest.failure }))
          else toast.warning(t('plugins.conflict'))
        } else conflict.value = latest
        return
      } catch (cause) {
        e = cause
      }
    }
    toast.danger(e instanceof ApiError ? tm(e.localized) : String(e))
  }
  async function persist() {
    while (dirty.value) {
      if (disposed || conflict.value) return false
      const { id, revision } = draft.value
      try {
        draft.value = await api.savePluginDraft(id, revision, source.value)
        saveFailed.value = false
      } catch (e) {
        saveFailed.value = true
        await handleError(e)
        return false
      }
    }
    return !conflict.value
  }
  // Serialize writes. If typing continues in flight, save only the latest buffer
  // against the revision just acknowledged. Never overwrite the local buffer.
  function flush() {
    return (saving ??= persist().finally(() => {
      saving = undefined
    }))
  }
  function resolve(mine: boolean) {
    const other = conflict.value
    if (!other) return
    conflict.value = undefined
    draft.value = other
    saveFailed.value = false
    oldCode.value = undefined
    if (mine) void flush()
    else source.value = other.source
  }
  function edit(s: string) {
    source.value = s
    oldCode.value = undefined
  }
  watch(source, (_, __, cleanup) => {
    tested.value = ''
    diagnostic.value = ''
    view.value = 'draft'
    if (!dirty.value) return
    const timer = setTimeout(() => void flush(), 360)
    cleanup(() => clearTimeout(timer))
  })
  const retry = ref(0)
  watch(
    [draft, speed, view, dirty, conflict, retry],
    ([current, sample, selection, unsaved, other], _, cleanup) => {
      if (unsaved || other) {
        items.value = []
        return
      }
      const controller = new AbortController()
      const active = selection === 'active' && !!current.active
      checking.value = true
      if (active || current.revision !== tested.value) items.value = []
      const timer = setTimeout(async () => {
        try {
          const r = await api.previewPluginDraft(
            current.id,
            current.revision,
            sample,
            active,
            controller.signal,
          )
          if (controller.signal.aborted) return
          items.value = r.items
          if (!active) {
            name.value = r.name || current.name
            diagnostic.value = r.diagnostic
            tested.value = r.diagnostic ? '' : current.revision
          } else if (r.diagnostic) toast.danger(r.diagnostic)
        } catch (e) {
          if (!controller.signal.aborted) {
            items.value = []
            tested.value = ''
            await handleError(e)
          }
        } finally {
          if (!controller.signal.aborted) checking.value = false
        }
      }, 100)
      cleanup(() => {
        clearTimeout(timer)
        controller.abort()
        checking.value = false
      })
    },
    { immediate: true },
  )
  async function publish(action: 'apply' | 'restore') {
    if (busy.value || conflict.value || (action === 'apply' && !ready.value)) return
    busy.value = true
    try {
      if (!(await flush())) return
      const r = await api.publishPluginDraft(initial.id, draft.value.revision, action)
      if (r.diagnostic) {
        diagnostic.value = r.diagnostic
        return
      }
      draft.value = r.draft
      view.value = 'draft'
      published()
      toast.success(
        action === 'restore'
          ? t('plugins.restored')
          : r.draft.visible
            ? t('plugins.applied')
            : t('plugins.hidden'),
      )
    } catch (e) {
      await handleError(e)
    } finally {
      busy.value = false
    }
  }
  async function send(text: string, model: string) {
    text = text.trim()
    if (!text || !model || busy.value || conflict.value) return
    busy.value = true
    const controller = new AbortController()
    abortChat = controller
    try {
      if (!(await flush()) || controller.signal.aborted) return
      sending.value = text
      const current = draft.value
      const result = await api.chatPluginDraft(
        initial.id,
        current.revision,
        text,
        model,
        controller.signal,
      )
      if (disposed) return
      if (result.source !== source.value) oldCode.value = source.value
      draft.value = result
      source.value = result.source
      view.value = 'draft'
      if (prompt.value.trim() === text) prompt.value = ''
    } catch (e) {
      if (!prompt.value) prompt.value = text
      if (!controller.signal.aborted) await handleError(e)
    } finally {
      busy.value = false
      sending.value = ''
      abortChat = undefined
    }
  }
  function stop() {
    abortChat?.abort()
  }
  onBeforeUnmount(() => {
    disposed = true
    stop()
  })
  return {
    draft,
    source,
    dirty,
    changed,
    busy,
    saveFailed,
    conflict,
    oldCode,
    prompt,
    sending,
    diagnostic,
    speed,
    view,
    name,
    items,
    ready,
    checking,
    retry,
    flush,
    resolve,
    edit,
    publish,
    send,
    stop,
  }
}
