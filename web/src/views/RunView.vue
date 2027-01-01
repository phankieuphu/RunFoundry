<script setup lang="ts">
import { refreshRuns } from '@/stores/runs'
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  api,
  errorMessage,
  isSignalResendConflict,
  isSignalStep,
  signalActionLabel,
  signalDeliveryOutcome,
  signalResendRisk,
  type Attempt,
  type Run,
  type RunState,
  type StepEstimate,
} from '@/api/client'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import PipelineGraph from '@/components/PipelineGraph.vue'
import ProviderIcon from '@/components/ProviderIcon.vue'
import RichMessage from '@/components/RichMessage.vue'
import RuntimeAccessBanner from '@/components/RuntimeAccessBanner.vue'
import StateBadge from '@/components/StateBadge.vue'
import StepList from '@/components/StepList.vue'
import SuperviseRunButton from '@/components/SuperviseRunButton.vue'
import SupervisionStatus from '@/components/SupervisionStatus.vue'
import ExecutionControls from '@/components/supervision/ExecutionControls.vue'
import InterventionPanel from '@/components/supervision/InterventionPanel.vue'
import SupervisorTimeline from '@/components/supervision/SupervisorTimeline.vue'
import { useAuth } from '@/composables/useAuth'
import { useModelPreferences } from '@/composables/useModelPreferences'
import { usePermissions } from '@/composables/usePermissions'
import { useSupervision } from '@/composables/useSupervision'

const props = defineProps<{ id: string }>()

const { findModelLabel } = useModelPreferences()
const { permissionRevision } = useAuth()
const {
  isMultiUser,
  canStartRuns,
  canStopSupervision,
  canResumeSupervision,
  canRetrySupervision,
  canContinueSupervision,
  canEditSupervisionPolicy,
} = usePermissions()
const {
  applySupervision,
  getExecutionState,
  getDecisionsState,
  handleSupervisionEvent,
  loadDecisions,
  loadExecution,
  loadSupervision,
  setConnectionState,
} = useSupervision()

// Live updates come from the run's event stream. Polling is only the fallback
// when the stream cannot be opened.
const POLL_MS = 1000

const run = ref<Run | null>(null)
const loadError = ref('')
const actionError = ref('')
const acting = ref(false)
const briefCopied = ref(false)
const logsOpen = ref(false)
const resultsHidden = ref(true)
const logsCopied = ref(false)
const logsBodyEl = ref<HTMLElement>()
const now = ref(Date.now())

let timer: ReturnType<typeof setTimeout> | undefined
let stopWatching: (() => void) | undefined
let supervisionAbort: AbortController | null = null
let clockTimer: ReturnType<typeof setInterval> | undefined
let copyTimer: ReturnType<typeof setTimeout> | undefined
let logsCopyTimer: ReturnType<typeof setTimeout> | undefined

const canCancel = computed(
  () => run.value?.state === 'running' && (!isMultiUser.value || canStopSupervision.value),
)
const canResume = computed(
  () => run.value?.state === 'paused' && (!isMultiUser.value || canResumeSupervision.value),
)
// Run-level Retry and Continue; a paused run offers Resume instead.
const canRetryRun = computed(
  () =>
    (run.value?.state === 'failed' || run.value?.state === 'interrupted') &&
    (!isMultiUser.value || canRetrySupervision.value),
)
// Retry step works on any run that can be picked up again.
const canRetry = computed(
  () => (canRetryRun.value || canResume.value) && (!isMultiUser.value || canRetrySupervision.value),
)
// A finished or stopped run lets succeeded agent steps be revised by chat.
const canRevise = computed(
  () =>
    (run.value?.state === 'succeeded' || canRetry.value) &&
    (!isMultiUser.value || canRetrySupervision.value),
)
// Continue needs a stopped step with partial output; the server lists them.
const canContinue = computed(
  () =>
    canRetryRun.value &&
    (run.value?.continuable.length ?? 0) > 0 &&
    (!isMultiUser.value || canContinueSupervision.value),
)
const canStartNewRun = computed(() => !isMultiUser.value || canStartRuns.value)

// Steps whose latest attempt failed; parallel agents can fail together.
const failedSteps = computed(() => {
  if (!run.value) return 0
  const latest = new Map<number, string>()
  for (const attempt of run.value.attempts) latest.set(attempt.step, attempt.state)
  return [...latest.values()].filter((state) => state === 'failed').length
})

const completedSteps = computed(() => {
  if (!run.value) return 0
  let done = 0
  for (let i = 0; i < run.value.steps.length; i++) {
    const attempts = run.value.attempts.filter((a) => a.step === i)
    if (attempts.some((a) => a.state === 'succeeded')) done++
  }
  return done
})

const progressPct = computed(() => {
  if (!run.value || run.value.steps.length === 0) return 0
  return Math.round((completedSteps.value / run.value.steps.length) * 100)
})

const hasResults = computed(() => run.value?.attempts.some((a) => Boolean(a.output)) ?? false)
const hasSignalSteps = computed(() => run.value?.steps.some(isSignalStep) ?? false)
const executionStore = computed(() => getExecutionState(props.id))
const decisionsStore = computed(() => getDecisionsState(props.id))
const hasSupervisedExecution = computed(() => Boolean(executionStore.value.execution))
const showSupervisorTimeline = computed(
  () => hasSupervisedExecution.value || decisionsStore.value.items.length > 0,
)
let executionLoadedForRun = ''

function syncExecutionIfSupervised(currentRun: Run | null) {
  if (!currentRun) return
  if (executionLoadedForRun === currentRun.id) return
  if (currentRun.supervision && currentRun.supervision.status !== 'inactive') {
    executionLoadedForRun = currentRun.id
    void loadExecution(currentRun.id, supervisionAbort?.signal)
    void loadDecisions(currentRun.id, { reset: true }, supervisionAbort?.signal)
  }
}

function onSupervisionUpdated() {
  if (!run.value) return
  executionLoadedForRun = run.value.id
  void loadExecution(run.value.id, supervisionAbort?.signal)
  void loadDecisions(run.value.id, { reset: true }, supervisionAbort?.signal)
}
const effectiveModelEntries = computed(() => {
  const map = run.value?.effectiveModels
  if (!map) return []
  return Object.entries(map).filter(([, model]) => Boolean(model))
})

function effectiveStepModel(step: Run['steps'][number]): string {
  return run.value?.effectiveModels?.[step.id] || step.model || ''
}

interface FlattenedLog {
  time: string
  level: string
  stepId: string
  message: string
}

const allLogs = computed<FlattenedLog[]>(() => {
  if (!run.value) return []
  const items: FlattenedLog[] = []
  for (const attempt of run.value.attempts) {
    const stepId = run.value.steps[attempt.step]?.id ?? `step-${attempt.step + 1}`
    if (attempt.logs && attempt.logs.length > 0) {
      for (const entry of attempt.logs) {
        items.push({
          time: entry.time,
          level: entry.level,
          stepId,
          message: entry.message,
        })
      }
    } else if (attempt.state !== 'running') {
      items.push({
        time: attempt.finishedAt ?? attempt.startedAt ?? run.value.created,
        level: attempt.state === 'failed' ? 'error' : 'info',
        stepId,
        message: attempt.error ? `Step ${attempt.state}: ${attempt.error}` : `Step ${attempt.state}`,
      })
    }
  }
  // Parallel steps log at the same time; keep the combined log in time order.
  return items
    .map((item, order) => ({ item, order, time: new Date(item.time).getTime() || 0 }))
    .sort((a, b) => a.time - b.time || a.order - b.order)
    .map(({ item }) => item)
})

