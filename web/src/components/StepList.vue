<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  githubActionLabel,
  isGitHubStep,
  isJiraStep,
  isSignalStep,
  jiraActionLabel,
  signalActionLabel,
  signalDeliveryOutcome,
  type Attempt,
  type RunState,
  type Step,
  type StepEstimate,
} from '@/api/client'
import { listNames, parallelGroups } from '@/lib/parallel'
import ProviderIcon from './ProviderIcon.vue'
import RichMessage from './RichMessage.vue'
import StateBadge from './StateBadge.vue'

type StepState = RunState | 'pending' | 'blocked'

const props = withDefaults(
  defineProps<{
    steps: Step[]
    attempts: Attempt[]
    now?: number
    /** When true, every step result starts collapsed. Per-step toggles override it. */
    resultsHidden?: boolean
    /** Step IDs that cannot start because a step they need did not succeed. */
    blocked?: string[]
    /** Step IDs that offer Continue from their partial output. */
    continuable?: string[]
    /** Disables step actions while a run action is in flight. */
    acting?: boolean
    /** The run's GitHub repository, used by GitHub steps without their own. */
    githubRepo?: string
    /** Pull request numbers chosen at start, keyed by step ID. */
    pullRequests?: Record<string, number>
    /** The run's Jira project, used by Jira steps that create without their own. */
    jiraProject?: string
    /** Jira issue keys chosen at start, keyed by step ID. */
    jiraIssues?: Record<string, string>
    /** Shows only the steps of this Run workflow step; empty shows the top level. */
    group?: string
    /** Usual durations from earlier runs of the workflow, keyed by step ID. */
    estimates?: Record<string, StepEstimate>
    /** True when the run can be retried, so failed steps offer Retry step. */
    retryable?: boolean
    /** True while the run runs: only failed steps offer Retry step then. */
    running?: boolean
    /** Step IDs whose success is out of date: they run again on Retry or Continue. */
    stale?: string[]
    /** True when the run is not running, so succeeded agent steps offer a chat to revise their output. */
    revisable?: boolean
  }>(),
  {
    now: () => Date.now(), resultsHidden: true, blocked: () => [], continuable: () => [], acting: false, group: '',
    estimates: () => ({}), retryable: false, running: false, stale: () => [], revisable: false,
  },
)

/** Where a GitHub step works: owner/repo, with #number for a pull request it reads. */
function githubTarget(step: Step) {
  const repo = step.repo || props.githubRepo
  if (!repo) return ''
  if (step.action !== 'read_pull_request') return repo
  const number = step.number || props.pullRequests?.[step.id]
  return number ? `${repo}#${number}` : repo
}

/** What a Jira step works on: the issue it reads or comments on, or the project it creates in. */
function jiraTarget(step: Step) {
  if (step.action === 'create_issue') return step.project || props.jiraProject || ''
  return step.issue || props.jiraIssues?.[step.id] || ''
}

const emit = defineEmits<{
  /** Continue the given step from its partial output. */
  continue: [step: string]
  /** Run the given step again from scratch, then the steps that need it. */
  retry: [step: string]
  /** Ask the given step to change its output as message says, then rerun the steps that need it. */
  revise: [step: string, message: string]
}>()

// Indexes of the steps shown at this level. Steps a Run workflow step ran are
// shown inside its card by a nested list.
const shown = computed(() =>
  props.steps.flatMap((step, index) => ((step.group ?? '') === props.group ? [index] : [])),
)

/**
 * What a step waits for at its own level. A Run workflow step waits for its
 * inner steps, which in turn wait for what the step itself was given; that
 * outside set is what places it among its siblings.
 */
function levelNeeds(step: Step): string[] {
  if (!step.uses) return step.needs ?? []
  const inside = step.id + '/'
  const outside = new Set<string>()
  for (const inner of props.steps) {
    if (!inner.id.startsWith(inside)) continue
    for (const need of inner.needs ?? []) if (!need.startsWith(inside)) outside.add(need)
  }
  return [...outside]
}

// Steps that wait for the same steps run side by side.
const groups = computed(() =>
  parallelGroups(shown.value, (index) => levelNeeds(props.steps[index]!)).map((group) =>
    group.map((position) => shown.value[position]!),
  ),
)

/** Indexes of the steps Run workflow step index ran directly. */
function membersOf(index: number): number[] {
  const id = props.steps[index]!.id
  return props.steps.flatMap((step, i) => (step.group === id ? [i] : []))
}

/** A step's ID without the Run workflow step it is in. */
function shortId(step: Step): string {
  return step.group ? step.id.slice(step.group.length + 1) : step.id
}

// Run workflow steps whose inner steps are shown; unset follows their state.
const openWorkflows = ref<Record<string, boolean>>({})

function workflowOpen(index: number): boolean {
  const id = props.steps[index]!.id
  const state = stepState(index)
  return openWorkflows.value[id] ?? (state === 'running' || state === 'failed' || state === 'interrupted' || state === 'paused')
}

