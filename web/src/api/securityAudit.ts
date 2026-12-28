import { apiRequest } from './client'
import type { AuditActor } from './auth'

export type SecurityAuditOutcome = 'allowed' | 'denied' | 'failed'

export interface SecurityAuditEvent {
  id: string
  actor: AuditActor
  initiatedBy?: AuditActor | null
  action: string
  resourceType: string
  resourceId: string | null
  outcome: SecurityAuditOutcome
  reasonCode: string | null
  requestId?: string | null
  details?: Record<string, unknown> | null
  createdAt: string
}

export interface SecurityAuditPage {
  items: SecurityAuditEvent[]
  nextCursor: string | null
}

export interface SecurityAuditFilter {
  actorId?: string
  action?: string
  resourceType?: string
  resourceId?: string
  outcome?: SecurityAuditOutcome | ''
  from?: string
  to?: string
  limit?: number
  cursor?: string
}

export async function listSecurityAuditEvents(
  params?: SecurityAuditFilter,
  signal?: AbortSignal,
): Promise<SecurityAuditPage> {
  const search = new URLSearchParams()
  if (params?.actorId?.trim()) search.set('actorId', params.actorId.trim())
  if (params?.action?.trim()) search.set('action', params.action.trim())
  if (params?.resourceType?.trim()) search.set('resourceType', params.resourceType.trim())
  if (params?.resourceId?.trim()) search.set('resourceId', params.resourceId.trim())
  if (params?.outcome) search.set('outcome', params.outcome)
  if (params?.from) search.set('from', params.from)
  if (params?.to) search.set('to', params.to)
  if (params?.limit !== undefined) search.set('limit', String(params.limit))
  if (params?.cursor) search.set('cursor', params.cursor)
  const qs = search.toString()
  const res = await apiRequest<SecurityAuditPage | SecurityAuditEvent[]>(
    'GET',
    `/security/audit${qs ? `?${qs}` : ''}`,
    undefined,
    signal,
  )
  if (Array.isArray(res)) {
    return { items: res, nextCursor: null }
  }
  return {
    items: Array.isArray(res.items) ? res.items : [],
    nextCursor: res.nextCursor ?? null,
  }
}

export const securityAuditApi = {
  listSecurityAuditEvents,
}
