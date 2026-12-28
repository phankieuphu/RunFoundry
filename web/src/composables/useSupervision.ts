import { reactive } from 'vue'
import {
  api,
  ApiError,
  errorMessage,
  SIGN_IN_HINT,
  type ExecutionCommand,
  type Intervention,
  type SupervisedExecution,
  type SuperviseRunPolicyOptions,
  type Supervision,
  type SupervisionCommandResponse,
  type SupervisionEventEnvelope,
  type SupervisionSSEEventType,
  type SupervisionStatus,
  type SupervisorDecision,
} from '@/api/client'
import { createCommandRequestId } from '@/api/supervision'
import { clearRunExecutions, updateRunExecution } from '@/stores/runs'

export interface SupervisionState {
  runId: string
  sessionId: string | null
  status: SupervisionStatus
  eligible: boolean
  reason: string | null
  pending: boolean
  revision: number
  updatedAt: string | null
  error: string | null
  errorCode: string | null
  unauthorized: boolean
  loaded: boolean
}

export type ConnectionState = 'connected' | 'reconnecting' | 'disconnected'

export interface ExecutionStoreState {
  runId: string
  execution: SupervisedExecution | null
  loading: boolean
  loaded: boolean
  error: string | null
  errorCode: string | null
  unauthorized: boolean
  commandPending: ExecutionCommand | null
  commandError: string | null
  commandErrorCode: string | null
  staleNotice: string | null
  connectionState: ConnectionState
}

export interface DecisionsStoreState {
  runId: string
  items: SupervisorDecision[]
  nextCursor: string | null
  loading: boolean
  loadingMore: boolean
  loaded: boolean
  error: string | null
}

const byRunId = reactive<Record<string, SupervisionState>>({})
const executionByRunId = reactive<Record<string, ExecutionStoreState>>({})
const decisionsByRunId = reactive<Record<string, DecisionsStoreState>>({})
const loadSeqByRun = new Map<string, number>()
const execLoadSeqByRun = new Map<string, number>()
const decisionLoadSeqByRun = new Map<string, number>()
const seenEventsByRun = new Map<string, Set<string>>()

const MAX_SEEN_EVENTS_PER_RUN = 500

const REASON_MESSAGES: Record<string, string> = {
  ALREADY_REQUESTED: 'Supervision has already been requested for this run.',
  ALREADY_ACTIVE: 'Supervision is already active for this run.',
  ALREADY_COMPLETED: 'This run has already completed.',
  ALREADY_CANCELED: 'This run has been canceled.',
  ALREADY_CANCELLED: 'This run has been canceled.',
  RUN_COMPLETED: 'This run has already completed.',
  RUN_CANCELED: 'This run has been canceled.',
  RUN_CANCELLED: 'This run has been canceled.',
  NO_AGENT_STEPS: 'This run has no agent steps that can be supervised.',
  NO_SUPERVISOR_PROVIDER: 'No compatible supervisor provider is available.',
  NO_REMAINING_WORK: 'This run has no remaining or recoverable work to supervise.',
  RUN_NOT_ELIGIBLE: 'This run is not eligible for supervision.',
  UNAUTHORIZED: SIGN_IN_HINT,
  SESSION_EXPIRED: 'Your session has expired. Please sign in again.',
  AUTH_UNAVAILABLE: 'Authentication service is temporarily unavailable. Try again shortly.',
  ACTION_FORBIDDEN: 'You do not have permission to perform this supervision action.',
  AUTHORIZATION_REVOKED: 'The original initiator no longer has authorization for this operation. An eligible Supervisor or Administrator must review and assume responsibility.',
  STALE_REVISION: 'Execution state changed while your command was submitted. Controls have been refreshed.',
  INVALID_TRANSITION: 'That action is no longer valid for the current execution state. Controls have been refreshed.',
  IDEMPOTENCY_CONFLICT: 'A conflicting command with the same request ID was rejected.',
  RATE_LIMITED: 'Too many requests. Wait a moment before trying again.',
  PROVIDER_UNAVAILABLE: 'The execution provider is temporarily unavailable. Check provider health and try again.',
  ENGINE_BUSY: 'Execution capacity is currently busy. Your request can be retried once a slot frees up.',
}