function toggleWorkflow(index: number) {
  const id = props.steps[index]!.id
  openWorkflows.value = { ...openWorkflows.value, [id]: !workflowOpen(index) }
}

function groupState(group: number[]): StepState {
  const states = group.map(stepState)
  for (const state of ['running', 'failed', 'interrupted', 'paused', 'canceled'] as const) {
    if (states.includes(state)) return state
  }
  if (states.every((state) => state === 'succeeded')) return 'succeeded'
  if (states.every((state) => state === 'blocked')) return 'blocked'
  return 'pending'
}

function waitingNote(step: Step, index: number): string {
  const needs = levelNeeds(step)
  if (stepState(index) === 'blocked') {
    const stopped = needs.filter((id) => {
      const i = props.steps.findIndex((s) => s.id === id)
      return i >= 0 && stepState(i) !== 'succeeded'
    })
    return `Blocked: ${listNames(stopped.length ? stopped : needs)} did not succeed. Retry to run it.`
  }
  if (needs.length === 0) return 'Waiting to start…'
  return `Waiting for ${listNames(needs)}…`
}

// Attempts grouped by step index; a retried step has several. Declared before
// the auto-scroll watchers below, which read it as soon as they are set up.
const attemptsByStep = computed(() =>
  props.steps.map((_, index) => props.attempts.filter((attempt) => attempt.step === index)),
)

const copiedKey = ref('')
const openLogs = ref<Record<string, boolean>>({})
// Per-attempt overrides of the global resultsHidden setting.
const resultOverrides = ref<Record<string, boolean>>({})
// Track output elements & whether each streaming box is pinned to the bottom.
const outputEls = new Map<string, HTMLElement>()
const pinnedToBottom = new Map<string, boolean>()
let copiedTimer: ReturnType<typeof setTimeout> | undefined

function setOutputEl(key: string, el: unknown) {
  if (el instanceof HTMLElement) {
    outputEls.set(key, el)
    if (!pinnedToBottom.has(key)) pinnedToBottom.set(key, true)
  } else {
    outputEls.delete(key)
  }
}

function onOutputScroll(key: string, event: Event) {
  const el = event.target as HTMLElement | null
  if (!el) return
  const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= 48
  pinnedToBottom.set(key, nearBottom)
}

// Auto-scroll streaming output boxes (and keep the active step visible) as new text arrives.
const streamingSignature = computed(() =>
  props.steps
    .map((_, index) => {
      const list = attemptsByStep.value[index] ?? []
      return list
        .map((a, n) => `${index}-${n}:${a.state}:${a.output.length}`)
        .join('|')
    })
    .join(';'),
)

watch(streamingSignature, async () => {
  await nextTick()
  let lastStreamingEl: HTMLElement | null = null
  for (let index = 0; index < props.steps.length; index++) {
    const list = attemptsByStep.value[index] ?? []
    for (let n = 0; n < list.length; n++) {
      const attempt = list[n]!
      if (attempt.state !== 'running' || !attempt.output) continue
      const key = `${index}-${n}`
      const el = outputEls.get(key)
      if (!el) continue
      if (pinnedToBottom.get(key) !== false) {
        el.scrollTop = el.scrollHeight
        lastStreamingEl = el
      }
    }
  }
  if (lastStreamingEl) {
    const rect = lastStreamingEl.getBoundingClientRect()
    const outOfView = rect.bottom > window.innerHeight || rect.top < 0
    if (outOfView) {
      lastStreamingEl.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
    }
  }
})

// Changing the global setting resets the individual toggles.
watch(
  () => props.resultsHidden,
  () => {
    resultOverrides.value = {}
  },
)

// Text still being generated is shown unless the user hid it.
function isResultHidden(key: string, attempt?: Attempt): boolean {
  return resultOverrides.value[key] ?? (attempt?.state === 'running' ? false : props.resultsHidden)
}

// Output of an attempt that stopped early: shown, but never used by later steps.
function isPartial(attempt: Attempt): boolean {
  return attempt.state !== 'succeeded' && attempt.state !== 'running' && Boolean(attempt.output)
}

function toggleResult(key: string, attempt?: Attempt) {
  resultOverrides.value[key] = !isResultHidden(key, attempt)
}

function lineCount(text: string): number {
  return text.split('\n').length
}


/** True when the step's latest attempt failed and an automatic retry is due. */
function retryingAutomatically(index: number): boolean {
  const list = attemptsByStep.value[index] ?? []
  const last = list[list.length - 1]
  return !!last?.logs?.some((log) => log.message.startsWith('Retrying automatically'))
}

function stepState(index: number): StepState {
  const list = attemptsByStep.value[index] ?? []
  // A success built on work that ran again since will run again: show it as waiting.
  if (props.stale.includes(props.steps[index]?.id ?? '')) return 'pending'
  if (list.length > 0) return list[list.length - 1]!.state
  // A Run workflow step has no attempt until its steps finish; show theirs.
  if (props.steps[index]?.uses) {
    const inner = groupState(membersOf(index))
    if (inner !== 'pending' && inner !== 'succeeded' && inner !== 'blocked') return inner
  }
  return props.blocked.includes(props.steps[index]?.id ?? '') ? 'blocked' : 'pending'
}

