<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { EditableStep } from '@/api/client'
import ProviderIcon from './ProviderIcon.vue'

export interface DraftStep extends EditableStep {
  key: number
}

const props = defineProps<{
  adding: boolean
  editId: string
  draftId: string
  steps: DraftStep[]
  providers: string[]
  loading: boolean
  ready: boolean
  saving: boolean
  error: string
  yaml: string
}>()

const emit = defineEmits<{
  'update:draftId': [value: string]
  'add-step': []
  'move-step': [from: number, to: number]
  'remove-step': [index: number]
  save: []
  cancel: []
}>()

const selectedIndex = ref(0)
const advancedOpen = ref(false)
const yamlOpen = ref(false)
const dirty = ref(false)
const promptRef = ref<HTMLTextAreaElement | null>(null)
const stepIdRef = ref<HTMLInputElement | null>(null)

const currentStep = computed(() => props.steps[selectedIndex.value] ?? null)

const previousSteps = computed(() =>
  props.steps
    .slice(0, selectedIndex.value)
    .map((s) => s.id.trim())
    .filter((id) => id.length > 0),
)

watch(
  () => [props.adding, props.editId],
  () => {
    selectedIndex.value = 0
    advancedOpen.value = false
    yamlOpen.value = false
    dirty.value = false
  },
)

watch(
  () => props.steps.length,
  (len) => {
    if (len === 0) {
      selectedIndex.value = 0
    } else if (selectedIndex.value >= len) {
      selectedIndex.value = len - 1
    }
  },
)

function selectStep(index: number) {
  if (index < 0 || index >= props.steps.length) return
  selectedIndex.value = index
  advancedOpen.value = false
}

function handleAddStep() {
  emit('add-step')
  dirty.value = true
  nextTick(() => {
    selectedIndex.value = Math.max(0, props.steps.length - 1)
    advancedOpen.value = false
    stepIdRef.value?.focus()
  })
}

function handleMoveStep(delta: number) {
  const dest = selectedIndex.value + delta
  if (dest < 0 || dest >= props.steps.length) return
  emit('move-step', selectedIndex.value, dest)
  selectedIndex.value = dest
  dirty.value = true
}

function handleRemoveStep() {
  if (props.steps.length <= 1) return
  const idx = selectedIndex.value
  emit('remove-step', idx)
  if (selectedIndex.value >= props.steps.length - 1) {
    selectedIndex.value = Math.max(0, props.steps.length - 2)
  }
  dirty.value = true
}

function insertVariable(token: string) {
  const step = currentStep.value
  if (!step) return
  const el = promptRef.value
  const current = step.prompt ?? ''
  const start = el?.selectionStart ?? current.length
  const end = el?.selectionEnd ?? current.length
  const before = current.slice(0, start)
  const after = current.slice(end)
  const sep = before.length > 0 && !before.endsWith('\n') && !before.endsWith(' ') ? '\n' : ''
  const inserted = `${sep}${token}`
  step.prompt = before + inserted + after
  dirty.value = true
  nextTick(() => {
    if (!el) return
    const pos = start + inserted.length
    el.focus()
    el.setSelectionRange(pos, pos)
  })
}

function setTimeoutPreset(preset: string) {
  const step = currentStep.value
  if (!step) return
  step.timeout = preset
  dirty.value = true
}

function onSubmit() {
  // Validate all steps so hidden steps don't silently fail HTML5 validation.
  if (!props.draftId.trim()) return
  const invalidIdx = props.steps.findIndex((s) => !s.id.trim() || !s.provider || !s.prompt.trim())
  if (invalidIdx !== -1 && invalidIdx !== selectedIndex.value) {
    selectedIndex.value = invalidIdx
    return
  }
  emit('save')
}
</script>