export function formatSupervisionReason(reason: string | null | undefined): string {
  if (!reason) return ''
  return REASON_MESSAGES[reason] ?? reason
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError'
}

function isAuthError(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 401 || error.status === 403)
}

function isNetworkOrTimeoutError(error: unknown): boolean {
  if (!(error instanceof ApiError)) return true
  return error.status === 0 || error.status === 408 || error.status === 504
}

function recordEventId(runId: string, eventId: string | undefined): boolean {
  if (!eventId) return true
  let seen = seenEventsByRun.get(runId)
  if (!seen) {
    seen = new Set<string>()
    seenEventsByRun.set(runId, seen)
  }
  if (seen.has(eventId)) return false
  if (seen.size >= MAX_SEEN_EVENTS_PER_RUN) {
    const oldest = seen.values().next().value
    if (oldest !== undefined) seen.delete(oldest)
  }
  seen.add(eventId)
  return true
}

export function ensureSupervisionState(runId: string): SupervisionState {
  let entry = byRunId[runId]
  if (!entry) {
    entry = reactive<SupervisionState>({
      runId,
      sessionId: null,
      status: 'inactive',
      eligible: false,
      reason: null,
      pending: false,
      revision: 0,
      updatedAt: null,
      error: null,
      errorCode: null,
      unauthorized: false,
      loaded: false,
    })
    byRunId[runId] = entry
  }
  return entry
}

export function ensureExecutionState(runId: string): ExecutionStoreState {
  let entry = executionByRunId[runId]
  if (!entry) {
    entry = reactive<ExecutionStoreState>({
      runId,
      execution: null,
      loading: false,
      loaded: false,
      error: null,
      errorCode: null,
      unauthorized: false,
      commandPending: null,
      commandError: null,
      commandErrorCode: null,
      staleNotice: null,
      connectionState: 'connected',
    })
    executionByRunId[runId] = entry
  }
  return entry
}

export function ensureDecisionsState(runId: string): DecisionsStoreState {
  let entry = decisionsByRunId[runId]
  if (!entry) {
    entry = reactive<DecisionsStoreState>({
      runId,
      items: [],
      nextCursor: null,
      loading: false,
      loadingMore: false,
      loaded: false,
      error: null,
    })
    decisionsByRunId[runId] = entry
  }
  return entry
}

/**
 * Applies a server Supervision payload to the store.
 * Older revisions are always ignored; `force` lets an authoritative REST response refresh the same revision.
 */
export function applySupervision(data: Supervision, options?: { force?: boolean }): boolean {
  const entry = ensureSupervisionState(data.runId)
  const force = options?.force === true

  // Revisions only move forward: a delayed REST response never restores
  // an older state than an event already applied. `force` only lets an
  // authoritative response refresh the same revision.
  if (entry.loaded && typeof data.revision === 'number' && data.revision < entry.revision) return false
  if (!force && entry.loaded && entry.revision > 0 && data.revision === entry.revision) return false

  entry.sessionId = data.sessionId ?? null
  entry.status = data.status
  entry.eligible = Boolean(data.eligible)
  entry.reason = data.reason ?? null
  entry.revision = typeof data.revision === 'number' ? data.revision : entry.revision
  entry.updatedAt = data.updatedAt ?? null
  entry.errorCode = data.errorCode ?? null
  entry.loaded = true
  if (data.status !== 'failed') {
    entry.error = null
  } else if (data.errorCode && !entry.error) {
    entry.error = formatSupervisionReason(data.errorCode)
  }
  return true
}

/**
 * Applies a SupervisedExecution snapshot to the store.
 * Discards duplicate event IDs and older revisions from any source; `force` only refreshes the same revision.
 */