function attemptDurationMs(attempt: Attempt): number | null {
  if (attempt.durationMs !== undefined) return attempt.durationMs
  if (!attempt.startedAt) return null
  const start = new Date(attempt.startedAt).getTime()
  const end = attempt.finishedAt ? new Date(attempt.finishedAt).getTime() : props.now
  if (Number.isNaN(start) || Number.isNaN(end)) return null
  return Math.max(0, end - start)
}

function stepDurationMs(index: number): number | null {
  const list = attemptsByStep.value[index] ?? []
  if (list.length === 0) return null
  return attemptDurationMs(list[list.length - 1]!)
}

/** A stopped or finished step whose own prerequisites all succeeded can be run again with the steps after it. */
function canRetryStep(index: number): boolean {
  const step = props.steps[index]
  if (!props.retryable || !step || step.uses) return false
  const state = stepState(index)
  // While other steps still run, only a failed step can be retried.
  if (props.running && (state !== 'failed' || retryingAutomatically(index))) return false
  if (state !== 'failed' && state !== 'canceled' && state !== 'interrupted' && state !== 'paused' && state !== 'succeeded') return false
  return step.needs.every((id) => {
    const need = props.steps.findIndex((candidate) => candidate.id === id)
    return need >= 0 && stepState(need) === 'succeeded'
  })
}

/** A succeeded agent step can be asked by chat to change its output. */
function canReviseStep(index: number): boolean {
  const step = props.steps[index]
  if (!props.revisable || !step || step.uses || isGitHubStep(step) || isJiraStep(step)) return false
  return stepState(index) === 'succeeded'
}

// Unsent revision messages, keyed by step ID.
const drafts = ref<Record<string, string>>({})

function sendRevision(step: Step) {
  const message = (drafts.value[step.id] ?? '').trim()
  if (!message || props.acting) return
  emit('revise', step.id, message)
  drafts.value = { ...drafts.value, [step.id]: '' }
}

/** Enter sends; Shift+Enter adds a line. */
function onDraftKey(step: Step, event: KeyboardEvent) {
  if (event.key !== 'Enter' || event.shiftKey || event.isComposing) return
  event.preventDefault()
  sendRevision(step)
}

function estimateOf(step: Step): StepEstimate | undefined {
  return step.uses ? undefined : props.estimates[step.id]
}

function estimateTitle(estimate: StepEstimate): string {
  const runs = estimate.samples === 1 ? '1 earlier run' : `the last ${estimate.samples} runs`
  return `Usually takes about ${formatDuration(estimate.ms)} (median of ${runs})`
}

/** Share of the estimate a running step has used, capped so the bar never looks finished early. */
function estimateProgress(index: number, estimate: StepEstimate): number {
  const elapsed = stepDurationMs(index) ?? 0
  return estimate.ms > 0 ? Math.min(0.97, elapsed / estimate.ms) : 0
}

/** A running step counts as slow once it takes half again as long as usual. */
function overEstimate(index: number, estimate: StepEstimate): boolean {
  return (stepDurationMs(index) ?? 0) > estimate.ms * 1.5
}

function formatDuration(ms: number | null): string {
  if (ms === null || ms < 0) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  const sec = ms / 1000
  if (sec < 60) return `${sec.toFixed(1)}s`
  const mins = Math.floor(sec / 60)
  const rem = Math.round(sec % 60)
  return rem > 0 ? `${mins}m ${rem}s` : `${mins}m`
}