// Estimated step durations from earlier runs of the same workflow, keyed by
// step ID. Loaded once per workflow; an error just hides the estimates.
const estimates = ref<Record<string, StepEstimate>>({})
let estimatesFor = ''
watch(
  () => run.value?.workflow,
  async (workflow) => {
    if (!workflow || workflow === estimatesFor) return
    estimatesFor = workflow
    try {
      estimates.value = (await api.estimates(workflow)).steps
    } catch {
      estimates.value = {}
    }
  },
)

// Estimated time left: the longest chain of unfinished steps through their
// needs, each counting its estimate minus the time it has already run.
// Steps without an estimate count as zero, so `partial` marks a lower bound.
const remaining = computed<{ ms: number; partial: boolean } | null>(() => {
  const current = run.value
  if (!current || current.state !== 'running' || Object.keys(estimates.value).length === 0) return null
  const latest = new Map<number, Attempt>()
  for (const attempt of current.attempts) latest.set(attempt.step, attempt)
  const finish = new Map<string, number>()
  let longest = 0
  let partial = false
  for (const [index, step] of current.steps.entries()) {
    const attempt = latest.get(index)
    const start = Math.max(0, ...step.needs.map((id) => finish.get(id) ?? 0))
    let left = 0
    if (attempt?.state !== 'succeeded' && !step.uses) {
      const estimate = estimates.value[step.id]
      if (!estimate) {
        partial = true
      } else if (attempt?.state === 'running' && attempt.startedAt) {
        left = Math.max(0, estimate.ms - (now.value - new Date(attempt.startedAt).getTime()))
      } else {
        left = estimate.ms
      }
    }
    finish.set(step.id, start + left)
    longest = Math.max(longest, start + left)
  }
  return { ms: longest, partial }
})

// Busy time: the union of attempt intervals, so parallel attempts count once
// and the pause before a retry does not count.
const totalDurationMs = computed<number | null>(() => {
  if (!run.value) return null
  const attempts = run.value.attempts
  if (attempts.length > 0) {
    const intervals: [number, number][] = []
    for (const attempt of attempts) {
      if (!attempt.startedAt) continue
      const start = new Date(attempt.startedAt).getTime()
      const end =
        attempt.durationMs !== undefined
          ? start + attempt.durationMs
          : attempt.finishedAt
            ? new Date(attempt.finishedAt).getTime()
            : now.value
      if (!Number.isNaN(start) && !Number.isNaN(end)) intervals.push([start, Math.max(start, end)])
    }
    if (intervals.length > 0) {
      intervals.sort((a, b) => a[0] - b[0])
      let total = 0
      let [from, to] = intervals[0]!
      for (const [start, end] of intervals.slice(1)) {
        if (start > to) {
          total += to - from
          from = start
        }
        to = Math.max(to, end)
      }
      return total + (to - from)
    }
  }
  if (run.value.state === 'running') {
    const created = new Date(run.value.created).getTime()
    if (!Number.isNaN(created)) return Math.max(0, now.value - created)
  }
  return null
})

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

function shortId(id: string): string {
  return id.length > 12 ? id.slice(0, 12) : id
}

function formatCreated(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

function syncClock() {
  if (run.value?.state === 'running') {
    if (!clockTimer) {
      now.value = Date.now()
      clockTimer = setInterval(() => {
        now.value = Date.now()
      }, 250)
    }
  } else if (clockTimer) {
    clearInterval(clockTimer)
    clockTimer = undefined
  }
}

async function copyBrief() {
  if (!run.value?.brief) return
  try {
    await navigator.clipboard.writeText(run.value.brief)
    briefCopied.value = true
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => (briefCopied.value = false), 1500)
  } catch {
    // Ignore clipboard permission errors.
  }
}

async function copyLogs() {
  if (allLogs.value.length === 0) return
  const text = allLogs.value
    .map((entry) => `[${formatLogTime(entry.time)}] [${entry.level.toUpperCase()}] [${entry.stepId}] ${entry.message}`)
    .join('\n')
  try {
    await navigator.clipboard.writeText(text)
    logsCopied.value = true
    clearTimeout(logsCopyTimer)
    logsCopyTimer = setTimeout(() => (logsCopied.value = false), 1500)
  } catch {
    // Ignore clipboard errors.
  }
}

function startWatching() {
  stopWatching?.()
  if (supervisionAbort) {
    supervisionAbort.abort()
    supervisionAbort = null
  }
  const runId = props.id
  supervisionAbort = new AbortController()
  setConnectionState(runId, 'connected')
  stopWatching = api.watchRun(runId, {
    snapshot(value) {
      // The AI-written title arrives shortly after the run starts.
      if (run.value && run.value.title !== value.title) refreshRuns()
      run.value = value
      loadError.value = ''
      if (value.supervision) applySupervision(value.supervision)
      syncExecutionIfSupervised(value)
      syncClock()
    },
    text(text, index) {
      // Parallel steps stream at once: the event names its attempt.
      const attempts = run.value?.attempts ?? []
      const attempt = index === undefined ? attempts[attempts.length - 1] : attempts[index]
      if (attempt?.state === 'running') attempt.output += text
    },
    supervision(value) {
      applySupervision(value)
    },
    supervisionEvent(type, envelope) {
      handleSupervisionEvent(type, envelope)
    },
    disconnected() {
      setConnectionState(runId, 'reconnecting')
    },
    reconnect() {
      setConnectionState(runId, 'connected')
      void reconcileAfterReconnect(runId)
    },
    failed() {
      setConnectionState(runId, 'disconnected')
      stopWatching = undefined
      load()
    },
  })
}

async function reconcileAfterReconnect(runId: string) {
  if (props.id !== runId) return
  try {
    const fresh = await api.run(runId)
    if (props.id !== runId) return
    run.value = fresh
    loadError.value = ''
    if (fresh.supervision) applySupervision(fresh.supervision, { force: true })
    syncClock()
  } catch (e) {
    if (props.id === runId) loadError.value = errorMessage(e)
  }
  if (props.id === runId) {
    void loadSupervision(runId, supervisionAbort?.signal)
    if (executionStore.value.execution) {
      void loadExecution(runId, supervisionAbort?.signal)
      void loadDecisions(runId, { reset: true }, supervisionAbort?.signal)
    }
  }
}

// Fallback: poll while the run is active.
async function load() {
  clearTimeout(timer)
  try {
    const fresh = await api.run(props.id)
    run.value = fresh
    loadError.value = ''
    if (fresh.supervision) applySupervision(fresh.supervision, { force: true })
    if (executionStore.value.execution) {
      void loadExecution(props.id, supervisionAbort?.signal)
      void loadDecisions(props.id, { reset: true }, supervisionAbort?.signal)
    }
  } catch (e) {
    loadError.value = errorMessage(e)
  }
  syncClock()
  const activeExecution =
    executionStore.value.execution &&
    !['completed', 'stopped', 'failed'].includes(executionStore.value.execution.status)
  if (!run.value || run.value.state === 'running' || activeExecution) {
    timer = setTimeout(load, POLL_MS)
  }
}

function formatDeliveryTime(ms: number): string {
  try {
    return new Date(ms).toLocaleString()
  } catch {
    return String(ms)
  }
}

const resendDialogStep = ref<string | null>(null)
const resendDialogRisk = ref<'sent' | 'unknown'>('sent')
const resendDialogNotice = ref('')
const resendDialogError = ref('')

const resendDialogMessage = computed(() => {
  if (resendDialogNotice.value) return resendDialogNotice.value
  const step = resendDialogStep.value
  if (!step) return ''
  if (resendDialogRisk.value === 'unknown') {
    return `Signal step "${step}" may already have been delivered (delivery could not be confirmed). Retrying could send a duplicate message. Check the group before confirming.`
  }
  return `Signal step "${step}" was already sent. Retrying could send a duplicate message. Check the group before confirming.`
})