<template>
  <form class="editor-shell" @submit.prevent="onSubmit">
    <!-- Top Sticky Header -->
    <header class="editor-head">
      <div class="editor-head-left">
        <button
          type="button"
          class="back-btn"
          title="Back to workflows"
          aria-label="Back to workflows"
          :disabled="saving"
          @click="emit('cancel')"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="m15 18-6-6 6-6" />
          </svg>
        </button>

        <div class="editor-logo" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
            <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
          </svg>
        </div>

        <div class="editor-title-block">
          <div class="editor-crumb-row">
            <span class="editor-crumb">{{ adding ? 'New workflow' : 'Edit workflow' }}</span>
            <span v-if="dirty" class="dirty-pill">
              <span class="dirty-dot" aria-hidden="true"></span>
              Unsaved changes
            </span>
          </div>
          <div class="editor-id-row">
            <input
              :value="draftId"
              type="text"
              class="id-input"
              :readonly="!adding"
              required
              pattern="[A-Za-z0-9_\-]+"
              placeholder="workflow-id"
              aria-label="Workflow ID"
              @input="emit('update:draftId', ($event.target as HTMLInputElement).value); dirty = true"
            />
            <span class="version-tag">v1</span>
          </div>
        </div>
      </div>

      <div class="editor-head-actions">
        <button
          type="button"
          class="btn-secondary"
          :disabled="loading || saving"
          @click="emit('cancel')"
        >
          Cancel
        </button>
        <button
          type="submit"
          class="btn-primary"
          :disabled="loading || saving || !ready"
          :aria-busy="saving"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M20 6 9 17l-5-5" />
          </svg>
          <span>{{ saving ? 'Saving…' : 'Save workflow' }}</span>
        </button>
      </div>
    </header>

    <div v-if="error" role="alert" class="editor-alert">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <circle cx="12" cy="12" r="10" />
        <path d="M12 8v4" />
        <path d="M12 16h.01" />
      </svg>
      <span>{{ error }}</span>
    </div>

    <p v-if="loading" aria-busy="true" class="muted">Loading workflow…</p>

    <!-- Master-Detail Pipeline Workbench -->
    <div v-else-if="ready" class="workbench">
      <!-- Left Rail: Pipeline Steps -->
      <aside class="steps-rail" aria-label="Pipeline steps">
        <div class="panel-bar">
          <span class="panel-bar-title">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="6" cy="6" r="3" />
              <circle cx="18" cy="18" r="3" />
              <path d="M6 9v6a3 3 0 0 0 3 3h6" />
            </svg>
            Pipeline steps
          </span>
          <span class="panel-bar-meta">{{ steps.length }} step{{ steps.length === 1 ? '' : 's' }}</span>
        </div>

        <div class="rail-body">
          <!-- Run Input Brief Anchor -->
          <div class="brief-anchor">
            <span class="anchor-icon" aria-hidden="true">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
              </svg>
            </span>
            <span class="truncate">Run input <code>brief</code></span>
          </div>

          <div class="connector" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M12 5v14" />
              <path d="m19 12-7 7-7-7" />
            </svg>
          </div>

          <!-- Step Nodes -->
          <div v-for="(step, idx) in steps" :key="step.key" class="step-node-wrap">
            <button
              type="button"
              :class="['step-node', { active: idx === selectedIndex }]"
              @click="selectStep(idx)"
            >
              <span :class="['node-num', { active: idx === selectedIndex }]">{{ idx + 1 }}</span>
              <div class="node-info">
                <div class="node-id">{{ step.id.trim() || '(unnamed step)' }}</div>
                <div class="node-meta">
                  <ProviderIcon v-if="step.provider" :provider="step.provider" size="sm" />
                  <span class="mono">{{ step.provider || 'no provider' }}</span>
                  <span v-if="step.timeout?.trim()">· {{ step.timeout.trim() }}</span>
                  <span v-if="step.responseStructure?.trim()">· JSON</span>
                </div>
              </div>
              <span
                v-if="step.timeout?.trim() || step.responseStructure?.trim()"
                class="adv-dot"
                title="Has advanced options"
              ></span>
            </button>

            <div v-if="idx < steps.length - 1" class="connector" aria-hidden="true">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 5v14" />
                <path d="m19 12-7 7-7-7" />
              </svg>
            </div>
          </div>

          <button
            type="button"
            class="add-step-btn"
            :disabled="saving || steps.length >= 100"
            @click="handleAddStep"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
              <path d="M12 5v14" />
              <path d="M5 12h14" />
            </svg>
            Add step
          </button>
        </div>
      </aside>

      <!-- Right Pane: Focused Single-Step Editor -->
      <section v-if="currentStep" class="step-pane">
        <div class="panel-bar">
          <div class="step-pane-title">
            <span class="step-badge">Step {{ selectedIndex + 1 }}</span>
            <ProviderIcon v-if="currentStep.provider" :provider="currentStep.provider" size="sm" />
            <strong class="truncate">{{ currentStep.id.trim() || 'Untitled step' }}</strong>
          </div>

          <div class="step-controls">
            <button
              type="button"
              class="icon-ctl"
              title="Move step up"
              aria-label="Move step up"
              :disabled="saving || selectedIndex === 0"
              @click="handleMoveStep(-1)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m18 15-6-6-6 6" />
              </svg>
            </button>
            <button
              type="button"
              class="icon-ctl"
              title="Move step down"
              aria-label="Move step down"
              :disabled="saving || selectedIndex === steps.length - 1"
              @click="handleMoveStep(1)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m6 9 6 6 6-6" />
              </svg>
            </button>
            <span class="ctl-sep" aria-hidden="true"></span>
            <button
              type="button"
              class="icon-ctl danger"
              title="Remove step"
              aria-label="Remove step"
              :disabled="saving || steps.length <= 1"
              @click="handleRemoveStep"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M3 6h18" />
                <path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" />
                <path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
              </svg>
            </button>
          </div>
        </div>

        <fieldset class="step-body" :disabled="saving">
          <!-- Row 1: Step ID & Provider -->
          <div class="two-col">
            <div class="field">
              <label for="wf-step-id">Step ID</label>
              <input
                id="wf-step-id"
                ref="stepIdRef"
                v-model="currentStep.id"
                type="text"
                class="field-input mono"
                required
                pattern="[A-Za-z0-9_\-]+"
                placeholder="e.g. outline"
                @input="dirty = true"
              />
            </div>

            <div class="field">
              <label for="wf-step-provider">AI Provider</label>
              <div class="provider-select-wrap">
                <ProviderIcon :provider="currentStep.provider || 'generic'" size="sm" />
                <select
                  id="wf-step-provider"
                  v-model="currentStep.provider"
                  class="field-select"
                  required
                  @change="dirty = true"
                >
                  <option disabled value="">Select a provider</option>
                  <option
                    v-if="currentStep.provider && !providers.includes(currentStep.provider)"
                    :value="currentStep.provider"
                  >
                    {{ currentStep.provider }}
                  </option>
                  <option v-for="provider in providers" :key="provider" :value="provider">
                    {{ provider }}
                  </option>
                </select>
              </div>
            </div>
          </div>

          <!-- Row 2: Prompt + One-Click Variable Chips -->
          <div class="field">
            <div class="prompt-head">
              <label for="wf-step-prompt">Prompt</label>
              <div class="var-chips">
                <span class="var-label">Insert:</span>
                <button
                  type="button"
                  class="var-chip"
                  @click="insertVariable('{{ input.brief }}')"
                >
                  + brief
                </button>
                <button
                  v-for="prevId in previousSteps"
                  :key="prevId"
                  type="button"
                  class="var-chip"
                  @click="insertVariable(`{{ steps.${prevId}.output }}`)"
                >
                  + {{ prevId }}.output
                </button>
              </div>
            </div>

            <textarea
              id="wf-step-prompt"
              ref="promptRef"
              v-model="currentStep.prompt"
              rows="6"
              required
              class="field-textarea"
              placeholder="Write instructions for this step. Click a chip above to insert the run brief or an earlier step's output…"
              @input="dirty = true"
            ></textarea>
          </div>

          <!-- Row 3: Collapsible Advanced Options -->
          <div class="adv-card">
            <button
              type="button"
              class="adv-toggle"
              :aria-expanded="advancedOpen"
              @click="advancedOpen = !advancedOpen"
            >
              <span class="adv-toggle-left">
                <svg
                  :class="['adv-chevron', { open: advancedOpen }]"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2.2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="m9 18 6-6-6-6" />
                </svg>
                <span>Advanced options</span>
                <span class="adv-hint">(Response structure, Timeout)</span>
              </span>
              <span class="adv-badges">
                <span v-if="currentStep.timeout?.trim()" class="adv-badge mono">
                  {{ currentStep.timeout.trim() }}
                </span>
                <span v-if="currentStep.responseStructure?.trim()" class="adv-badge">Structured</span>
              </span>
            </button>

            <div v-if="advancedOpen" class="adv-body">
              <div class="field">
                <label for="wf-step-structure">
                  Response structure <span class="opt">(optional)</span>
                </label>
                <textarea
                  id="wf-step-structure"
                  v-model="currentStep.responseStructure"
                  rows="3"
                  class="field-textarea mono-sm"
                  placeholder='Example: Return a JSON object with "summary" and "next_steps".'
                  @input="dirty = true"
                ></textarea>
              </div>

              <div class="field">
                <div class="prompt-head">
                  <label for="wf-step-timeout">Timeout <span class="opt">(optional)</span></label>
                  <div class="preset-group">
                    <button type="button" class="preset-btn" @click="setTimeoutPreset('1m')">1m</button>
                    <button type="button" class="preset-btn" @click="setTimeoutPreset('2m')">2m</button>
                    <button type="button" class="preset-btn" @click="setTimeoutPreset('5m')">5m</button>
                  </div>
                </div>
                <input
                  id="wf-step-timeout"
                  v-model="currentStep.timeout"
                  type="text"
                  class="field-input mono timeout-input"
                  placeholder="e.g. 2m"
                  @input="dirty = true"
                />
              </div>
            </div>
          </div>
        </fieldset>

        <!-- Step Navigation + YAML Preview Footer -->
        <div class="step-footer">
          <div class="pager-controls">
            <button
              type="button"
              class="btn-pager"
              :disabled="selectedIndex === 0"
              @click="selectStep(selectedIndex - 1)"
            >
              ← Prev
            </button>
            <span class="pager-label">{{ selectedIndex + 1 }} / {{ steps.length }}</span>
            <button
              type="button"
              class="btn-pager"
              :disabled="selectedIndex === steps.length - 1"
              @click="selectStep(selectedIndex + 1)"
            >
              Next →
            </button>
          </div>

          <button type="button" class="yaml-toggle" @click="yamlOpen = !yamlOpen">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <polyline points="16 18 22 12 16 6" />
              <polyline points="8 6 2 12 8 18" />
            </svg>
            {{ yamlOpen ? 'Hide YAML' : 'View YAML' }}
          </button>
        </div>

        <div v-if="yamlOpen" class="yaml-preview">
          <pre><code>{{ yaml }}</code></pre>
        </div>
      </section>
    </div>
  </form>