function formatLogTime(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return '--:--:--'
  return d.toLocaleTimeString(undefined, {
    hour12: false,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

function formatDeliveryTime(ms: number): string {
  try {
    return new Date(ms).toLocaleString()
  } catch {
    return String(ms)
  }
}

function toggleStepLogs(key: string) {
  openLogs.value[key] = !openLogs.value[key]
}

async function copyOutput(key: string, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => (copiedKey.value = ''), 1500)
  } catch {
    // Ignore clipboard errors.
  }
}

onBeforeUnmount(() => clearTimeout(copiedTimer))
</script>

<template>
  <ol class="step-timeline">
    <li
      v-for="(group, stage) in groups"
      :key="steps[group[0]!]!.id"
      class="timeline-item"
      :data-testid="group.length > 1 ? `step-group-${stage + 1}` : undefined"
    >
      <div class="rail" aria-hidden="true">
        <span :class="['node-marker', groupState(group)]">
          <svg v-if="groupState(group) === 'succeeded'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round">
            <path d="M20 6 9 17l-5-5" />
          </svg>
          <svg v-else-if="groupState(group) === 'failed'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round">
            <path d="M18 6 6 18M6 6l12 12" />
          </svg>
          <svg v-else-if="groupState(group) === 'running'" class="spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
            <path d="M21 12a9 9 0 1 1-6.219-8.56" />
          </svg>
          <span v-else>{{ stage + 1 }}</span>
        </span>
        <span v-if="stage < groups.length - 1" class="rail-line"></span>
      </div>

      <div :class="group.length > 1 ? 'parallel-group' : 'single-step'">
      <p v-if="group.length > 1" class="parallel-label">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
          <path d="M8 4v16M16 4v16" />
        </svg>
        Parallel · {{ group.length }} agents
      </p>
      <div :class="{ 'parallel-grid': group.length > 1 }">
      <article
        v-for="index in group"
        :key="steps[index]!.id"
        :class="['step-card', stepState(index)]"
        :data-testid="`step-${steps[index]!.id}`"
      >
        <template v-for="step in [steps[index]!]" :key="step.id">
        <header class="step-header">
          <div class="step-head-left">
            <ProviderIcon :provider="step.uses ? 'workflow' : step.provider" size="sm" />
            <strong class="step-id" :title="step.id">{{ shortId(step) }}</strong>
            <template v-if="step.uses">
              <span class="provider-pill">workflow</span>
              <span class="provider-pill" :data-testid="`step-uses-${step.id}`">{{ step.uses }}</span>
            </template>
            <span v-else class="provider-pill">{{ step.provider }}</span>
            <template v-if="isGitHubStep(step)">
              <span class="provider-pill" :data-testid="`step-action-${step.id}`">{{ githubActionLabel(step) }}</span>
              <code v-if="githubTarget(step)" class="provider-pill" :data-testid="`step-target-${step.id}`">{{
                githubTarget(step)
              }}</code>
            </template>
            <template v-else-if="isJiraStep(step)">
              <span class="provider-pill" :data-testid="`step-action-${step.id}`">{{ jiraActionLabel(step) }}</span>
              <code v-if="jiraTarget(step)" class="provider-pill" :data-testid="`step-target-${step.id}`">{{ jiraTarget(step) }}</code>
            </template>
            <template v-else-if="isSignalStep(step)">
              <span class="provider-pill" :data-testid="`step-action-${step.id}`">{{ signalActionLabel(step) }}</span>
            </template>
            <span v-if="step.timeout" class="timeout-pill">timeout {{ step.timeout }}</span>
          </div>
          <div class="step-head-right">
            <span
              v-if="stepDurationMs(index) !== null"
              :class="['step-duration', { live: stepState(index) === 'running' }]"
              :data-testid="`step-duration-${step.id}`"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <circle cx="12" cy="12" r="9" />
                <path d="M12 7v5l3 2" />
              </svg>
              {{ formatDuration(stepDurationMs(index)) }}
              <template v-if="stepState(index) === 'running' && estimateOf(step)">
                <span class="estimate-of" :title="estimateTitle(estimateOf(step)!)">/ ~{{ formatDuration(estimateOf(step)!.ms) }}</span>
              </template>
            </span>
            <span
              v-else-if="estimateOf(step) && (stepState(index) === 'pending' || stepState(index) === 'blocked')"
              class="step-estimate"
              :title="estimateTitle(estimateOf(step)!)"
              :data-testid="`step-estimate-${step.id}`"
            >
              ~{{ formatDuration(estimateOf(step)!.ms) }}
            </span>
            <StateBadge :state="stepState(index)" />
            <button
              v-if="continuable.includes(step.id)"
              type="button"
              class="step-action-btn"
              title="Ask the provider to finish this step's partial output instead of starting it over"
              :aria-busy="acting"
              :disabled="acting"
              :data-testid="`step-continue-${step.id}`"
              @click="emit('continue', step.id)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M5 12h14" />
                <path d="m13 6 6 6-6 6" />
              </svg>
              <span>Continue</span>
            </button>
            <button
              v-if="canRetryStep(index)"
              type="button"
              class="step-action-btn"
              :title="stepState(index) === 'succeeded'
                ? 'Run this step again from scratch, then every step after it that needs it (their results are replaced)'
                : 'Run this step again from scratch, then the steps that need it. Other failed steps stay as they are.'"
              :aria-busy="acting"
              :disabled="acting"
              :data-testid="`step-retry-${step.id}`"
              @click="emit('retry', step.id)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M3 12a9 9 0 1 0 3-6.7" />
                <path d="M3 4v5h5" />
              </svg>
              <span>{{ stepState(index) === 'succeeded' ? 'Rerun from here' : 'Retry step' }}</span>
            </button>
          </div>
        </header>

        <div
          v-if="stepState(index) === 'running' && estimateOf(step)"
          :class="['estimate-track', { over: overEstimate(index, estimateOf(step)!) }]"
          role="progressbar"
          :aria-valuenow="Math.round(estimateProgress(index, estimateOf(step)!) * 100)"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-label="`${step.id}: estimated progress`"
          :title="overEstimate(index, estimateOf(step)!) ? 'Taking longer than usual' : estimateTitle(estimateOf(step)!)"
          :data-testid="`step-progress-${step.id}`"
        >
          <span class="estimate-fill" :style="{ width: `${estimateProgress(index, estimateOf(step)!) * 100}%` }"></span>
        </div>

        <div class="step-body">
          <section v-if="step.uses" class="workflow-steps">
            <button
              type="button"
              class="workflow-toggle"
              :aria-expanded="workflowOpen(index)"
              :data-testid="`workflow-toggle-${step.id}`"
              @click="toggleWorkflow(index)"
            >
              <svg :class="['chevron', { open: workflowOpen(index) }]" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m9 18 6-6-6-6" />
              </svg>
              {{ membersOf(index).length }} steps of {{ step.uses }}
            </button>
            <StepList
              v-if="workflowOpen(index)"
              class="nested"
              :steps="steps"
              :attempts="attempts"
              :now="now"
              :results-hidden="resultsHidden"
              :blocked="blocked"
              :continuable="continuable"
              :acting="acting"
              :github-repo="githubRepo"
              :pull-requests="pullRequests"
              :jira-project="jiraProject"
              :jira-issues="jiraIssues"
              :group="step.id"
              :estimates="estimates"
              :data-testid="`workflow-steps-${step.id}`"
              :retryable="retryable"
              :running="running"
              :stale="stale"
              :revisable="revisable"
              @continue="(id) => emit('continue', id)"
              @retry="(id) => emit('retry', id)"
              @revise="(id, message) => emit('revise', id, message)"
            />
          </section>
          <p
            v-if="attemptsByStep[index]!.length === 0 && !(step.uses && stepState(index) === 'running')"
            :class="['pending-note', { blocked: stepState(index) === 'blocked' }]"
            data-testid="step-pending"
          >
            {{ waitingNote(step, index) }}
          </p>

          <section
            v-for="(attempt, n) in attemptsByStep[index]"
            :key="n"
            class="attempt-block"
            :data-testid="`step-attempt-${n + 1}`"
          >
            <div v-if="attempt.instruction" class="revision-request" :data-testid="`step-instruction-${step.id}-${n + 1}`">
              <span class="revision-label">You asked</span>
              <p>{{ attempt.instruction }}</p>
            </div>
            <div class="attempt-bar">
              <div class="attempt-meta">
                <StateBadge :state="attempt.state" />
                <span v-if="attemptsByStep[index]!.length > 1" class="attempt-label">
                  Attempt {{ n + 1 }} of {{ attemptsByStep[index]!.length }}
                </span>
                <span v-if="attemptDurationMs(attempt) !== null" class="attempt-duration">
                  {{ formatDuration(attemptDurationMs(attempt)) }}
                </span>
                <span v-if="attempt.state === 'running'" class="running-note" aria-busy="true">
                  {{ attempt.output ? 'Writing…' : 'Running…' }}
                </span>
                <span
                  v-if="isPartial(attempt)"
                  class="partial-pill"
                  title="Kept from an attempt that stopped early. Later steps never use it."
                  :data-testid="`step-partial-${step.id}-${n + 1}`"
                >
                  Partial output
                </span>
              </div>

              <div class="attempt-actions">
                <button
                  v-if="attempt.output"
                  type="button"
                  :class="['step-action-btn', { active: !isResultHidden(`${index}-${n}`, attempt) }]"
                  :aria-expanded="!isResultHidden(`${index}-${n}`, attempt)"
                  :data-testid="`step-result-toggle-${step.id}-${n + 1}`"
                  @click="toggleResult(`${index}-${n}`, attempt)"
                >
                  <svg v-if="isResultHidden(`${index}-${n}`, attempt)" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z" />
                    <circle cx="12" cy="12" r="3" />
                  </svg>
                  <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M17.94 17.94A10.07 10.07 0 0 1 12 19c-6.5 0-10-7-10-7a18.45 18.45 0 0 1 5.06-5.94" />
                    <path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c6.5 0 10 7 10 7a18.5 18.5 0 0 1-2.16 3.19" />
                    <path d="m2 2 20 20" />
                  </svg>
                  <span>{{ isResultHidden(`${index}-${n}`, attempt) ? 'Show result' : 'Hide result' }}</span>
                </button>
                <button
                  v-if="attempt.logs && attempt.logs.length > 0"
                  type="button"
                  :class="['step-action-btn', { active: openLogs[`${index}-${n}`] }]"
                  :aria-expanded="Boolean(openLogs[`${index}-${n}`])"
                  :data-testid="`step-logs-toggle-${step.id}-${n + 1}`"
                  @click="toggleStepLogs(`${index}-${n}`)"
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <polyline points="4 17 10 11 4 5" />
                    <line x1="12" y1="19" x2="20" y2="19" />
                  </svg>
                  <span>{{ openLogs[`${index}-${n}`] ? 'Hide logs' : 'Logs' }} ({{ attempt.logs.length }})</span>
                </button>

                <button
                  v-if="attempt.output"
                  type="button"
                  class="step-action-btn"
                  :title="copiedKey === `${index}-${n}` ? 'Copied' : 'Copy output'"
                  @click="copyOutput(`${index}-${n}`, attempt.output)"
                >
                  <svg v-if="copiedKey === `${index}-${n}`" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M5 12.5l4.5 4.5L19 7.5" />
                  </svg>
                  <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <rect x="8" y="8" width="12" height="12" rx="2.5" />
                    <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
                  </svg>
                  <span>{{ copiedKey === `${index}-${n}` ? 'Copied' : 'Copy' }}</span>
                </button>
              </div>
            </div>

            <div
              v-if="openLogs[`${index}-${n}`] && attempt.logs && attempt.logs.length > 0"
              class="step-logs-box"
              :data-testid="`step-logs-${step.id}-${n + 1}`"
            >
              <div v-for="(entry, logIdx) in attempt.logs" :key="logIdx" :class="['step-log-line', entry.level]">
                <span class="step-log-time">{{ formatLogTime(entry.time) }}</span>
                <span class="step-log-msg">{{ entry.message }}</span>
              </div>
            </div>

            <template v-if="attempt.output">
              <template v-if="!isResultHidden(`${index}-${n}`, attempt)">
                <pre
                  v-if="attempt.state === 'running'"
                  :ref="(el) => setOutputEl(`${index}-${n}`, el)"
                  class="output-pre streaming"
                  data-testid="step-output"
                  @scroll="onOutputScroll(`${index}-${n}`, $event)"
                >{{ attempt.output }}</pre>
                <div
                  v-else
                  :ref="(el) => setOutputEl(`${index}-${n}`, el)"
                  :class="['output-rich', { partial: isPartial(attempt) }]"
                  data-testid="step-output"
                >
                  <RichMessage :content="attempt.output" />
                </div>
              </template>
              <button
                v-else
                type="button"
                class="result-collapsed"
                :data-testid="`step-result-collapsed-${step.id}-${n + 1}`"
                @click="toggleResult(`${index}-${n}`, attempt)"
              >
                <span class="result-collapsed-label">Result hidden</span>
                <span class="result-collapsed-meta">{{ lineCount(attempt.output) }} lines · {{ attempt.output.length.toLocaleString() }} chars</span>
                <span class="result-collapsed-cta">Show</span>
              </button>
            </template>
            <template v-for="delivery in [signalDeliveryOutcome(step, attempt)]" :key="`sig-${n}`">
              <p
                v-if="delivery && delivery.state !== 'unknown'"
                :role="delivery.state === 'failed' || delivery.state === 'unavailable' ? 'alert' : 'status'"
                :class="['signal-delivery-note', delivery.state]"
                :data-delivery-state="delivery.state"
                :data-testid="`step-signal-status-${step.id}`"
              >
                <strong>{{ delivery.label }}.</strong> {{ delivery.detail }}
                <span v-if="delivery.timestamp"> Timestamp: {{ formatDeliveryTime(delivery.timestamp) }}.</span>
              </p>
            </template>
            <pre v-if="attempt.error" class="error-pre" data-testid="step-error">{{ attempt.error }}</pre>
            <p
              v-if="attempt.deliveryUnknown"
              class="delivery-unknown"
              role="alert"
              data-delivery-state="unknown"
              :data-testid="`step-delivery-unknown-${step.id}`"
            >
              <strong>Delivery not confirmed:</strong> this Signal message may already have been sent. Check the group before retrying;
              a retry asks you to confirm and could send a duplicate message.
            </p>
          </section>

          <form
            v-if="canReviseStep(index)"
            class="revise-box"
            :data-testid="`step-revise-${step.id}`"
            @submit.prevent="sendRevision(step)"
          >
            <textarea
              v-model="drafts[step.id]"
              rows="2"
              :aria-label="`Ask ${shortId(step)} to change its output`"
              placeholder="Ask for changes to this output… (Enter to send, Shift+Enter for a new line)"
              :disabled="acting"
              @keydown="onDraftKey(step, $event)"
            ></textarea>
            <button
              type="submit"
              class="step-action-btn revise-send"
              title="The step revises its output, then every step that needs it runs again"
              :disabled="acting || !(drafts[step.id] ?? '').trim()"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m22 2-7 20-4-9-9-4Z" />
                <path d="M22 2 11 13" />
              </svg>
              <span>Revise</span>
            </button>
          </form>
        </div>
        </template>
      </article>
      </div>
      </div>
    </li>
  </ol>
</template>

<style scoped>
.partial-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.05rem 0.45rem;
  border-radius: 999px;
  border: 1px solid #e0a526;
  color: #b7841a;
  font-size: 0.72rem;
  font-weight: 500;
}
.output-pre.partial {
  border-left: 3px solid #e0a526;
}
/* A blinking caret after text that is still being written. */
.output-pre.streaming::after {
  content: '▍';
  margin-left: 1px;
  animation: caret-blink 1s steps(1) infinite;
  color: var(--app-muted);
}
@keyframes caret-blink {
  50% {
    opacity: 0;
  }
}
@media (prefers-reduced-motion: reduce) {
  .output-pre.streaming::after {
    animation: none;
  }
}
.step-timeline {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
}
.timeline-item {
  list-style: none;
  margin: 0;
  display: grid;
  grid-template-columns: 2rem minmax(0, 1fr);
  gap: 0.75rem;
}