export function applyExecution(
  data: SupervisedExecution,
  options?: { force?: boolean; eventId?: string },
): boolean {
  if (!recordEventId(data.runId, options?.eventId)) return false
  const entry = ensureExecutionState(data.runId)
  const force = options?.force === true

  // Revisions only move forward, whatever the source (REST load, command
  // response or SSE event): a delayed response never restores an older
  // status or older controls. `force` refreshes the same revision (including
  // updated caller-specific allowedCommands after a permission change).
  if (entry.execution && data.revision < entry.execution.revision) return false
  if (!force && entry.execution && data.revision === entry.execution.revision && entry.loaded) return false

  entry.execution = {
    ...data,
    allowedCommands: Array.isArray(data.allowedCommands) ? [...data.allowedCommands] : [],
    intervention: data.intervention
      ? {
          ...data.intervention,
          availableResolutions: Array.isArray(data.intervention.availableResolutions)
            ? [...data.intervention.availableResolutions]
            : [],
        }
      : null,
  }
  entry.loaded = true
  entry.error = null
  entry.errorCode = null
  entry.unauthorized = false
  updateRunExecution(entry.execution)
  return true
}

function compareDecisionsNewestFirst(a: SupervisorDecision, b: SupervisorDecision): number {
  const timeA = new Date(a.createdAt).getTime() || 0
  const timeB = new Date(b.createdAt).getTime() || 0
  if (timeA !== timeB) return timeB - timeA
  return b.id.localeCompare(a.id)
}

/**
 * Upserts a SupervisorDecision record into the run's decision history,
 * deduplicating by eventId and decision.id.
 */
export function applyDecision(
  decision: SupervisorDecision,
  options?: { eventId?: string },
): boolean {
  if (!recordEventId(decision.runId, options?.eventId)) return false
  const entry = ensureDecisionsState(decision.runId)
  const idx = entry.items.findIndex((item) => item.id === decision.id)
  if (idx >= 0) {
    entry.items.splice(idx, 1, { ...decision })
  } else {
    entry.items.push({ ...decision })
  }
  entry.items.sort(compareDecisionsNewestFirst)
  entry.loaded = true
  return true
}

function isSupervisedExecutionPayload(value: unknown): value is SupervisedExecution {
  if (!value || typeof value !== 'object') return false
  const obj = value as Record<string, unknown>
  return typeof obj.runId === 'string' && typeof obj.status === 'string' && typeof obj.revision === 'number'
}

function isSupervisorDecisionPayload(value: unknown): value is SupervisorDecision {
  if (!value || typeof value !== 'object') return false
  const obj = value as Record<string, unknown>
  return typeof obj.id === 'string' && typeof obj.action === 'string' && typeof obj.explanation === 'string'
}

/**
 * Routes new supervision SSE event envelopes into execution & decision stores,
 * enforcing eventId deduplication and revision monotonicity.
 */
