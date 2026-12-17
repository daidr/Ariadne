<script setup lang="ts">
import { useFlowEditor, type NodeViewProps } from '@dou-ui/flow'
import {
  CheckCircleIcon,
  CloseIcon,
  MaximizeIcon,
  MousePointerClickIcon,
  SlidersIcon,
} from '@dou-ui/icons'
import { DouButton, DouPopover, DouTag, DouText } from 'dou-ui'
import { computed } from 'vue'
import { t } from '../i18n'
import {
  optionGroupId,
  optionPickMode,
  resolveOptionEmbeddedHeaderLayout,
  resolveOptionInlineText,
  resolveOptionNoteLayout,
  type DecisionGroupData,
} from './decision-groups'
import type { OptionNodeData } from './option-node'
import { embeddedPrototypeForOption, getEmbeddedPrototypeController } from './prototype-bridge'
import {
  PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
  PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
  type PrototypeNodeData,
} from './prototype-tweaks'
import PrototypeTweaksPanel from './PrototypeTweaksPanel.vue'

/**
 * An option card: title, optional recommendation badge, wrapped note, optional fused embedded
 * prototype controls, optional inline pure-text body, and pick action.
 */
const props = defineProps<NodeViewProps<OptionNodeData>>()
const { doc, transact } = useFlowEditor()

const byId = computed(() => new Map(doc.value.nodes.map((node) => [node.id, node])))
const groupId = computed(() => optionGroupId(props.node, byId.value))
const groupConfirmed = computed(() => {
  if (!groupId.value) return false
  const data = byId.value.get(groupId.value)?.data as DecisionGroupData | undefined
  return data?.confirmed === true
})

const minChildOffset = computed<number | null>(() => {
  let minOffset = Number.POSITIVE_INFINITY
  for (const node of doc.value.nodes) {
    if (node.parent !== props.node.id) continue
    const offset = node.y - props.node.y
    if (offset < minOffset) minOffset = offset
  }
  return Number.isFinite(minOffset) ? minOffset : null
})

const inlineText = computed(() => resolveOptionInlineText(props.node, doc.value))
const hasInlineBody = computed(() => inlineText.value.length > 0)
const inlineBodyStyle = computed(() =>
  hasInlineBody.value && typeof props.node.height === 'number' && props.node.height > 0
    ? { minHeight: `${Math.max(0, props.node.height - 2)}px` }
    : undefined,
)

const noteLayout = computed(() =>
  resolveOptionNoteLayout(props.data.note, props.node.height ?? 280, minChildOffset.value),
)

const embeddedProto = computed(() => embeddedPrototypeForOption(doc.value, props.node.id))
const protoCtrl = computed(() => getEmbeddedPrototypeController(doc, embeddedProto.value?.id))

const embeddedControls = computed(() => {
  const ctrl = protoCtrl.value
  if (!ctrl) return null
  return {
    nodeId: ctrl.nodeId,
    sizeLabel: ctrl.sizeLabel.value,
    tweakSpecs: ctrl.tweakSpecs.value,
    liveValues: ctrl.liveValues.value,
    modifiedCount: ctrl.modifiedCount.value,
    interacting: ctrl.interacting.value,
    fullscreen: ctrl.fullscreen.value,
    tweaksOpen: ctrl.tweaksOpen.value,
    showSend: ctrl.showSend.value,
    canSend: ctrl.canSend.value,
    sending: ctrl.sending.value,
    sent: ctrl.sent.value,
    setTweaksOpen: (next: boolean) => {
      ctrl.tweaksOpen.value = next
    },
    enterInteract: ctrl.enterInteract,
    exitInteract: ctrl.exitInteract,
    enterFullscreen: ctrl.enterFullscreen,
    exitFullscreen: ctrl.exitFullscreen,
    onTweakChange: ctrl.onTweakChange,
    onTweakReset: ctrl.onTweakReset,
    onTweakSend: ctrl.onTweakSend,
  }
})