function openSignalResendDialog(stepId: string, risk: 'sent' | 'unknown', notice = '') {
  resendDialogStep.value = stepId
  resendDialogRisk.value = risk
  resendDialogNotice.value = notice
  resendDialogError.value = ''
}

function cancelSignalResend() {
  if (acting.value) return
  resendDialogStep.value = null
  resendDialogNotice.value = ''
  resendDialogError.value = ''
}

async function confirmSignalResend() {
  const stepId = resendDialogStep.value
  if (!stepId || acting.value) return
  acting.value = true
  resendDialogError.value = ''
  actionError.value = ''
  try {
    await api.retryRun(props.id, stepId, true)
    resendDialogStep.value = null
    resendDialogNotice.value = ''
    resendDialogError.value = ''
  } catch (e) {
    resendDialogError.value = errorMessage(e)
  } finally {
    acting.value = false
  }
  if (!stopWatching && resendDialogStep.value === null) await load()
}

/**
 * Retry one step. A Signal step that sent, or may have sent, its message in
 * a run allowed to send live asks first via an accessible confirmation dialog:
 * the server refuses a resend that is not confirmed with HTTP 409.
 */
async function retryStep(stepId: string) {
  if (acting.value) return
  const risk = run.value?.signalAllowWrites ? signalResendRisk(run.value, stepId) : null
  if (risk) {
    openSignalResendDialog(stepId, risk)
    return
  }
  acting.value = true
  actionError.value = ''
  let needsConfirm = false
  try {
    await api.retryRun(props.id, stepId)
  } catch (e) {
    const stepIndex = run.value?.steps.findIndex((s) => s.id === stepId) ?? -1
    const step = stepIndex >= 0 ? run.value?.steps[stepIndex] : undefined
    if (isSignalResendConflict(e, step)) {
      needsConfirm = true
      const latest = stepIndex >= 0 ? latestAttemptFor(stepIndex) : undefined
      openSignalResendDialog(stepId, latest?.deliveryUnknown ? 'unknown' : 'sent', errorMessage(e))
    } else {
      actionError.value = errorMessage(e)
    }
  } finally {
    acting.value = false
  }
  if (!needsConfirm && !stopWatching) await load()
}

// Fix steps the supervisor added; the user may save them into the workflow
// once the run stops.
const runFixes = computed(() => run.value?.fixes ?? [])
const unsavedFixes = computed(() => runFixes.value.filter((fix) => !fix.promoted))
const fixNotice = ref('')
async function saveFixes() {
  fixNotice.value = ''
  await act(async (id) => {
    const result = await api.promoteRunFixes(id)
    const parts: string[] = []
    if (result.promoted.length) parts.push(`Saved ${result.promoted.join(', ')} into workflow ${result.workflow}.`)
    for (const skip of result.skipped) parts.push(`Not saved: ${skip.step} (${skip.reason}).`)
    fixNotice.value = parts.join(' ')
  })
}

async function act(action: (id: string) => Promise<void>) {
  if (acting.value) return
  acting.value = true
  actionError.value = ''
  try {
    await action(props.id)
  } catch (e) {
    actionError.value = errorMessage(e)
  } finally {
    acting.value = false
  }
  // The stream sends the new state; refresh directly only without it.
  if (!stopWatching) await load()
}

watch(
  () => [logsOpen.value, allLogs.value.length],
  async ([open]) => {
    if (open) {
      await nextTick()
      if (logsBodyEl.value) {
        logsBodyEl.value.scrollTop = logsBodyEl.value.scrollHeight
      }
    }
  },
)

const viewMode = ref<'split' | 'timeline'>('split')
const userPickedStep = ref(false)
const pickedStepIndex = ref<number | null>(null)
const inspectorTab = ref<'output' | 'logs'>('output')
const inspectorCopied = ref(false)
let inspectorCopyTimer: ReturnType<typeof setTimeout> | undefined

type InspectorStepState = RunState | 'pending' | 'blocked'

function latestAttemptFor(stepIndex: number): Attempt | undefined {
  if (!run.value) return undefined
  let latest: Attempt | undefined
  for (const a of run.value.attempts) {
    if (a.step === stepIndex) latest = a
  }
  return latest
}

function stepStateFor(stepIndex: number): InspectorStepState {
  if (!run.value) return 'pending'
  const step = run.value.steps[stepIndex]
  if (!step) return 'pending'
  if (run.value.stale?.includes(step.id)) return 'pending'
  const latest = latestAttemptFor(stepIndex)
  if (latest) return latest.state
  if (run.value.blocked.includes(step.id)) return 'blocked'
  return 'pending'
}

function retryingAutomaticallyFor(stepIndex: number): boolean {
  const latest = latestAttemptFor(stepIndex)
  return Boolean(latest?.logs?.some((log) => log.message.startsWith('Retrying automatically')))
}

function stepDurationMs(stepIndex: number): number | null {
  const latest = latestAttemptFor(stepIndex)
  if (!latest) return null
  if (latest.durationMs !== undefined) return latest.durationMs
  if (latest.startedAt) {
    const start = new Date(latest.startedAt).getTime()
    const end = latest.finishedAt ? new Date(latest.finishedAt).getTime() : now.value
    if (!Number.isNaN(start) && !Number.isNaN(end)) return Math.max(0, end - start)
  }
  return null
}

// Auto-follow the currently running step (or last attempted step when finished) until the user clicks a step.
const activeStepIndex = computed<number>(() => {
  if (!run.value || run.value.steps.length === 0) return 0
  if (userPickedStep.value && pickedStepIndex.value !== null && pickedStepIndex.value < run.value.steps.length) {
    return pickedStepIndex.value
  }
  for (let i = run.value.steps.length - 1; i >= 0; i--) {
    if (stepStateFor(i) === 'running') return i
  }
  for (let i = run.value.steps.length - 1; i >= 0; i--) {
    if (latestAttemptFor(i)) return i
  }
  return 0
})

const selectedStep = computed(() => run.value?.steps[activeStepIndex.value] ?? null)
const selectedAttempt = computed(() => latestAttemptFor(activeStepIndex.value) ?? null)
const selectedStepState = computed<InspectorStepState>(() => stepStateFor(activeStepIndex.value))
const selectedSignalDelivery = computed(() =>
  selectedStep.value ? signalDeliveryOutcome(selectedStep.value, selectedAttempt.value ?? undefined) : null,
)
const selectedStepCanContinue = computed(
  () => !!selectedStep.value && canRetry.value && (run.value?.continuable.includes(selectedStep.value.id) ?? false),
)
const selectedStepCanRetry = computed(() => {
  const step = selectedStep.value
  if (!run.value || !step || step.uses) return false
  const state = selectedStepState.value
  if (canCancel.value) {
    if (state !== 'failed' || retryingAutomaticallyFor(activeStepIndex.value)) return false
  } else if (canRetry.value) {
    if (state !== 'failed' && state !== 'canceled' && state !== 'interrupted' && state !== 'paused' && state !== 'succeeded') {
      return false
    }
  } else {
    return false
  }
  return step.needs.every((id) => {
    const need = run.value!.steps.findIndex((candidate) => candidate.id === id)
    return need >= 0 && stepStateFor(need) === 'succeeded'
  })
})

function selectStep(index: number) {
  pickedStepIndex.value = index
  userPickedStep.value = true
  inspectorTab.value = 'output'
}