</template>

<style scoped>
.editor-shell {
  display: flex;
  flex-direction: column;
  gap: 1.125rem;
}

/* Header */
.editor-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
}
.editor-head-left {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  min-width: 0;
}
.back-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  margin: 0;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
  flex: none;
}
.back-btn:hover:not(:disabled) {
  color: var(--app-text);
  background: var(--app-surface);
}
.back-btn svg {
  width: 1rem;
  height: 1rem;
}

.editor-logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  border-radius: 0.6rem;
  background: rgba(217, 119, 87, 0.14);
  color: var(--app-accent);
  flex: none;
}
.editor-logo svg {
  width: 1.15rem;
  height: 1.15rem;
}

.editor-title-block {
  min-width: 0;
}
.editor-crumb-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.editor-crumb {
  font-size: 0.75rem;
  color: var(--app-muted);
}
.dirty-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  padding: 0.05rem 0.45rem;
  border-radius: 999px;
  font-size: 0.6875rem;
  font-weight: 500;
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.dirty-dot {
  width: 0.35rem;
  height: 0.35rem;
  border-radius: 50%;
  background: currentColor;
}
.editor-id-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-top: 0.1rem;
}
.id-input {
  width: 15rem;
  max-width: 100%;
  height: auto;
  margin: 0 0 0 -0.35rem;
  padding: 0.15rem 0.4rem;
  border: 1px solid transparent;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-text);
  font-size: 1.125rem;
  font-weight: 600;
  letter-spacing: -0.01em;
  box-shadow: none;
}
.id-input:not([readonly]):hover {
  border-color: var(--app-border);
}
.id-input:not([readonly]):focus {
  border-color: var(--app-info);
  background: var(--app-card-bg);
  box-shadow: none;
}
.id-input[readonly] {
  cursor: default;
}
.version-tag {
  padding: 0.1rem 0.4rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  flex: none;
}