export function handleSupervisionEvent(
  eventType: SupervisionSSEEventType,
  envelope: SupervisionEventEnvelope,
): boolean {
  if (!envelope || !envelope.runId) return false
  if (!recordEventId(envelope.runId, envelope.eventId)) return false

  const data = envelope.data as Record<string, unknown> | null | undefined

  if (eventType === 'supervision.decision.created' || eventType === 'supervision.decision.updated') {
    const raw = (data && 'decision' in data ? data.decision : data) as unknown
    if (isSupervisorDecisionPayload(raw)) {
      const decision: SupervisorDecision = {
        ...raw,
        runId: raw.runId || envelope.runId,
      }
      return applyDecision(decision)
    }
    return false
  }

  const entry = ensureExecutionState(envelope.runId)
  const candidate = data && 'execution' in data ? data.execution : data
  if (isSupervisedExecutionPayload(candidate)) {
    return applyExecution(candidate)
  }

  // Partial delta updates for retry.scheduled / intervention.required / intervention.resolved
  const current = entry.execution
  if (!current) {
    // We don't have a base snapshot yet; fetch authoritative execution state.
    void loadExecution(envelope.runId)
    return true
  }
  if (typeof envelope.revision === 'number' && envelope.revision < current.revision) {
    return false
  }

  const nextRevision = typeof envelope.revision === 'number' ? envelope.revision : current.revision
  const updatedAt = envelope.occurredAt || current.updatedAt

  if (eventType === 'supervision.retry.scheduled' && data) {
    return applyExecution({
      ...current,
      status: 'retrying',
      revision: nextRevision,
      retryCount: typeof data.retryCount === 'number' ? data.retryCount : current.retryCount,
      nextAttemptAt: typeof data.nextAttemptAt === 'string' ? data.nextAttemptAt : current.nextAttemptAt,
      currentStepId: typeof data.stepId === 'string' ? data.stepId : current.currentStepId,
      updatedAt,
    })
  }

  if (eventType === 'supervision.intervention.required' && data) {
    const intervention = ('intervention' in data ? data.intervention : data) as Intervention | null
    return applyExecution({
      ...current,
      status: 'paused',
      revision: nextRevision,
      intervention: intervention ?? current.intervention,
      allowedCommands: Array.isArray(data.allowedCommands)
        ? (data.allowedCommands as ExecutionCommand[])
        : current.allowedCommands,
      updatedAt,
    })
  }

  if (eventType === 'supervision.intervention.resolved') {
    return applyExecution({
      ...current,
      status: (data && typeof data.status === 'string' ? data.status : 'running') as SupervisedExecution['status'],
      revision: nextRevision,
      intervention: null,
      allowedCommands:
        data && Array.isArray(data.allowedCommands)
          ? (data.allowedCommands as ExecutionCommand[])
          : current.allowedCommands,
      updatedAt,
    })
  }

  return false
}

export function setConnectionState(runId: string, state: ConnectionState): void {
  if (!runId) return
  ensureExecutionState(runId).connectionState = state
}

export async function loadSupervision(runId: string, signal?: AbortSignal): Promise<Supervision | null> {
  if (!runId) return null
  const entry = ensureSupervisionState(runId)
  const seq = (loadSeqByRun.get(runId) ?? 0) + 1
  loadSeqByRun.set(runId, seq)

  try {
    const data = await api.supervision(runId, signal)
    if (loadSeqByRun.get(runId) !== seq) return null
    entry.unauthorized = false
    applySupervision(data, { force: true })
    return data
  } catch (e) {
    if (isAbortError(e) || loadSeqByRun.get(runId) !== seq) return null
    if (isAuthError(e)) {
      entry.unauthorized = true
      entry.error = errorMessage(e)
      entry.errorCode = e instanceof ApiError ? (e.code ?? null) : null
    } else {
      entry.error = errorMessage(e)
      entry.errorCode = e instanceof ApiError ? (e.code ?? null) : null
    }
    return null
  }
}

export async function loadExecution(
  runId: string,
  signal?: AbortSignal,
): Promise<SupervisedExecution | null> {
  if (!runId) return null
  const entry = ensureExecutionState(runId)
  const seq = (execLoadSeqByRun.get(runId) ?? 0) + 1
  execLoadSeqByRun.set(runId, seq)
  entry.loading = true

  try {
    const data = await api.supervisedExecution(runId, signal)
    if (execLoadSeqByRun.get(runId) !== seq) return null
    applyExecution(data, { force: true })
    return data
  } catch (e) {
    if (isAbortError(e) || execLoadSeqByRun.get(runId) !== seq) return null
    if (e instanceof ApiError && e.status === 404) {
      entry.execution = null
      entry.loaded = true
      entry.error = null
      entry.errorCode = null
      return null
    }
    if (isAuthError(e)) {
      entry.unauthorized = true
    }
    entry.error = errorMessage(e)
    entry.errorCode = e instanceof ApiError ? (e.code ?? null) : null
    entry.loaded = true
    return null
  } finally {
    if (execLoadSeqByRun.get(runId) === seq) {
      entry.loading = false
    }
  }
}