async function copySelectedOutput() {
  const output = selectedAttempt.value?.output
  if (!output) return
  try {
    await navigator.clipboard.writeText(output)
    inspectorCopied.value = true
    clearTimeout(inspectorCopyTimer)
    inspectorCopyTimer = setTimeout(() => (inspectorCopied.value = false), 1500)
  } catch {
    // Ignore clipboard errors.
  }
}

watch(
  () => props.id,
  () => {
    run.value = null
    executionLoadedForRun = ''
    logsOpen.value = false
    userPickedStep.value = false
    pickedStepIndex.value = null
    inspectorTab.value = 'output'
    resendDialogStep.value = null
    resendDialogNotice.value = ''
    resendDialogError.value = ''
    clearTimeout(timer)
    startWatching()
  },
  { immediate: true },
)

// Refetch caller-specific supervision & execution controls whenever role or
// permissions change, even if the execution revision itself has not changed.
watch(permissionRevision, (next, prev) => {
  if (next === prev || !props.id) return
  void loadSupervision(props.id, supervisionAbort?.signal)
  if (executionStore.value.execution || run.value?.supervision?.status !== 'inactive') {
    void loadExecution(props.id, supervisionAbort?.signal)
  }
})

onBeforeUnmount(() => {
  stopWatching?.()
  if (supervisionAbort) {
    supervisionAbort.abort()
    supervisionAbort = null
  }
  clearTimeout(timer)
  if (clockTimer) clearInterval(clockTimer)
  clearTimeout(copyTimer)
  clearTimeout(logsCopyTimer)
  clearTimeout(inspectorCopyTimer)
})
</script>