.editor-head-actions {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex: none;
}
.btn-secondary,
.btn-primary {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.45rem 0.875rem;
  border-radius: 0.5rem;
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-secondary:hover:not(:disabled) {
  background: var(--app-surface);
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:hover:not(:disabled) {
  opacity: 0.9;
}
.btn-primary:disabled,
.btn-secondary:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.btn-primary svg {
  width: 0.875rem;
  height: 0.875rem;
}

.editor-alert {
  display: flex;
  align-items: flex-start;
  gap: 0.5rem;
  padding: 0.65rem 0.875rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-danger);
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}
.editor-alert svg {
  width: 1rem;
  height: 1rem;
  flex: none;
  margin-top: 0.1rem;
}

/* Workbench Grid */
.workbench {
  display: grid;
  grid-template-columns: 16.5rem minmax(0, 1fr);
  gap: 1.125rem;
  align-items: start;
}

/* Shared Panel Card & Bar */
.steps-rail,
.step-pane {
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
  overflow: hidden;
}
.panel-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.6rem 0.875rem;
  background: var(--app-sidebar-bg);
  border-bottom: 1px solid var(--app-border);
  font-size: 0.75rem;
}
.panel-bar-title {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  font-weight: 600;
  color: var(--app-text);
}
.panel-bar-title svg {
  width: 0.9rem;
  height: 0.9rem;
  color: var(--app-muted);
}
.panel-bar-meta {
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}