export async function loadDecisions(
  runId: string,
  options?: { limit?: number; cursor?: string; reset?: boolean },
  signal?: AbortSignal,
): Promise<SupervisorDecision[] | null> {
  if (!runId) return null
  const entry = ensureDecisionsState(runId)
  const seq = (decisionLoadSeqByRun.get(runId) ?? 0) + 1
  decisionLoadSeqByRun.set(runId, seq)

  const isMore = Boolean(options?.cursor)
  if (isMore) entry.loadingMore = true
  else entry.loading = true
  entry.error = null

  try {
    const page = await api.supervisorDecisions(
      runId,
      { limit: options?.limit ?? 50, cursor: options?.cursor },
      signal,
    )
    if (decisionLoadSeqByRun.get(runId) !== seq) return null

    if (options?.reset || !isMore) {
      const merged = new Map<string, SupervisorDecision>()
      for (const item of page.items) merged.set(item.id, item)
      entry.items = Array.from(merged.values()).sort(compareDecisionsNewestFirst)
    } else {
      const merged = new Map<string, SupervisorDecision>()
      for (const item of entry.items) merged.set(item.id, item)
      for (const item of page.items) merged.set(item.id, item)
      entry.items = Array.from(merged.values()).sort(compareDecisionsNewestFirst)
    }
    entry.nextCursor = page.nextCursor ?? null
    entry.loaded = true
    return entry.items
  } catch (e) {
    if (isAbortError(e) || decisionLoadSeqByRun.get(runId) !== seq) return null
    if (e instanceof ApiError && e.status === 404) {
      entry.loaded = true
      entry.error = null
      return entry.items
    }
    entry.error = errorMessage(e)
    entry.loaded = true
    return null
  } finally {
    if (decisionLoadSeqByRun.get(runId) === seq) {
      entry.loading = false
      entry.loadingMore = false
    }
  }
}

export async function submitCommand(
  runId: string,
  params: {
    command: ExecutionCommand
    stepId?: string
    reason?: string
    interventionId?: string
    resolution?: string
  },
  signal?: AbortSignal,
): Promise<SupervisionCommandResponse | null> {
  if (!runId) return null
  const entry = ensureExecutionState(runId)
  if (!entry.execution) return null
  if (entry.commandPending !== null) return null

  entry.commandPending = params.command
  entry.commandError = null
  entry.commandErrorCode = null
  entry.staleNotice = null

  try {
    const response = await api.submitExecutionCommand(
      runId,
      {
        command: params.command,
        expectedRevision: entry.execution.revision,
        requestId: createCommandRequestId(),
        ...(params.stepId ? { stepId: params.stepId } : {}),
        ...(params.reason ? { reason: params.reason } : {}),
        ...(params.interventionId ? { interventionId: params.interventionId } : {}),
        ...(params.resolution ? { resolution: params.resolution } : {}),
      },
      signal,
    )
    if (response?.execution) {
      applyExecution(response.execution, { force: true })
    }
    void loadDecisions(runId, { reset: true }, signal)
    return response
  } catch (e) {
    if (isAbortError(e)) return null
    const code = e instanceof ApiError ? (e.code ?? null) : null
    entry.commandErrorCode = code

    if (e instanceof ApiError && (e.status === 401 || e.status === 403)) {
      entry.unauthorized = true
      entry.commandError =
        e.status === 401
          ? SIGN_IN_HINT
          : errorMessage(e) || formatSupervisionReason(code)
      return null
    }

    if (
      e instanceof ApiError &&
      e.status === 409 &&
      (code === 'STALE_REVISION' || code === 'INVALID_TRANSITION' || !code)
    ) {
      entry.staleNotice = formatSupervisionReason(code || 'STALE_REVISION')
      await loadExecution(runId, signal)
      return null
    }

    entry.commandError =
      (code && REASON_MESSAGES[code]) || errorMessage(e)
    return null
  } finally {
    entry.commandPending = null
  }
}

export async function syncRunSupervision(runId: string, signal?: AbortSignal): Promise<void> {
  if (!runId) return
  await Promise.all([
    loadSupervision(runId, signal),
    loadExecution(runId, signal),
    loadDecisions(runId, { reset: true }, signal),
  ])
}