<template>
  <Teleport defer to="#topbar-title">
    <div v-if="run" class="topbar-slot">
      <RouterLink to="/workflows" class="topbar-crumb">Workflows</RouterLink>
      <span class="topbar-sep" aria-hidden="true">/</span>
      <span class="topbar-heading" :title="`Run of ${run.workflow}`">{{ run.title || run.workflow }}</span>
      <StateBadge :state="run.state" />
    </div>
  </Teleport>

  <div class="page run-page" data-testid="run-page">
    <nav class="breadcrumb" aria-label="breadcrumb">
      <RouterLink to="/workflows" class="back-link">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="m15 18-6-6 6-6" />
        </svg>
        Workflows and run history
      </RouterLink>
    </nav>

    <div v-if="!run && loadError" role="alert" class="alert-box" data-testid="run-load-error">
      Could not load run: {{ loadError }}
    </div>
    <p v-else-if="!run" aria-busy="true" aria-live="polite" class="muted loading-note" data-testid="run-loading">Loading run…</p>

    <template v-else>
      <RuntimeAccessBanner class="banner-row" />

      <header class="run-header-card">
        <div class="run-header-top">
          <div class="run-title-block">
            <div class="run-title-row">
              <span class="run-logo" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
                  <rect x="3" y="3" width="7" height="7" rx="1.5" />
                  <rect x="14" y="14" width="7" height="7" rx="1.5" />
                  <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
                </svg>
              </span>
              <h1 data-testid="run-title">{{ run.workflow }}</h1>
              <span class="run-id-tag" :title="run.id">#{{ shortId(run.id) }}</span>
            </div>
            <div class="run-meta-row">
              <span class="run-status-wrap" data-testid="run-status">
                <StateBadge :state="run.state" />
              </span>
              <span class="meta-dot" aria-hidden="true">·</span>
              <time class="meta-text" :datetime="run.created">Started {{ formatCreated(run.created) }}</time>
              <span class="meta-dot" aria-hidden="true">·</span>
              <span class="meta-text">{{ completedSteps }} of {{ run.steps.length }} steps completed</span>
              <template v-if="run.workspace">
                <span class="meta-dot" aria-hidden="true">·</span>
                <span class="meta-text workspace-meta" :title="`Agents work in ${run.workspace}`" data-testid="run-workspace">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
                  </svg>
                  <code>{{ run.workspace }}</code>
                </span>
              </template>
              <template v-if="run.githubRepo">
                <span class="meta-dot" aria-hidden="true">·</span>
                <a
                  class="meta-text workspace-meta"
                  :href="`https://github.com/${run.githubRepo}`"
                  target="_blank"
                  rel="noopener noreferrer"
                  data-testid="run-github-repo"
                >
                  <ProviderIcon provider="github" size="sm" />
                  <code>{{ run.githubRepo }}</code>
                </a>
              </template>
              <template v-if="run.jiraProject">
                <span class="meta-dot" aria-hidden="true">·</span>
                <span class="meta-text workspace-meta" title="Jira project for created issues" data-testid="run-jira-project">
                  <ProviderIcon provider="jira" size="sm" />
                  <code>{{ run.jiraProject }}</code>
                </span>
              </template>
              <template v-if="hasSignalSteps">
                <span class="meta-dot" aria-hidden="true">·</span>
                <span
                  class="meta-text workspace-meta"
                  :title="run.signalAllowWrites
                    ? 'Live Signal notifications were authorized for this run (subject to server live mode)'
                    : 'Signal steps run as previews and send no messages'"
                  data-testid="run-signal-mode"
                >
                  <ProviderIcon provider="signal" size="sm" />
                  <span>Signal · {{ run.signalAllowWrites ? 'live writes authorized' : 'preview only' }}</span>
                </span>
              </template>
              <template v-if="run.selectedModelId">
                <span class="meta-dot" aria-hidden="true">·</span>
                <span class="meta-text workspace-meta" title="Selected model for this run" data-testid="run-selected-model">
                  <span>Model: <code>{{ findModelLabel(run.selectedModelId) || run.selectedModelId }}</code></span>
                </span>
              </template>
              <template v-if="effectiveModelEntries.length">
                <span class="meta-dot" aria-hidden="true">·</span>
                <span
                  class="meta-text"
                  :title="effectiveModelEntries.map(([s, m]) => `${s}: ${m}`).join(', ')"
                  data-testid="run-effective-models"
                >
                  {{ effectiveModelEntries.map(([s, m]) => `${s} → ${m}`).join(' · ') }}
                </span>
              </template>
              <template v-if="totalDurationMs !== null">
                <span class="meta-dot" aria-hidden="true">·</span>
                <span :class="['duration-pill', { live: run.state === 'running' }]" data-testid="run-duration">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <circle cx="12" cy="12" r="9" />
                    <path d="M12 7v5l3 2" />
                  </svg>
                  {{ formatDuration(totalDurationMs) }}
                </span>
              </template>
              <template v-if="remaining">
                <span class="meta-dot" aria-hidden="true">·</span>
                <span
                  class="eta-pill"
                  data-testid="run-remaining"
                  :title="remaining.partial
                    ? 'Estimated from earlier runs; some steps have no history yet, so it may take longer'
                    : 'Estimated from earlier runs of this workflow'"
                >
                  {{ remaining.ms < 1000 ? 'almost done' : `${remaining.partial ? '≥ ' : '~'}${formatDuration(remaining.ms)} left` }}
                </span>
              </template>
            </div>
          </div>

          <div class="actions">
            <SuperviseRunButton
              :run-id="run.id"
              :supervision="run.supervision"
              :auto-load="Boolean(run.supervision) ? false : true"
              @updated="onSupervisionUpdated"
            />
            <button
              v-if="canCancel"
              type="button"
              class="btn-secondary"
              data-testid="run-pause"
              title="Stop the running steps and keep their work and sessions, to resume later"
              :aria-busy="acting"
              :disabled="acting"
              @click="act(api.pauseRun)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M9 5v14" />
                <path d="M15 5v14" />
              </svg>
              Pause
            </button>
            <button
              v-if="canResume"
              type="button"
              class="btn-primary"
              data-testid="run-resume"
              title="Resume the paused steps' sessions and run the rest"
              :aria-busy="acting"
              :disabled="acting"
              @click="act(api.resumeRun)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M7 4v16l13-8z" />
              </svg>
              Resume
            </button>
            <button
              v-if="canCancel"
              type="button"
              class="btn-danger-outline"
              data-testid="run-cancel"
              :aria-busy="acting"
              :disabled="acting"
              @click="act(api.cancelRun)"
            >
              Cancel run
            </button>
            <button
              v-if="canRetryRun"
              type="button"
              class="btn-primary"
              data-testid="run-retry"
              :aria-busy="acting"
              :disabled="acting"
              @click="act(api.retryRun)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
                <path d="M3 3v5h5" />
              </svg>
              {{ run.state !== 'failed' ? 'Resume run' : failedSteps > 1 ? 'Retry failed steps' : 'Retry failed step' }}
            </button>
            <button
              v-if="canContinue"
              type="button"
              class="btn-secondary"
              data-testid="run-continue"
              title="Ask the provider to finish the partial output instead of starting the step over"
              :aria-busy="acting"
              :disabled="acting"
              @click="act(api.continueRun)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M5 12h14" />
                <path d="m13 6 6 6-6 6" />
              </svg>
              {{ run.continuable.length > 1 ? 'Continue all from partial output' : 'Continue from partial output' }}
            </button>
            <a
              v-if="run.state === 'succeeded'"
              :href="api.exportUrl(run.id)"
              class="btn-primary"
              data-testid="run-export"
              download
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                <polyline points="7 10 12 15 17 10" />
                <line x1="12" y1="15" x2="12" y2="3" />
              </svg>
              Download Markdown
            </a>
            <RouterLink
              v-if="canStartNewRun"
              :to="{ name: 'new-run', params: { id: run.workflow } }"
              class="btn-secondary"
              data-testid="run-new-run-link"
            >
              New run
            </RouterLink>
          </div>
        </div>

        <div class="progress-track" role="progressbar" :aria-valuenow="progressPct" aria-valuemin="0" aria-valuemax="100" aria-label="Workflow progress">
          <div :class="['progress-fill', run.state]" :style="{ width: `${Math.max(progressPct, run.state === 'running' ? 8 : 0)}%` }"></div>
        </div>
      </header>

      <div v-if="actionError" role="alert" class="alert-box" data-testid="run-action-error">{{ actionError }}</div>
      <div v-if="loadError" role="alert" class="notice-box" data-testid="run-refresh-error">Refresh failed: {{ loadError }}</div>

      <section v-if="runFixes.length" class="notice-box fix-steps" data-testid="run-fixes" aria-label="Fix steps">
        <p>
          The supervisor added {{ runFixes.length === 1 ? 'a fix step' : `${runFixes.length} fix steps` }} to this run.
          Workflow <strong>{{ run.workflow }}</strong> is unchanged.
        </p>
        <ul>
          <li v-for="fix in runFixes" :key="fix.step">
            <code>{{ fix.step }}</code> before <code>{{ fix.for }}</code><span v-if="fix.reason">: {{ fix.reason }}</span>
            <span v-if="fix.promoted" class="fix-saved"> (saved to the workflow)</span>
          </li>
        </ul>
        <button
          v-if="unsavedFixes.length && canEditSupervisionPolicy"
          type="button"
          class="btn-secondary"
          data-testid="run-fixes-save"
          :title="run.state === 'running' ? 'Wait until the run stops' : 'Add these steps to the workflow, each before the step it repairs'"
          :aria-busy="acting"
          :disabled="acting || run.state === 'running'"
          @click="saveFixes"
        >
          Save to workflow
        </button>
        <p v-if="fixNotice" role="status" data-testid="run-fixes-result">{{ fixNotice }}</p>
      </section>

      <SupervisionStatus :run-id="run.id" :supervision="run.supervision" class="supervision-banner" />

      <InterventionPanel
        v-if="executionStore.execution?.intervention"
        :run-id="run.id"
        class="supervision-banner"
      />

      <ExecutionControls
        v-if="hasSupervisedExecution"
        :run-id="run.id"
        class="supervision-banner"
      />

      <SupervisorTimeline
        v-if="showSupervisorTimeline"
        :run-id="run.id"
        class="supervision-banner"
      />

      <PipelineGraph
        v-if="run.steps.length > 0"
        :steps="run.steps"
        :attempts="run.attempts"
        :blocked="run.blocked"
        :selected-step="activeStepIndex"
        :now="now"
        @select="(idx) => { selectStep(idx); viewMode = 'split' }"
      />

      <details class="brief-card" data-testid="run-brief">
        <summary class="brief-summary">
          <span class="brief-summary-left">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
              <polyline points="14 2 14 8 20 8" />
            </svg>
            <span>Original brief</span>
          </span>
          <button
            type="button"
            class="brief-copy-btn"
            :title="briefCopied ? 'Copied' : 'Copy brief'"
            @click.prevent.stop="copyBrief"
          >
            {{ briefCopied ? 'Copied' : 'Copy' }}
          </button>
        </summary>
        <pre class="brief-pre">{{ run.brief }}</pre>
      </details>

      <section class="timeline-section" aria-label="Execution steps">
        <div class="section-bar">
          <h2 class="section-heading">Pipeline execution</h2>
          <div class="section-actions">
            <div class="view-switch" role="tablist" aria-label="Execution view">
              <button
                type="button"
                role="tab"
                :aria-selected="viewMode === 'split'"
                :class="['view-tab', { active: viewMode === 'split' }]"
                data-testid="run-view-split"
                @click="viewMode = 'split'"
              >
                Inspector
              </button>
              <button
                type="button"
                role="tab"
                :aria-selected="viewMode === 'timeline'"
                :class="['view-tab', { active: viewMode === 'timeline' }]"
                data-testid="run-view-timeline"
                @click="viewMode = 'timeline'"
              >
                Timeline
              </button>
            </div>
            <button
              v-if="viewMode === 'timeline' && hasResults"
              type="button"
              class="logs-toggle-btn"
              :aria-pressed="resultsHidden"
              data-testid="run-results-toggle"
              @click="resultsHidden = !resultsHidden"
            >
              <svg v-if="resultsHidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m7 15 5 5 5-5" />
                <path d="m7 9 5-5 5 5" />
              </svg>
              <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m7 20 5-5 5 5" />
                <path d="m7 4 5 5 5-5" />
              </svg>
              <span>{{ resultsHidden ? 'Show all results' : 'Hide all results' }}</span>
            </button>
            <button
              type="button"
              :class="['logs-toggle-btn', { active: logsOpen }]"
              :aria-expanded="logsOpen"
              data-testid="run-logs-toggle"
              @click="logsOpen = !logsOpen"
            >
              <span v-if="run.state === 'running'" class="live-dot" aria-hidden="true"></span>
              <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <polyline points="4 17 10 11 4 5" />
                <line x1="12" y1="19" x2="20" y2="19" />
              </svg>
              <span>{{ logsOpen ? 'Hide live logs' : 'View live logs' }}</span>
              <span v-if="allLogs.length > 0" class="logs-count">{{ allLogs.length }}</span>
            </button>
          </div>
        </div>

        <div v-if="logsOpen" class="logs-panel" data-testid="run-logs-panel">
          <div class="logs-header">
            <div class="logs-header-left">
              <span :class="['live-dot', { idle: run.state !== 'running' }]" aria-hidden="true"></span>
              <strong>Execution logs</strong>
              <span v-if="run.state === 'running'" class="logs-streaming-tag">Live</span>
              <span v-if="totalDurationMs !== null" class="logs-elapsed">· {{ formatDuration(totalDurationMs) }}</span>
            </div>
            <div class="logs-header-actions">
              <button
                v-if="allLogs.length > 0"
                type="button"
                class="brief-copy-btn"
                @click="copyLogs"
              >
                {{ logsCopied ? 'Copied' : 'Copy logs' }}
              </button>
              <button
                type="button"
                class="brief-copy-btn"
                aria-label="Close logs"
                @click="logsOpen = false"
              >
                Close
              </button>
            </div>
          </div>
          <div ref="logsBodyEl" class="logs-body" role="log" aria-live="polite">
            <p v-if="allLogs.length === 0" class="logs-empty">Waiting for execution logs…</p>
            <div v-for="(entry, idx) in allLogs" :key="idx" :class="['log-line', entry.level]">
              <span class="log-time">{{ formatLogTime(entry.time) }}</span>
              <span class="log-step">[{{ entry.stepId }}]</span>
              <span class="log-msg">{{ entry.message }}</span>
            </div>
            <div v-if="run.state === 'running'" class="log-line live-cursor">
              <span class="log-time">{{ formatLogTime(new Date(now).toISOString()) }}</span>
              <span class="log-step">[live]</span>
              <span class="log-msg">Executing… ({{ formatDuration(totalDurationMs) }})</span>
            </div>
          </div>
        </div>

        <div v-if="viewMode === 'split'" class="split-inspector" data-testid="run-split-inspector">
          <aside class="step-rail" aria-label="Pipeline steps">
            <button
              v-for="(step, idx) in run.steps"
              :key="step.id"
              type="button"
              :class="['rail-item', stepStateFor(idx), { active: activeStepIndex === idx }]"
              :aria-current="activeStepIndex === idx ? 'step' : undefined"
              :data-testid="`rail-step-${step.id}`"
              @click="selectStep(idx)"
            >
              <span class="rail-idx">{{ idx + 1 }}</span>
              <ProviderIcon :provider="step.uses ? 'workflow' : step.provider" size="sm" />
              <span class="rail-main">
                <span class="rail-name">{{ step.id }}</span>
                <span class="rail-sub">
                  {{ step.uses ? `uses ${step.uses}` : isSignalStep(step) ? `signal · ${signalActionLabel(step)}` : step.provider }}<template v-if="effectiveStepModel(step)"> · {{ effectiveStepModel(step) }}</template>
                </span>
              </span>
              <span class="rail-right">
                <span v-if="stepDurationMs(idx) !== null" class="rail-dur">{{ formatDuration(stepDurationMs(idx)) }}</span>
                <span
                  :class="['rail-dot', latestAttemptFor(idx)?.deliveryUnknown ? 'unknown' : stepStateFor(idx)]"
                  :title="latestAttemptFor(idx)?.deliveryUnknown ? 'Delivery not confirmed' : stepStateFor(idx)"
                ></span>
              </span>
            </button>
          </aside>

          <article v-if="selectedStep" class="inspector-pane" data-testid="inspector-pane">
            <header class="inspector-head">
              <div class="inspector-title-wrap">
                <ProviderIcon :provider="selectedStep.uses ? 'workflow' : selectedStep.provider" size="md" />
                <div class="inspector-title-col">
                  <div class="inspector-title-row">
                    <h3>{{ selectedStep.id }}</h3>
                    <StateBadge v-if="selectedStepState !== 'pending' && selectedStepState !== 'blocked'" :state="selectedStepState" />
                    <span v-else class="inspector-state-pill">{{ selectedStepState }}</span>
                  </div>
                  <div class="inspector-meta">
                    <span>{{ selectedStep.uses ? `runs ${selectedStep.uses}` : selectedStep.provider }}</span>
                    <template v-if="selectedStep.model"><span>· {{ selectedStep.model }}</span></template>
                    <template v-if="stepDurationMs(activeStepIndex) !== null">
                      <span class="tabular">· {{ formatDuration(stepDurationMs(activeStepIndex)) }}</span>
                    </template>
                  </div>
                </div>
              </div>

              <div class="inspector-actions">
                <button
                  v-if="selectedAttempt?.output"
                  type="button"
                  class="brief-copy-btn"
                  data-testid="inspector-copy"
                  @click="copySelectedOutput"
                >
                  {{ inspectorCopied ? 'Copied' : 'Copy Markdown' }}
                </button>
                <button
                  v-if="selectedStepCanContinue"
                  type="button"
                  class="brief-copy-btn"
                  :disabled="acting"
                  @click="act((id) => api.continueRun(id, selectedStep!.id))"
                >
                  Continue
                </button>
                <button
                  v-if="selectedStepCanRetry"
                  type="button"
                  class="brief-copy-btn"
                  data-testid="inspector-step-retry"
                  :aria-busy="acting"
                  :disabled="acting"
                  @click="retryStep(selectedStep!.id)"
                >
                  {{ selectedStepState === 'succeeded' ? 'Rerun from here' : 'Retry step' }}
                </button>
              </div>
            </header>

            <div class="inspector-tabs" role="tablist">
              <button
                type="button"
                role="tab"
                :aria-selected="inspectorTab === 'output'"
                :class="['inspector-tab', { active: inspectorTab === 'output' }]"
                data-testid="inspector-tab-output"
                @click="inspectorTab = 'output'"
              >
                Output
                <span v-if="selectedStepState === 'running'" class="live-dot" aria-hidden="true"></span>
              </button>
              <button
                type="button"
                role="tab"
                :aria-selected="inspectorTab === 'logs'"
                :class="['inspector-tab', { active: inspectorTab === 'logs' }]"
                data-testid="inspector-tab-logs"
                @click="inspectorTab = 'logs'"
              >
                Logs
                <span v-if="selectedAttempt?.logs?.length" class="logs-count">{{ selectedAttempt.logs.length }}</span>
              </button>
            </div>

            <div class="inspector-body">
              <template v-if="inspectorTab === 'output'">
                <div
                  v-if="selectedSignalDelivery?.state === 'unknown'"
                  role="alert"
                  class="signal-delivery-banner unknown"
                  data-delivery-state="unknown"
                  data-testid="inspector-delivery-unknown"
                >
                  <strong>{{ selectedSignalDelivery.label }}.</strong> {{ selectedSignalDelivery.detail }}
                </div>
                <div
                  v-else-if="selectedSignalDelivery"
                  :role="selectedSignalDelivery.state === 'failed' || selectedSignalDelivery.state === 'unavailable' ? 'alert' : 'status'"
                  :class="['signal-delivery-banner', selectedSignalDelivery.state]"
                  :data-delivery-state="selectedSignalDelivery.state"
                  data-testid="inspector-signal-status"
                >
                  <strong>{{ selectedSignalDelivery.label }}.</strong>
                  {{ selectedSignalDelivery.detail }}
                  <span v-if="selectedSignalDelivery.timestamp">
                    Timestamp: {{ formatDeliveryTime(selectedSignalDelivery.timestamp) }}.
                  </span>
                </div>
                <div v-if="selectedAttempt?.error" role="alert" class="inspector-error">
                  {{ selectedAttempt.error }}
                </div>
                <div v-if="selectedAttempt?.output" class="inspector-markdown" data-testid="inspector-output">
                  <RichMessage :content="selectedAttempt.output" />
                </div>
                <p v-else-if="selectedStepState === 'running'" class="inspector-empty" aria-busy="true">
                  Streaming output from {{ selectedStep.provider }}…
                </p>
                <p v-else-if="selectedStepState === 'blocked'" class="inspector-empty">
                  This step is blocked because an upstream dependency did not succeed.
                </p>
                <p v-else class="inspector-empty">
                  Waiting for upstream steps to finish…
                </p>
              </template>

              <template v-else>
                <div v-if="selectedAttempt?.logs?.length" class="inspector-logs" role="log">
                  <div v-for="(entry, idx) in selectedAttempt.logs" :key="idx" :class="['log-line', entry.level]">
                    <span class="log-time">{{ formatLogTime(entry.time) }}</span>
                    <span class="log-msg">{{ entry.message }}</span>
                  </div>
                </div>
                <p v-else class="inspector-empty">No logs recorded for this step yet.</p>
              </template>
            </div>
          </article>
        </div>

        <StepList
          v-else
          :steps="run.steps"
          :attempts="run.attempts"
          :now="now"
          :estimates="estimates"
          :results-hidden="resultsHidden"
          :blocked="run.blocked"
          :continuable="canRetry ? run.continuable : []"
          :acting="acting"
          :github-repo="run.githubRepo"
          :pull-requests="run.pullRequests"
          :jira-project="run.jiraProject"
          :jira-issues="run.jiraIssues"
          :retryable="canRetry || canCancel"
          :running="canCancel"
          :stale="run.stale ?? []"
          :revisable="canRevise"
          @continue="(step) => act((id) => api.continueRun(id, step))"
          @revise="(step, message) => act((id) => api.reviseStep(id, step, message))"
          @retry="(step) => retryStep(step)"
        />
      </section>
    </template>
  </div>

  <ConfirmDialog
    :open="resendDialogStep !== null"
    title="Retry Signal notification?"
    :message="resendDialogMessage"
    confirm-label="Confirm resend"
    cancel-label="Cancel"
    danger
    :busy="acting"
    :error="resendDialogError"
    @confirm="confirmSignalResend"
    @cancel="cancelSignalResend"
  />
