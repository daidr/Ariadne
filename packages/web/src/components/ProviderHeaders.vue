<script setup lang="ts">
import { CloseIcon, LockIcon, PlusIcon, UnlockIcon } from '@dou-ui/icons'
import { DouButton, DouInput } from 'dou-ui'
import { nextTick, toRaw } from 'vue'
import type { ProviderHeaderInput, ProviderHeaderView } from '../api'
import { t } from '../i18n'

/** A request header row whose value can be stored either as plain text or as a secret. */
export interface DraftHeader {
  name: string
  /** Empty keeps the stored secret value when `storedSecret && secret`. */
  value: string
  stored: boolean
  /** Loaded from the server as a stored secret (value withheld). */
  storedSecret: boolean
  /** Original header name loaded from the server when `storedSecret` is true. */
  storedName?: string
  /** Whether the value is treated as a secret (masked input, withheld on reload). */
  secret: boolean
}

const pairs = defineModel<DraftHeader[]>({ required: true })

type HeaderFocusTarget =
  | { pair: DraftHeader; field: 'name' }
  | { pair: DraftHeader; field: 'value'; start: number; end: number }

let lastTarget: HeaderFocusTarget | null = null
const manualSecrets = new WeakSet<DraftHeader>()
const valueRefs = new Map<number, InstanceType<typeof DouInput>>()

function setValueRef(index: number, el: unknown) {
  if (el && typeof el === 'object' && 'input' in el) {
    valueRefs.set(index, el as InstanceType<typeof DouInput>)
  } else {
    valueRefs.delete(index)
  }
}

function onNameChange(pair: DraftHeader, name: string) {
  if (pair.storedSecret && name.trim() !== pair.storedName) {
    pair.storedSecret = false
    pair.stored = false
    delete pair.storedName
  }
  if (!pair.stored && !manualSecrets.has(toRaw(pair))) {
    pair.secret = isSensitiveHeaderName(name)
  }
}

function toggleSecret(pair: DraftHeader) {
  manualSecrets.add(toRaw(pair))
  pair.secret = !pair.secret
}

function rememberNameFocus(pair: DraftHeader) {
  lastTarget = { pair, field: 'name' }
}

function rememberValueFocus(pair: DraftHeader, event: Event) {
  const target = event.target
  if (!(target instanceof HTMLInputElement)) return
  const start = target.selectionStart ?? pair.value.length
  const end = target.selectionEnd ?? start
  lastTarget = { pair, field: 'value', start, end }
}

function removeRow(index: number) {
  const [removed] = pairs.value.splice(index, 1)
  if (removed && lastTarget && toRaw(lastTarget.pair) === toRaw(removed)) {
    lastTarget = null
  }
}

function addRow() {
  pairs.value.push({
    name: '',
    value: '',
    stored: false,
    storedSecret: false,
    secret: false,
  })
}

async function insertVariable(token: string): Promise<boolean> {
  if (!lastTarget) return false
  const index = pairs.value.findIndex((item) => toRaw(item) === toRaw(lastTarget!.pair))
  if (index < 0) {
    lastTarget = null
    return false
  }
  const pair = pairs.value[index]!
  const input = valueRefs.get(index)?.input ?? null
  let start: number
  let end: number
  if (lastTarget.field === 'value') {
    if (input && document.activeElement === input) {
      start = input.selectionStart ?? pair.value.length
      end = input.selectionEnd ?? start
    } else {
      start = lastTarget.start
      end = lastTarget.end
    }
    start = Math.max(0, Math.min(start, pair.value.length))
    end = Math.max(start, Math.min(end, pair.value.length))
  } else {
    start = pair.value.length
    end = pair.value.length
  }
  pair.value = pair.value.slice(0, start) + token + pair.value.slice(end)
  const nextPos = start + token.length
  lastTarget = { pair, field: 'value', start: nextPos, end: nextPos }
  await nextTick()
  const el = valueRefs.get(index)?.input
  if (el) {
    el.focus()
    try {
      el.setSelectionRange(nextPos, nextPos)
    } catch {
      // ignore on inputs that do not allow setting selection
    }
  }
  return true
}