const protoSizeLabel = computed(() => {
  if (embeddedControls.value) return embeddedControls.value.sizeLabel
  const proto = embeddedProto.value
  if (!proto) return ''
  const data = proto.data as PrototypeNodeData | undefined
  const vw =
    typeof data?.viewportWidth === 'number' && data.viewportWidth > 0
      ? data.viewportWidth
      : PROTOTYPE_DEFAULT_VIEWPORT_WIDTH
  const vh =
    typeof data?.viewportHeight === 'number' && data.viewportHeight > 0
      ? data.viewportHeight
      : PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT
  return `${vw}×${vh}`
})

const titleTooltip = computed(() =>
  protoSizeLabel.value ? `${props.data.title} (${protoSizeLabel.value})` : props.data.title,
)

const cardWidth = computed(() =>
  typeof props.node.width === 'number' && props.node.width > 0 ? props.node.width : 512,
)

const embeddedHeaderLayout = computed(() =>
  resolveOptionEmbeddedHeaderLayout(cardWidth.value, {
    hasTweaks: (embeddedControls.value?.tweakSpecs.length ?? 0) > 0,
    interacting: embeddedControls.value?.interacting ?? false,
    hasRecommended: Boolean(props.data.recommended),
  }),
)

const isChosen = computed(() => props.data.chosen === true)

function pick() {
  const chosen = !isChosen.value
  const nodesById = byId.value
  const myGroup = optionGroupId(props.node, nodesById)
  const pickMode = optionPickMode(props.node, nodesById)
  transact((tr) => {
    // Use a boolean: an undefined property can round-trip through shared JSON as {}.
    tr.updateData(props.node.id, { chosen })
    // Single-select options mutually exclude only within the same decision group (or
    // among ungrouped options when no group is assigned).
    if (!chosen || pickMode === 'many') return
    for (const other of doc.value.nodes) {
      if (other.id === props.node.id || other.type !== 'option' || other.data?.chosen !== true)
        continue
      if (optionGroupId(other, nodesById) !== myGroup) continue
      tr.updateData(other.id, { chosen: false })
    }
  })
}
</script>