</template>

<style scoped>
.workspace-meta {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  min-width: 0;
  max-width: 100%;
}
.workspace-meta svg {
  width: 0.85rem;
  height: 0.85rem;
  flex: none;
}
.workspace-meta code {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 0.05rem 0.35rem;
  font-size: 0.78rem;
}
.topbar-slot {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  min-width: 0;
}
.topbar-crumb {
  color: var(--app-muted);
  text-decoration: none;
  font-size: 0.875rem;
}
.topbar-crumb:hover {
  color: var(--app-text);
  text-decoration: underline;
}
.topbar-sep {
  color: var(--app-muted);
  font-size: 0.875rem;
}
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
  color: var(--app-text);
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.run-page {
  max-width: 74rem;
  padding-top: 1rem;
}
.banner-row {
  margin-bottom: 1rem;
}
.supervision-banner {
  margin-bottom: 1rem;
}

.breadcrumb {
  margin-bottom: 0.875rem;
}
.back-link {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.8125rem;
  font-weight: 500;
  color: var(--app-muted);
  text-decoration: none;
}
.back-link:hover {
  color: var(--app-text);
}
.back-link svg {
  width: 0.95rem;
  height: 0.95rem;
}

.loading-note {
  padding: 2rem 0;
  text-align: center;
}

