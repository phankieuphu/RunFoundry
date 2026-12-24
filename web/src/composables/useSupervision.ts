import { reactive } from 'vue'
import { api, ApiError, errorMessage, type Supervision, type SupervisionStatus } from '@/api/client'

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

const byRunId = reactive<Record<string, SupervisionState>>({})
const loadSeqByRun = new Map<string, number>()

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

/**
 * Applies a server Supervision payload to the store.
 * Outdated SSE revisions are ignored unless `force` is true (authoritative REST response).
 */
export function applySupervision(data: Supervision, options?: { force?: boolean }): boolean {
  const entry = ensureSupervisionState(data.runId)
  const force = options?.force === true

  if (!force && entry.loaded) {
    if (data.revision < entry.revision) return false
    if (entry.revision > 0 && data.revision === entry.revision) return false
  }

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

export async function activateSupervision(runId: string, signal?: AbortSignal): Promise<Supervision | null> {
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

  entry.pending = true
  entry.error = null
  entry.errorCode = null
  entry.unauthorized = false

  try {
    const result = await api.superviseRun(runId, signal)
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
      const reconciled = await loadSupervision(runId, signal)
      if (reconciled && (reconciled.status === 'starting' || reconciled.status === 'active' || reconciled.status === 'waiting_for_user')) {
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
      if (reconciled && (reconciled.status === 'starting' || reconciled.status === 'active' || reconciled.status === 'waiting_for_user')) {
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
  for (const key of Object.keys(byRunId)) {
    delete byRunId[key]
  }
}

export function useSupervision() {
  return {
    byRunId,
    getState: ensureSupervisionState,
    applySupervision,
    loadSupervision,
    activateSupervision,
    retrySupervision: retryRunSupervision,
    formatSupervisionReason,
  }
}