/* Left Rail Body */
.rail-body {
  padding: 0.75rem;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.brief-anchor {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.45rem 0.625rem;
  border-radius: 0.5rem;
  border: 1px dashed var(--app-border);
  background: var(--app-bg);
  font-size: 0.75rem;
  color: var(--app-muted);
}
.brief-anchor code {
  padding: 0.05rem 0.3rem;
  font-size: 0.7rem;
  color: var(--app-text);
}
.anchor-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: 50%;
  background: var(--app-surface);
  flex: none;
}
.anchor-icon svg {
  width: 0.72rem;
  height: 0.72rem;
}
.connector {
  display: flex;
  justify-content: center;
  padding: 0.1rem 0;
  color: var(--app-muted);
  opacity: 0.55;
}
.connector svg {
  width: 0.85rem;
  height: 0.85rem;
}

.step-node-wrap {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.step-node {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  width: 100%;
  margin: 0;
  padding: 0.55rem 0.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  text-align: left;
  cursor: pointer;
  box-shadow: none;
  transition: border-color 0.12s ease, background-color 0.12s ease;
}
.step-node:hover {
  border-color: var(--app-muted);
}
.step-node.active {
  border-color: var(--app-info);
  background: var(--app-info-bg);
}
.node-num {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: 50%;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  font-weight: 600;
  flex: none;
}
.node-num.active {
  border-color: var(--app-info);
  background: var(--app-info);
  color: #fff;
}
.node-info {
  min-width: 0;
  flex: 1;
}
.node-id {
  font-size: 0.8125rem;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.node-meta {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  margin-top: 0.15rem;
  font-size: 0.7rem;
  color: var(--app-muted);
}
.adv-dot {
  width: 0.4rem;
  height: 0.4rem;
  border-radius: 50%;
  background: var(--app-accent);
  flex: none;
}

.add-step-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.35rem;
  width: 100%;
  margin: 0.5rem 0 0;
  padding: 0.5rem 0.75rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.add-step-btn:hover:not(:disabled) {
  border-color: var(--app-text);
  color: var(--app-text);
  background: var(--app-surface);
}
.add-step-btn svg {
  width: 0.85rem;
  height: 0.85rem;
}

/* Right Step Pane */
.step-pane-title {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  min-width: 0;
  font-size: 0.8125rem;
  color: var(--app-text);
}
.step-badge {
  padding: 0.1rem 0.45rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  font-weight: 600;
  flex: none;
}
.step-controls {
  display: flex;
  align-items: center;
  gap: 0.15rem;
}
.icon-ctl {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.75rem;
  height: 1.75rem;
  margin: 0;
  padding: 0;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
}
.icon-ctl:hover:not(:disabled) {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.icon-ctl.danger:hover:not(:disabled) {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.icon-ctl:disabled {
  opacity: 0.3;
  cursor: not-allowed;
}
.icon-ctl svg {
  width: 0.875rem;
  height: 0.875rem;
}
.ctl-sep {
  width: 1px;
  height: 1rem;
  background: var(--app-border);
  margin: 0 0.25rem;
}

.step-body {
  border: 0;
  margin: 0;
  padding: 1.125rem;
  display: flex;
  flex-direction: column;
  gap: 1rem;
}
.two-col {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.875rem;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.field label {
  margin: 0;
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--app-muted);
}
.opt {
  opacity: 0.7;
  font-weight: 400;
}
.field-input,
.field-textarea {
  width: 100%;
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.875rem;
  box-shadow: none;
}
.field-input {
  height: 2.35rem;
  padding: 0 0.75rem;
}
.field-textarea {
  padding: 0.7rem 0.8rem;
  line-height: 1.5;
  resize: vertical;
}
.field-input:focus,
.field-textarea:focus,
.field-select:focus {
  border-color: var(--app-info);
  box-shadow: none;
}
.provider-select-wrap {
  position: relative;
  display: flex;
  align-items: center;
}
.provider-select-wrap > :first-child {
  position: absolute;
  left: 0.625rem;
  pointer-events: none;
}
.field-select {
  width: 100%;
  height: 2.35rem;
  margin: 0;
  padding: 0 2rem 0 2.25rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background-color: var(--app-bg);
  color: var(--app-text);
  font-size: 0.875rem;
  box-shadow: none;
  cursor: pointer;
}

/* Variable Chips */
.prompt-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}
.var-chips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.35rem;
}
.var-label {
  font-size: 0.7rem;
  color: var(--app-muted);
}
.var-chip {
  width: auto;
  margin: 0;
  padding: 0.15rem 0.5rem;
  border: 1px solid var(--app-border);
  border-radius: 0.375rem;
  background: var(--app-bg);
  color: var(--app-info);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  cursor: pointer;
  box-shadow: none;
}
.var-chip:hover {
  border-color: var(--app-info);
  background: var(--app-info-bg);
}

/* Advanced Accordion */
.adv-card {
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-sidebar-bg);
  overflow: hidden;
}
.adv-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  width: 100%;
  margin: 0;
  padding: 0.6rem 0.8rem;
  border: 0;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.adv-toggle:hover {
  color: var(--app-text);
}
.adv-toggle-left {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
}
.adv-chevron {
  width: 0.85rem;
  height: 0.85rem;
  transition: transform 0.15s ease;
}
.adv-chevron.open {
  transform: rotate(90deg);
}
.adv-hint {
  opacity: 0.75;
  font-weight: 400;
}
.adv-badges {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
}
.adv-badge {
  padding: 0.1rem 0.45rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.7rem;
}
.adv-body {
  padding: 0.85rem 0.85rem 1rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-card-bg);
  display: flex;
  flex-direction: column;
  gap: 0.875rem;
}
.preset-group {
  display: flex;
  align-items: center;
  gap: 0.25rem;
}
.preset-btn {
  width: auto;
  margin: 0;
  padding: 0.1rem 0.45rem;
  border: 1px solid var(--app-border);
  border-radius: 0.3rem;
  background: var(--app-bg);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  cursor: pointer;
  box-shadow: none;
}
.preset-btn:hover {
  color: var(--app-text);
  border-color: var(--app-muted);
}
.timeout-input {
  max-width: 11rem;
}

/* Footer Pager & YAML */
.step-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.6rem 0.875rem;
  background: var(--app-sidebar-bg);
  border-top: 1px solid var(--app-border);
  font-size: 0.75rem;
}
.pager-controls {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.btn-pager {
  width: auto;
  margin: 0;
  padding: 0.25rem 0.6rem;
  border: 1px solid var(--app-border);
  border-radius: 0.375rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.75rem;
  cursor: pointer;
  box-shadow: none;
}
.btn-pager:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}
.pager-label {
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.yaml-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  width: auto;
  margin: 0;
  padding: 0.25rem 0.55rem;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
  cursor: pointer;
  box-shadow: none;
}
.yaml-toggle:hover {
  color: var(--app-text);
  background: var(--app-surface-hover);
}
.yaml-toggle svg {
  width: 0.85rem;
  height: 0.85rem;
}
.yaml-preview {
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
  padding: 0.75rem;
}
.yaml-preview pre {
  margin: 0;
  font-size: 0.75rem;
  border-radius: 0.5rem;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.mono-sm {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.8rem;
}
.truncate {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 780px) {
  .workbench {
    grid-template-columns: 1fr;
  }
  .two-col {
    grid-template-columns: 1fr;
  }
}
</style>