.run-header-card {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  overflow: hidden;
  margin-bottom: 1rem;
  box-shadow: var(--app-shadow-sm);
}
.run-header-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 1rem;
  padding: 1.15rem 1.25rem 1rem;
}
.run-title-block {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
}
.run-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.55rem;
}
.run-logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border-radius: 0.5rem;
  background: var(--app-surface);
  border: 1px solid var(--app-border);
  color: var(--app-accent);
  flex: none;
}
.run-logo svg {
  width: 1.05rem;
  height: 1.05rem;
}
.run-title-row h1 {
  margin: 0;
  font-size: 1.3rem;
  font-weight: 600;
  letter-spacing: -0.015em;
  line-height: 1.2;
}
.run-id-tag {
  padding: 0.1rem 0.45rem;
  border-radius: 0.375rem;
  background: var(--app-surface);
  border: 1px solid var(--app-border);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
}
.run-meta-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
  font-size: 0.8125rem;
  color: var(--app-muted);
}
.meta-dot {
  opacity: 0.6;
}
.eta-pill {
  padding: 0.12rem 0.5rem;
  border-radius: 999px;
  border: 1px dashed var(--app-border);
  color: var(--app-muted);
  font-size: 0.78rem;
  font-variant-numeric: tabular-nums;
}

.duration-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  padding: 0.12rem 0.5rem;
  border-radius: 999px;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-text);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
}
.duration-pill.live {
  border-color: color-mix(in srgb, var(--app-info) 45%, var(--app-border));
  background: var(--app-info-bg);
  color: var(--app-info);
}
.duration-pill svg {
  width: 0.8rem;
  height: 0.8rem;
}

.actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.btn-primary,
.btn-secondary,
.btn-danger-outline {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.45rem 0.85rem;
  border-radius: 0.5rem;
  font-size: 0.8125rem;
  font-weight: 500;
  line-height: 1.35;
  text-decoration: none;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, opacity 0.15s ease, border-color 0.15s ease;
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:hover:not(:disabled) {
  opacity: 0.9;
  color: var(--pico-primary-inverse);
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-bg);
  color: var(--app-text);
}
.btn-secondary:hover:not(:disabled) {
  background: var(--app-surface);
  color: var(--app-text);
}
.btn-danger-outline {
  border: 1px solid color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.btn-danger-outline:hover:not(:disabled) {
  background: color-mix(in srgb, var(--app-danger) 18%, transparent);
}
.btn-primary svg,
.btn-secondary svg {
  width: 0.9rem;
  height: 0.9rem;
}

.progress-track {
  height: 4px;
  width: 100%;
  background: var(--app-surface);
}
.progress-fill {
  height: 100%;
  background: var(--app-muted);
  transition: width 0.35s ease;
}
.progress-fill.running {
  background: var(--app-info);
}
.progress-fill.succeeded {
  background: var(--app-success);
}
.progress-fill.failed {
  background: var(--app-danger);
}
.progress-fill.interrupted,
.progress-fill.paused {
  background: var(--app-warning);
}

.alert-box {
  margin-bottom: 1rem;
  padding: 0.7rem 0.95rem;
  border-radius: 0.625rem;
  border: 1px solid color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}
.notice-box {
  margin-bottom: 1rem;
  padding: 0.65rem 0.9rem;
  border-radius: 0.625rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.8125rem;
}

.brief-card {
  margin: 0 0 1.25rem;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
  overflow: hidden;
}
.brief-summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  margin: 0;
  padding: 0.7rem 1rem;
  background: var(--app-sidebar-bg);
  font-size: 0.84rem;
  font-weight: 500;
  color: var(--app-text);
  cursor: pointer;
  list-style: none;
}
.brief-summary::-webkit-details-marker {
  display: none;
}
.brief-summary::after {
  display: none !important;
}
.brief-summary-left {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
}
.brief-summary-left svg {
  width: 0.95rem;
  height: 0.95rem;
  color: var(--app-muted);
}
.brief-copy-btn {
  width: auto;
  margin: 0;
  padding: 0.2rem 0.55rem;
  border: 1px solid var(--app-border);
  border-radius: 0.375rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.brief-copy-btn:hover {
  color: var(--app-text);
  background: var(--app-surface);
}
.brief-pre {
  margin: 0;
  padding: 0.9rem 1rem;
  border-top: 1px solid var(--app-border);
  border-radius: 0;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-family: inherit;
  font-size: 0.875rem;
  line-height: 1.6;
}

.timeline-section {
  margin-top: 0.5rem;
}
.section-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.75rem;
}
.section-heading {
  margin: 0;
  font-size: 0.78rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--app-muted);
}
.section-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.4rem;
}