export async function activateSupervision(
  runId: string,
  policyOrSignal?: SuperviseRunPolicyOptions | AbortSignal,
  signal?: AbortSignal,
): Promise<Supervision | null> {
  if (!runId) return null
  const entry = ensureSupervisionState(runId)
  if (entry.pending) return null
  if (
    entry.status === 'starting' ||
    entry.status === 'active' ||
    entry.status === 'waiting_for_user' ||
    entry.status === 'completed'
  ) {
    return null
  }

  const abortSignal = policyOrSignal instanceof AbortSignal ? policyOrSignal : signal

  entry.pending = true
  entry.error = null
  entry.errorCode = null
  entry.unauthorized = false

  try {
    const result =
      policyOrSignal !== undefined && !(policyOrSignal instanceof AbortSignal)
        ? await api.superviseRun(runId, policyOrSignal, signal)
        : await api.superviseRun(runId, abortSignal)
    applySupervision(result, { force: true })
    return result
  } catch (e) {
    if (isAbortError(e)) return null
    const message = errorMessage(e)
    const code = e instanceof ApiError ? (e.code ?? null) : null

    if (isAuthError(e)) {
      entry.unauthorized = true
      entry.error = message
      entry.errorCode = code
      return null
    }

    if (isNetworkOrTimeoutError(e) || (e instanceof ApiError && e.status === 409)) {
      // Retrieve authoritative state before allowing another activation attempt.
      const reconciled = await loadSupervision(runId, abortSignal)
      if (
        reconciled &&
        (reconciled.status === 'starting' ||
          reconciled.status === 'active' ||
          reconciled.status === 'waiting_for_user')
      ) {
        entry.error = null
        entry.errorCode = null
        return reconciled
      }
      entry.error = message
      entry.errorCode = code
      return reconciled
    }

    entry.error = message
    entry.errorCode = code
    return null
  } finally {
    entry.pending = false
  }
}

export async function retryRunSupervision(runId: string, signal?: AbortSignal): Promise<Supervision | null> {
  if (!runId) return null
  const entry = ensureSupervisionState(runId)
  if (entry.pending) return null

  entry.pending = true
  entry.error = null
  entry.errorCode = null
  entry.unauthorized = false

  try {
    const result = await api.retrySupervision(runId, entry.revision, signal)
    applySupervision(result, { force: true })
    return result
  } catch (e) {
    if (isAbortError(e)) return null
    const message = errorMessage(e)
    const code = e instanceof ApiError ? (e.code ?? null) : null

    if (isAuthError(e)) {
      entry.unauthorized = true
      entry.error = message
      entry.errorCode = code
      return null
    }

    if (isNetworkOrTimeoutError(e) || (e instanceof ApiError && e.status === 409)) {
      const reconciled = await loadSupervision(runId, signal)
      if (
        reconciled &&
        (reconciled.status === 'starting' ||
          reconciled.status === 'active' ||
          reconciled.status === 'waiting_for_user')
      ) {
        entry.error = null
        entry.errorCode = null
        return reconciled
      }
      entry.error = message
      entry.errorCode = code
      return reconciled
    }

    entry.error = message
    entry.errorCode = code
    return null
  } finally {
    entry.pending = false
  }
}

export function resetSupervisionState(): void {
  loadSeqByRun.clear()
  execLoadSeqByRun.clear()
  decisionLoadSeqByRun.clear()
  seenEventsByRun.clear()
  for (const key of Object.keys(byRunId)) {
    delete byRunId[key]
  }
  for (const key of Object.keys(executionByRunId)) {
    delete executionByRunId[key]
  }
  for (const key of Object.keys(decisionsByRunId)) {
    delete decisionsByRunId[key]
  }
  clearRunExecutions()
}

export function useSupervision() {
  return {
    byRunId,
    executionByRunId,
    decisionsByRunId,
    getState: ensureSupervisionState,
    getExecutionState: ensureExecutionState,
    getDecisionsState: ensureDecisionsState,
    applySupervision,
    applyExecution,
    applyDecision,
    handleSupervisionEvent,
    setConnectionState,
    loadSupervision,
    loadExecution,
    loadDecisions,
    syncRunSupervision,
    submitCommand,
    activateSupervision,
    retrySupervision: retryRunSupervision,
    formatSupervisionReason,
  }
}