.rail {
  display: flex;
  flex-direction: column;
  align-items: center;
}
.node-marker {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.75rem;
  height: 1.75rem;
  margin-top: 0.55rem;
  border-radius: 50%;
  border: 1.5px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 600;
  flex: none;
}
.node-marker svg {
  width: 0.9rem;
  height: 0.9rem;
}
.node-marker.succeeded {
  border-color: var(--app-success);
  background: var(--app-success-bg);
  color: var(--app-success);
}
.node-marker.failed {
  border-color: var(--app-danger);
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.node-marker.running {
  border-color: var(--app-info);
  background: var(--app-info-bg);
  color: var(--app-info);
}
.node-marker.interrupted,
.node-marker.paused {
  border-color: var(--app-warning);
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.rail-line {
  flex: 1;
  width: 2px;
  margin: 0.25rem 0;
  min-height: 1rem;
  background: var(--app-border);
}

.single-step,
.parallel-group {
  min-width: 0;
}
.parallel-group {
  margin: 0 0 1rem;
  padding: 0.6rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.75rem;
}
.parallel-label {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  margin: 0 0 0.5rem;
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
}
.parallel-label svg {
  width: 0.85rem;
  height: 0.85rem;
}
/* Agents in a group sit side by side and wrap on narrow screens. */
.parallel-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr));
  gap: 0.75rem;
  align-items: start;
}
.parallel-grid .step-card {
  margin: 0;
  min-width: 0;
}
.pending-note.blocked {
  color: var(--app-danger);
}
.node-marker.blocked {
  border-style: dashed;
  border-color: var(--app-danger);
  color: var(--app-danger);
}
.step-card {
  margin: 0 0 1rem;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
  box-shadow: none;
  overflow: hidden;
}
.step-card.running {
  border-color: color-mix(in srgb, var(--app-info) 45%, var(--app-border));
}
.step-card.failed {
  border-color: color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
}