<template>
  <div
    class="option"
    :class="{
      'is-chosen': isChosen,
      'is-recommended': data.recommended && !isChosen,
      'is-confirmed-dim': groupConfirmed && !isChosen,
      'has-inline-body': hasInlineBody,
      'has-embedded-proto': Boolean(embeddedProto),
    }"
    :style="inlineBodyStyle"
  >
    <div
      class="option-head"
      :class="{
        'has-block-note': noteLayout.mode === 'block',
        'is-compact-note': noteLayout.mode === 'compact',
      }"
    >
      <div v-if="noteLayout.mode === 'compact'" class="option-head-main">
        <div class="option-title">
          <DouText
            weight="medium"
            size="sm"
            truncate
            class="option-title-text"
            :title="titleTooltip"
          >
            {{ data.title }}
          </DouText>
          <DouTag v-if="data.recommended" size="sm" tone="neutral" class="option-recommended-badge">
            {{ t('artifact.option.recommended') }}
          </DouTag>
        </div>
        <DouText
          variant="tertiary"
          size="sm"
          truncate
          class="option-note-compact"
          :title="data.note"
        >
          {{ data.note }}
        </DouText>
      </div>

      <div v-else class="option-title">
        <DouText weight="medium" truncate class="option-title-text" :title="titleTooltip">
          {{ data.title }}
        </DouText>
        <DouTag v-if="data.recommended" size="sm" tone="neutral" class="option-recommended-badge">
          {{ t('artifact.option.recommended') }}
        </DouTag>
        <DouText
          v-if="embeddedProto && embeddedHeaderLayout.showSize && protoSizeLabel"
          variant="tertiary"
          size="sm"
          class="option-proto-size"
          :title="protoSizeLabel"
        >
          {{ protoSizeLabel }}
        </DouText>
      </div>

      <div class="option-actions" data-dou-nodrag @pointerdown.stop>
        <div
          v-if="embeddedControls"
          class="option-proto-actions"
          :data-proto-controls-for="embeddedControls.nodeId"
        >
          <DouPopover
            v-if="embeddedControls.tweakSpecs.length > 0"
            :open="embeddedControls.tweaksOpen"
            placement="right-start"
            width="auto"
            :aria-label="t('artifact.prototype.tweaksTitle')"
            @update:open="embeddedControls.setTweaksOpen"
          >
            <DouButton
              size="xs"
              class="option-proto-btn"
              :variant="
                embeddedControls.tweaksOpen || embeddedControls.modifiedCount > 0 ? 'soft' : 'ghost'
              "
              :tone="embeddedControls.modifiedCount > 0 ? 'primary' : 'neutral'"
              :aria-label="t('artifact.prototype.tweaksTitle')"
              :title="t('artifact.prototype.tweaksTitle')"
              @click.stop
            >
              <template #leading><SlidersIcon /></template>
              <template v-if="!embeddedHeaderLayout.compactTweaks">
                {{ t('artifact.prototype.tweaks') }}
              </template>
              <span
                v-if="embeddedControls.modifiedCount > 0"
                class="option-proto-tweak-count"
                :class="{ 'is-compact': embeddedHeaderLayout.compactTweaks }"
              >
                {{ embeddedControls.modifiedCount }}
              </span>
            </DouButton>
            <template #content>
              <PrototypeTweaksPanel
                :specs="embeddedControls.tweakSpecs"
                :values="embeddedControls.liveValues"
                :readonly="readonly"
                :show-send="embeddedControls.showSend"
                :can-send="embeddedControls.canSend"
                :sending="embeddedControls.sending"
                :sent="embeddedControls.sent"
                @change="embeddedControls.onTweakChange"
                @reset="embeddedControls.onTweakReset"
                @send="embeddedControls.onTweakSend"
              />
            </template>
          </DouPopover>

          <template v-if="embeddedControls.interacting">
            <DouTag
              size="sm"
              tone="primary"
              class="option-proto-mode-tag"
              :title="t('artifact.prototype.interacting')"
            >
              {{
                embeddedHeaderLayout.compactModeTag
                  ? t('artifact.prototype.interactingShort')
                  : t('artifact.prototype.interacting')
              }}
            </DouTag>
            <DouButton
              size="xs"
              variant="ghost"
              class="option-proto-btn option-proto-fullscreen-btn"
              :data-proto-fullscreen-for="embeddedControls.nodeId"
              :aria-label="t('artifact.prototype.fullscreen')"
              :title="t('artifact.prototype.fullscreen')"
              @click.stop="embeddedControls.enterFullscreen"
            >
              <MaximizeIcon />
            </DouButton>
            <DouButton
              size="xs"
              variant="ghost"
              class="option-proto-btn"
              :aria-label="t('artifact.prototype.exitInteract')"
              :title="t('artifact.prototype.exitInteract')"
              @click.stop="embeddedControls.exitInteract"
            >
              <CloseIcon />
            </DouButton>
          </template>
          <template v-else>
            <DouButton
              size="xs"
              variant="ghost"
              class="option-proto-btn"
              :aria-label="t('artifact.prototype.interact')"
              :title="t('artifact.prototype.doubleClickHint')"
              @click.stop="embeddedControls.enterInteract"
            >
              <template #leading><MousePointerClickIcon /></template>
              <template v-if="!embeddedHeaderLayout.compactInteract">
                {{ t('artifact.prototype.interact') }}
              </template>
            </DouButton>
            <DouButton
              size="xs"
              variant="ghost"
              class="option-proto-btn option-proto-fullscreen-btn"
              :data-proto-fullscreen-for="embeddedControls.nodeId"
              :aria-label="t('artifact.prototype.fullscreen')"
              :title="t('artifact.prototype.fullscreen')"
              @click.stop="embeddedControls.enterFullscreen"
            >
              <MaximizeIcon />
            </DouButton>
          </template>
          <span class="option-action-sep" aria-hidden="true" />
        </div>

        <DouButton
          size="sm"
          class="option-pick"
          :variant="isChosen ? 'soft' : 'ghost'"
          :tone="isChosen ? 'primary' : 'neutral'"
          :disabled="readonly"
          :aria-pressed="isChosen"
          @click.stop="pick"
        >
          <template v-if="isChosen" #leading><CheckCircleIcon /></template>
          {{ isChosen ? t('artifact.option.chosen') : t('artifact.option.choose') }}
        </DouButton>
      </div>
    </div>

    <div v-if="noteLayout.mode === 'block'" class="option-note">
      <DouText
        as="div"
        variant="tertiary"
        size="sm"
        :truncate="noteLayout.maxLines"
        class="option-note-text"
        :title="data.note"
      >
        {{ data.note }}
      </DouText>
    </div>

    <div v-if="hasInlineBody" class="option-body">
      <div class="option-body-text">{{ inlineText }}</div>
    </div>
  </div>