defineExpose({ insertVariable })
</script>

<script lang="ts">
const SENSITIVE_HEADER_RE =
  /^(?:(?:proxy-)?authorization|(?:set-)?cookie)$|(?:^|[-_])(?:key|token|secret|auth|password|passwd|credential|signature)(?:$|[-_])|(?:api[-_]?key|auth[-_]?token|access[-_]?token|secret[-_]?key)/i

export const isSensitiveHeaderName = (name: string): boolean =>
  SENSITIVE_HEADER_RE.test(name.trim())

export const storedHeaders = (
  items: ProviderHeaderView[] | undefined,
  legacyNames: string[] = [],
): DraftHeader[] => {
  if (items && items.length > 0) {
    return items.map((item) => ({
      name: item.name,
      value: item.secret ? '' : item.value,
      stored: true,
      storedSecret: item.secret,
      ...(item.secret ? { storedName: item.name } : {}),
      secret: item.secret,
    }))
  }
  return legacyNames.map((name) => ({
    name,
    value: '',
    stored: true,
    storedSecret: true,
    storedName: name,
    secret: true,
  }))
}

export const headersInput = (list: DraftHeader[]): ProviderHeaderInput[] =>
  list
    .filter((pair) => pair.name.trim())
    .map((pair) => ({
      name: pair.name.trim(),
      value: pair.value,
      secret: pair.secret,
    }))
</script>

<template>
  <div class="pairs">
    <div v-for="(pair, at) in pairs" :key="at" class="pairs-row">
      <DouInput
        v-model="pair.name"
        class="pairs-name"
        :readonly="pair.storedSecret && pair.secret"
        :aria-label="t('mcp.pairName')"
        :placeholder="t('mcp.pairName')"
        @update:model-value="onNameChange(pair, $event)"
        @focus="rememberNameFocus(pair)"
      />
      <DouInput
        :ref="(el) => setValueRef(at, el)"
        v-model="pair.value"
        :type="pair.secret ? 'password' : 'text'"
        :show-password="pair.secret"
        class="pairs-value"
        :aria-label="t('mcp.pairValue')"
        :placeholder="
          pair.storedSecret && pair.secret ? t('settings.secretSet') : t('mcp.pairValue')
        "
        @focus="rememberValueFocus(pair, $event)"
        @blur="rememberValueFocus(pair, $event)"
        @click="rememberValueFocus(pair, $event)"
        @keyup="rememberValueFocus(pair, $event)"
        @select="rememberValueFocus(pair, $event)"
        @input="rememberValueFocus(pair, $event)"
      />
      <DouButton
        size="sm"
        variant="ghost"
        :class="['pairs-secret', { 'is-secret': pair.secret }]"
        :aria-label="pair.secret ? t('settings.headerReveal') : t('settings.headerMask')"
        :title="pair.secret ? t('settings.headerReveal') : t('settings.headerMask')"
        :aria-pressed="pair.secret"
        @click="toggleSecret(pair)"
      >
        <LockIcon v-if="pair.secret" />
        <UnlockIcon v-else />
      </DouButton>
      <DouButton
        size="sm"
        variant="ghost"
        :aria-label="t('settings.remove')"
        :title="t('settings.remove')"
        @click="removeRow(at)"
      >
        <CloseIcon />
      </DouButton>
    </div>
    <DouButton size="sm" variant="ghost" class="pairs-add" @click="addRow">
      <template #leading><PlusIcon /></template>
      {{ t('settings.addPair') }}
    </DouButton>
  </div>
</template>

<style scoped>
.pairs {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
}

.pairs-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.pairs-name {
  flex: none;
  width: 180px;
}

.pairs-value {
  flex: 1;
  min-width: 0;
}

.pairs-secret {
  color: var(--dou-color-text-tertiary);
}

.pairs-secret.is-secret {
  color: var(--dou-color-text);
}

.pairs-add {
  align-self: flex-start;
}
</style>