.step-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin: 0;
  padding: 0.65rem 1rem;
  background: var(--app-sidebar-bg);
  border-bottom: 1px solid var(--app-border);
}
.step-head-left,
.step-head-right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
  min-width: 0;
}
.step-id {
  font-size: 0.9rem;
  font-weight: 600;
  color: var(--app-text);
}
.provider-pill,
.timeout-pill {
  padding: 0.1rem 0.45rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.72rem;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.step-duration {
  display: inline-flex;
  align-items: center;
  gap: 0.28rem;
  padding: 0.12rem 0.48rem;
  border-radius: 999px;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.72rem;
  font-variant-numeric: tabular-nums;
}
.step-duration.live {
  border-color: color-mix(in srgb, var(--app-info) 45%, var(--app-border));
  background: var(--app-info-bg);
  color: var(--app-info);
}
.estimate-of {
  opacity: 0.75;
}
.step-estimate {
  padding: 0.12rem 0.48rem;
  border-radius: 999px;
  border: 1px dashed var(--app-border);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.72rem;
  font-variant-numeric: tabular-nums;
}
.estimate-track {
  height: 3px;
  margin: 0 0 0.25rem;
  border-radius: 999px;
  background: var(--app-border);
  overflow: hidden;
}
.estimate-fill {
  display: block;
  height: 100%;
  background: var(--app-info);
  transition: width 0.25s linear;
}
.estimate-track.over .estimate-fill {
  background: var(--app-warning, #d97706);
}
.step-duration svg {
  width: 0.75rem;
  height: 0.75rem;
}

.workflow-steps {
  margin-bottom: 10px;
}

.workflow-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  padding: 4px 8px;
  border: 1px solid var(--app-border);
  border-radius: 6px;
  background: transparent;
  color: var(--app-text);
  font-size: 13px;
  width: auto;
  cursor: pointer;
}

.workflow-toggle .chevron {
  width: 14px;
  height: 14px;
  transition: transform 0.15s;
}

.workflow-toggle .chevron.open {
  transform: rotate(90deg);
}

.nested {
  margin-top: 10px;
  padding-left: 4px;
}

.step-body {
  padding: 0.85rem 1rem;
}
.pending-note {
  margin: 0;
  font-size: 0.84rem;
  color: var(--app-muted);
}

.attempt-block {
  margin: 0;
}
.attempt-block + .attempt-block {
  margin-top: 0.9rem;
  padding-top: 0.9rem;
  border-top: 1px dashed var(--app-border);
}
.attempt-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 0.55rem;
}
.attempt-meta,
.attempt-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
}
.attempt-label,
.running-note,
.attempt-duration {
  font-size: 0.76rem;
  color: var(--app-muted);
}
.attempt-duration {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-variant-numeric: tabular-nums;
}

