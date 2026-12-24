import { apiRequest } from './client'

export type SupervisionStatus =
  | 'inactive'
  | 'starting'
  | 'active'
  | 'waiting_for_user'
  | 'completed'
  | 'failed'

export interface Supervision {
  runId: string
  sessionId: string | null
  status: SupervisionStatus
  eligible: boolean
  reason: string | null
  revision: number
  updatedAt: string | null
  errorCode?: string
}

export interface SupervisionRetryRequest {
  expectedRevision: number
}

export function getSupervision(runId: string, signal?: AbortSignal): Promise<Supervision> {
  return apiRequest<Supervision>('GET', `/runs/${encodeURIComponent(runId)}/supervision`, undefined, signal)
}

export function superviseRun(runId: string, signal?: AbortSignal): Promise<Supervision> {
  return apiRequest<Supervision>('POST', `/runs/${encodeURIComponent(runId)}/supervise`, {}, signal)
}

export function retrySupervision(
  runId: string,
  expectedRevision: number,
  signal?: AbortSignal,
): Promise<Supervision> {
  const body: SupervisionRetryRequest = { expectedRevision }
  return apiRequest<Supervision>('POST', `/runs/${encodeURIComponent(runId)}/supervision/retry`, body, signal)
}

export const supervisionApi = {
  getSupervision,
  superviseRun,
  retrySupervision,
}