.logs-toggle-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.32rem 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.logs-toggle-btn:hover {
  background: var(--app-surface);
}
.logs-toggle-btn.active {
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
}
.logs-toggle-btn svg {
  width: 0.875rem;
  height: 0.875rem;
}
.logs-count {
  padding: 0.05rem 0.4rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.7rem;
  font-variant-numeric: tabular-nums;
}
.logs-toggle-btn.active .logs-count {
  background: color-mix(in srgb, var(--app-accent) 20%, transparent);
  color: var(--app-accent);
}

.live-dot {
  width: 0.48rem;
  height: 0.48rem;
  border-radius: 50%;
  background: var(--app-success);
  animation: pulse-live 1.5s ease-in-out infinite;
  flex: none;
}
.live-dot.idle {
  background: var(--app-muted);
  animation: none;
}
@keyframes pulse-live {
  0%,
  100% {
    opacity: 1;
    transform: scale(1);
  }
  50% {
    opacity: 0.4;
    transform: scale(0.8);
  }
}

.logs-panel {
  margin-bottom: 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-code-bg);
  overflow: hidden;
  box-shadow: var(--app-shadow-sm);
}
.logs-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.55rem 0.85rem;
  background: var(--app-sidebar-bg);
  border-bottom: 1px solid var(--app-border);
  font-size: 0.8rem;
}
.logs-header-left {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
}
.logs-streaming-tag {
  padding: 0.05rem 0.4rem;
  border-radius: 999px;
  background: var(--app-success-bg);
  color: var(--app-success);
  font-size: 0.68rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
}
.logs-elapsed {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.logs-header-actions {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
}
.logs-body {
  max-height: 18rem;
  overflow-y: auto;
  padding: 0.75rem 0.9rem;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.78rem;
  line-height: 1.6;
}
.logs-empty {
  margin: 0;
  color: var(--app-muted);
}
.log-line {
  display: flex;
  align-items: baseline;
  gap: 0.55rem;
  padding: 0.1rem 0;
  color: var(--app-text);
}
.log-line.warn {
  color: var(--app-warning);
}
.log-line.error {
  color: var(--app-danger);
}
.log-line.live-cursor {
  color: var(--app-info);
}
.log-time {
  color: var(--app-muted);
  flex: none;
  font-variant-numeric: tabular-nums;
}
.log-step {
  color: var(--app-accent);
  font-weight: 600;
  flex: none;
}
.log-msg {
  overflow-wrap: anywhere;
}

/* View mode switcher (Inspector vs Timeline) */
.view-switch {
  display: inline-flex;
  padding: 0.16rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-surface);
}
.view-tab {
  width: auto;
  margin: 0;
  padding: 0.24rem 0.65rem;
  border: 0;
  border-radius: 0.38rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.76rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, color 0.15s ease;
}
.view-tab:hover:not(.active) {
  color: var(--app-text);
}
.view-tab.active {
  background: var(--app-card-bg);
  color: var(--app-text);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.2);
}

/* Split-Pane Live Run Inspector */
.split-inspector {
  display: grid;
  grid-template-columns: minmax(15rem, 20rem) minmax(0, 1fr);
  gap: 1rem;
  align-items: start;
}
@media (max-width: 920px) {
  .split-inspector {
    grid-template-columns: 1fr;
  }
}

.step-rail {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  padding: 0.45rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}

.rail-item {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  width: 100%;
  margin: 0;
  padding: 0.5rem 0.6rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-text);
  text-align: left;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.rail-item:hover {
  background: var(--app-surface);
}
.rail-item.active {
  background: var(--app-surface);
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
}
.rail-idx {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: 50%;
  background: var(--app-sidebar-bg);
  border: 1px solid var(--app-border);
  color: var(--app-muted);
  font-size: 0.68rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.rail-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.08rem;
}
.rail-name {
  font-size: 0.8rem;
  font-weight: 600;
  color: var(--app-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rail-sub {
  font-size: 0.7rem;
  color: var(--app-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rail-right {
  flex: none;
  display: flex;
  align-items: center;
  gap: 0.4rem;
}
.rail-dur {
  font-size: 0.7rem;
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.rail-dot {
  width: 0.48rem;
  height: 0.48rem;
  border-radius: 50%;
  background: var(--app-border);
}
.rail-dot.succeeded {
  background: var(--app-success);
}
.rail-dot.running {
  background: var(--app-info);
  box-shadow: 0 0 8px var(--app-info);
}
.rail-dot.failed {
  background: var(--app-danger);
}
.rail-dot.paused,
.rail-dot.unknown {
  background: var(--app-warning);
}

.inspector-pane {
  position: sticky;
  top: 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  overflow: hidden;
  box-shadow: var(--app-shadow-sm);
}
.inspector-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  padding: 0.85rem 1.05rem;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.inspector-title-wrap {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  min-width: 0;
}
.inspector-title-col {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}
.inspector-title-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
}
.inspector-title-row h3 {
  margin: 0;
  font-size: 0.96rem;
  font-weight: 600;
  color: var(--app-text);
}
.inspector-state-pill {
  padding: 0.1rem 0.45rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.7rem;
  font-weight: 500;
  text-transform: capitalize;
}
.inspector-meta {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.76rem;
  color: var(--app-muted);
}
.tabular {
  font-variant-numeric: tabular-nums;
}
.inspector-actions {
  display: flex;
  align-items: center;
  gap: 0.4rem;
}

.inspector-tabs {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.45rem 0.9rem 0;
  border-bottom: 1px solid var(--app-border);
  background: var(--app-card-bg);
}
.inspector-tab {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.45rem 0.75rem;
  border: 0;
  border-bottom: 2px solid transparent;
  border-radius: 0;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.8rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.inspector-tab:hover {
  color: var(--app-text);
}
.inspector-tab.active {
  color: var(--app-text);
  border-bottom-color: var(--app-accent);
}

.inspector-body {
  padding: 1rem 1.15rem;
  min-height: 16rem;
  max-height: 62vh;
  overflow-y: auto;
}
.inspector-error {
  margin-bottom: 0.85rem;
  padding: 0.65rem 0.85rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.82rem;
}
.signal-delivery-banner {
  margin-bottom: 0.85rem;
  padding: 0.65rem 0.85rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-border);
  font-size: 0.82rem;
  line-height: 1.5;
}
.signal-delivery-banner.preview {
  border-color: color-mix(in srgb, var(--app-info) 40%, var(--app-border));
  background: var(--app-info-bg);
  color: var(--app-info);
}
.signal-delivery-banner.accepted {
  border-color: color-mix(in srgb, var(--app-success) 40%, var(--app-border));
  background: var(--app-success-bg);
  color: var(--app-success);
}
.signal-delivery-banner.unknown {
  border-color: color-mix(in srgb, var(--app-warning) 50%, var(--app-border));
  border-left: 3px solid var(--app-warning);
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.signal-delivery-banner.failed,
.signal-delivery-banner.unavailable {
  border-color: color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  border-left: 3px solid var(--app-danger);
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.inspector-markdown {
  font-size: 0.9rem;
  line-height: 1.65;
}
.inspector-logs {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.78rem;
  line-height: 1.6;
}
.inspector-empty {
  margin: 2.5rem 0;
  text-align: center;
  color: var(--app-muted);
  font-size: 0.85rem;
}

.fix-steps ul {
  margin: 0.4rem 0 0.6rem;
  padding-left: 1.2rem;
}

.fix-steps .fix-saved {
  opacity: 0.7;
}
</style>