.step-action-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  width: auto;
  margin: 0;
  padding: 0.22rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 0.375rem;
  background: var(--app-bg);
  color: var(--app-muted);
  font-size: 0.74rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}
.step-action-btn:hover {
  background: var(--app-surface);
  color: var(--app-text);
}
.step-action-btn.active {
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
}
.step-action-btn svg {
  width: 0.82rem;
  height: 0.82rem;
}

.step-logs-box {
  margin-bottom: 0.6rem;
  padding: 0.65rem 0.8rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-border);
  background: var(--app-code-bg);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  line-height: 1.55;
  max-height: 12rem;
  overflow-y: auto;
}
.step-log-line {
  display: flex;
  align-items: baseline;
  gap: 0.5rem;
  color: var(--app-text);
}
.step-log-line.warn {
  color: var(--app-warning);
}
.step-log-line.error {
  color: var(--app-danger);
}
.step-log-time {
  color: var(--app-muted);
  flex: none;
  font-variant-numeric: tabular-nums;
}
.step-log-msg {
  overflow-wrap: anywhere;
}

.output-pre,
.output-rich {
  margin: 0;
  padding: 0.85rem 1rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-border);
  background: var(--app-code-bg);
  color: var(--app-text);
  font-family: inherit;
  font-size: 0.875rem;
  line-height: 1.65;
  max-height: 32rem;
  overflow-y: auto;
}
.output-rich {
  background: var(--app-bg);
  padding: 1rem 1.15rem;
}
.output-rich.partial {
  border-style: dashed;
  border-color: color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
}
.result-collapsed {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  width: 100%;
  margin: 0;
  padding: 0.6rem 0.85rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.8rem;
  text-align: left;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.result-collapsed:hover {
  background: var(--app-surface);
  border-color: color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
}
.result-collapsed-label {
  font-weight: 500;
  color: var(--app-text);
}
.result-collapsed-meta {
  flex: 1;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.74rem;
}
.result-collapsed-cta {
  color: var(--app-accent);
  font-weight: 500;
}
.revision-request {
  margin: 0 0 0.6rem auto;
  max-width: 85%;
  width: fit-content;
  padding: 0.5rem 0.75rem;
  border-radius: 0.6rem 0.6rem 0.15rem 0.6rem;
  background: var(--app-accent-bg);
  color: var(--app-text);
  font-size: 0.84rem;
}
.revision-request p {
  margin: 0.15rem 0 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.revision-label {
  color: var(--app-muted);
  font-size: 0.7rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
}
.revise-box {
  display: flex;
  align-items: flex-end;
  gap: 0.5rem;
  margin-top: 0.9rem;
  padding-top: 0.9rem;
  border-top: 1px dashed var(--app-border);
}
.revise-box textarea {
  flex: 1;
  min-width: 0;
  min-height: 2.6rem;
  margin: 0;
  padding: 0.5rem 0.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font: inherit;
  font-size: 0.85rem;
  resize: vertical;
}
.revise-box textarea:focus {
  outline: 2px solid color-mix(in srgb, var(--app-accent) 45%, transparent);
  border-color: var(--app-accent);
}
.revise-send:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.signal-delivery-note {
  margin: 0.5rem 0 0;
  padding: 0.55rem 0.85rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-border);
  font-size: 0.8rem;
  line-height: 1.5;
}
.signal-delivery-note.preview {
  border-color: color-mix(in srgb, var(--app-info) 40%, var(--app-border));
  background: var(--app-info-bg);
  color: var(--app-info);
}
.signal-delivery-note.accepted {
  border-color: color-mix(in srgb, var(--app-success) 40%, var(--app-border));
  background: var(--app-success-bg);
  color: var(--app-success);
}
.signal-delivery-note.failed,
.signal-delivery-note.unavailable {
  border-color: color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  border-left: 3px solid var(--app-danger);
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.delivery-unknown {
  margin: 0.5rem 0 0;
  padding: 0.6rem 0.95rem;
  border-radius: 0.5rem;
  border: 1px solid color-mix(in srgb, var(--app-warning) 50%, var(--app-border));
  border-left: 3px solid var(--app-warning);
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 0.82rem;
  line-height: 1.5;
}
.error-pre {
  margin: 0.5rem 0 0;
  padding: 0.75rem 0.95rem;
  border-radius: 0.5rem;
  border: 1px solid color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  border-left: 3px solid var(--app-danger);
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.82rem;
  line-height: 1.5;
}

.spin {
  animation: spin 1s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 600px) {
  .timeline-item {
    grid-template-columns: 1fr;
  }
  .rail {
    display: none;
  }
}
</style>