</template>

<style scoped>
.option {
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
  width: 100%;
  height: 100%;
  overflow: hidden;
  border-radius: calc(var(--dou-flow-editor-node-radius, var(--dou-radius-container)) - 1px);
  transition: opacity 0.15s ease;
}

.option.has-inline-body {
  height: auto;
}

.option.is-chosen {
  background: color-mix(in oklab, var(--dou-color-primary) 3.5%, transparent);
}

.option.is-confirmed-dim {
  opacity: 0.62;
}

.option-head {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
  box-sizing: border-box;
  min-width: 0;
  height: 40px;
  padding: 0 8px 0 12px;
  overflow: hidden;
}

.option-head.has-block-note {
  height: 36px;
  padding: 4px 8px 0 12px;
}

.option-head.is-compact-note {
  padding: 2px 8px 3px 12px;
}

.option-head-main {
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  justify-content: center;
  gap: 1px;
  min-width: 0;
  overflow: hidden;
}

.option-title {
  display: flex;
  flex: 1 1 0;
  align-items: center;
  gap: 6px;
  min-width: 0;
  overflow: hidden;
}

.option-head-main > .option-title {
  flex: none;
  min-height: 19px;
  line-height: 18px;
}

.option-title-text {
  flex: 0 1 auto;
  min-width: 0;
}

.option-recommended-badge {
  flex: none;
}

.option-proto-size {
  flex: none;
  white-space: nowrap;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.option-actions {
  display: flex;
  flex: none;
  flex-shrink: 0;
  align-items: center;
  gap: 4px;
}

.option-proto-actions {
  display: flex;
  flex: none;
  align-items: center;
  gap: 2px;
}

.option-proto-btn {
  flex: none;
}

.option-proto-tweak-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  margin-left: 4px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--dou-color-primary);
  color: var(--dou-color-primary-on);
  font-size: 11px;
  line-height: 1;
}

.option-proto-tweak-count.is-compact {
  margin-left: 0;
}

.option-proto-mode-tag {
  flex: none;
}

.option-action-sep {
  flex: none;
  width: 1px;
  height: 14px;
  margin: 0 3px;
  background: var(--dou-color-border);
}

.option-pick {
  flex: none;
  flex-shrink: 0;
  white-space: nowrap;
}

.option-note-compact {
  display: block;
  min-width: 0;
  font-size: 12px;
  line-height: 15px;
}

.option-note {
  display: flex;
  flex: none;
  flex-direction: column;
  box-sizing: border-box;
  width: 100%;
  padding: 2px 12px 8px;
  overflow: hidden;
}

.option-note-text {
  min-width: 0;
  line-height: 1.45;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.option-body {
  display: flex;
  flex: 1 0 auto;
  flex-direction: column;
  box-sizing: border-box;
  width: 100%;
  padding: 10px 12px 14px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.option-body-text {
  min-width: 0;
  color: var(--dou-color-text);
  font-size: var(--dou-font-size-md);
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}
</style>
