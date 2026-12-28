import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  api,
  ApiError,
  SIGN_IN_HINT,
  type SupervisedExecution,
  type SupervisionEventEnvelope,
  type SupervisionSSEEventType,
  type SupervisorDecision,
} from '@/api/client'
import {
  createDefaultSupervisionConfig,
  validateSupervisionConfigLocally,
} from '@/api/supervision'
import {
  applyDecision,
  applyExecution,
  ensureDecisionsState,
  ensureExecutionState,
  handleSupervisionEvent,
  loadDecisions,
  loadExecution,
  resetSupervisionState,
  submitCommand,
} from '@/composables/useSupervision'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function makeExecution(overrides: Partial<SupervisedExecution> = {}): SupervisedExecution {
  return {
    runId: 'run-500',
    status: 'running',
    revision: 1,
    currentStepId: 'create-pr',
    retryCount: 0,
    loopIteration: 0,
    nextAttemptAt: null,
    allowedCommands: ['stop'],
    intervention: null,
    updatedAt: '2026-12-28T10:00:00Z',
    ...overrides,
  }
}

function makeDecision(overrides: Partial<SupervisorDecision> = {}): SupervisorDecision {
  return {
    id: 'dec-1',
    runId: 'run-500',
    stepId: 'create-pr',
    action: 'retry',
    source: 'default',
    explanation: 'GitHub timed out and no matching PR was found.',
    errorCategory: 'network_timeout',
    outcome: 'succeeded',
    createdAt: '2026-12-28T10:00:00Z',
    ...overrides,
  }
}

beforeEach(() => {
  resetSupervisionState()
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('Supervision shared API contract', () => {
  it('omits supervision on POST /api/chats when disabled and includes it when enabled', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse({ id: 'chat-std' }))
      .mockResolvedValueOnce(
        jsonResponse({
          id: 'chat-sup',
          provider: 'claude',
          runId: null,
          supervision: { enabled: true, configId: 'cfg-1', revision: 1 },
        }),
      )

    await api.createChat('claude', 'Hello')
    const firstBody = JSON.parse(String(fetchSpy.mock.calls[0]?.[1]?.body)) as Record<string, unknown>
    expect(firstBody).toEqual({ provider: 'claude', content: 'Hello' })
    expect(firstBody).not.toHaveProperty('supervision')

    const config = createDefaultSupervisionConfig(true)
    config.instructions = 'Pause on missing approval.'
    const res = await api.createChat('claude', 'Create PR', config)
    const secondBody = JSON.parse(String(fetchSpy.mock.calls[1]?.[1]?.body)) as Record<string, unknown>
    expect(secondBody.supervision).toMatchObject({
      schemaVersion: 1,
      enabled: true,
      instructions: 'Pause on missing approval.',
      retryPolicy: { maxRetries: 3, initialDelaySeconds: 5, backoff: 'exponential' },
    })
    expect(res.supervision).toEqual({ enabled: true, configId: 'cfg-1', revision: 1 })
  })

  it('calls GET/PUT /api/chats/{id}/supervision and POST /api/supervision/validate', async () => {
    const config = createDefaultSupervisionConfig(true)
    const policy = { chatId: 'chat-1', configId: 'cfg-1', revision: 2, config }
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse(policy))
      .mockResolvedValueOnce(jsonResponse({ ...policy, revision: 3 }))
      .mockResolvedValueOnce(
        jsonResponse({
          valid: false,
          errors: [{ path: 'rules[0].condition.field', code: 'UNKNOWN_FIELD', message: 'The selected field is unavailable.' }],
          warnings: [],
        }),
      )

    const fetched = await api.chatSupervision('chat-1')
    expect(fetched.revision).toBe(2)
    expect(fetchSpy).toHaveBeenNthCalledWith(1, '/api/chats/chat-1/supervision', expect.objectContaining({ method: 'GET' }))

    const updated = await api.updateChatSupervision('chat-1', config, 2)
    expect(updated.revision).toBe(3)
    // The backend requires {expectedRevision, config}, not a bare policy.
    expect(fetchSpy).toHaveBeenNthCalledWith(
      2,
      '/api/chats/chat-1/supervision',
      expect.objectContaining({ method: 'PUT', body: JSON.stringify({ expectedRevision: 2, config }) }),
    )

    const validation = await api.validateSupervision(config, 'feature-implementation')
    expect(validation.valid).toBe(false)
    expect(validation.errors[0]?.code).toBe('UNKNOWN_FIELD')
    expect(fetchSpy).toHaveBeenNthCalledWith(
      3,
      '/api/supervision/validate',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ workflowId: 'feature-implementation', config }),
      }),
    )
  })

  it('calls execution, decisions pagination, and command endpoints', async () => {
    const exec = makeExecution({ status: 'paused', revision: 12, allowedCommands: ['resume', 'stop'] })
    const nextExec = makeExecution({ status: 'running', revision: 13, allowedCommands: ['stop'] })
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse(exec))
      .mockResolvedValueOnce(jsonResponse({ items: [makeDecision()], nextCursor: 'cur-2' }))
      .mockResolvedValueOnce(jsonResponse({ accepted: true, requestId: 'req-1', execution: nextExec }, 202))

    const loadedExec = await api.supervisedExecution('run-500')
    expect(loadedExec.revision).toBe(12)

    const page = await api.supervisorDecisions('run-500', { limit: 25, cursor: 'cur-1' })
    expect(page.items).toHaveLength(1)
    expect(page.nextCursor).toBe('cur-2')
    expect(fetchSpy.mock.calls[1]?.[0]).toBe('/api/runs/run-500/supervision/decisions?limit=25&cursor=cur-1')

    const cmdRes = await api.submitExecutionCommand('run-500', {
      command: 'resume',
      expectedRevision: 12,
      requestId: 'req-1',
    })
    expect(cmdRes.accepted).toBe(true)
    expect(cmdRes.execution.revision).toBe(13)
  })

  it('passes chatId and supervisionConfigRevision on POST /api/runs and policy on POST /api/runs/{id}/supervise', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse({ id: 'run-new' }))
      .mockResolvedValueOnce(
        jsonResponse({
          runId: 'run-new',
          sessionId: 'sess-1',
          status: 'starting',
          eligible: false,
          reason: null,
          revision: 1,
          updatedAt: null,
        }, 202),
      )

    await api.startRun('feature-impl', { brief: 'Go' }, undefined, undefined, undefined, undefined, undefined, {
      chatId: 'chat-123',
      supervise: true,
      supervisionConfigRevision: 4,
    })
    const runBody = JSON.parse(String(fetchSpy.mock.calls[0]?.[1]?.body)) as Record<string, unknown>
    expect(runBody.chatId).toBe('chat-123')
    expect(runBody.supervise).toBe(true)
    expect(runBody.supervisionConfigRevision).toBe(4)

    await api.superviseRun('run-new', { chatId: 'chat-123', supervisionConfigRevision: 4 })
    const supBody = JSON.parse(String(fetchSpy.mock.calls[1]?.[1]?.body)) as Record<string, unknown>
    expect(supBody).toEqual({ chatId: 'chat-123', supervisionConfigRevision: 4 })
  })
})

describe('SSE event delivery, revision ordering, deduplication, and command errors', () => {
  it('delivers all supervision SSE event types and disconnected/reconnect lifecycle callbacks', () => {
    type Listener = (event: Event) => void
    class FakeEventSource {
      static CONNECTING = 0
      static OPEN = 1
      static CLOSED = 2
      readyState = FakeEventSource.OPEN
      listeners = new Map<string, Listener[]>()
      constructor(public url: string) {
        lastSource = this
      }
      addEventListener(type: string, fn: Listener) {
        const list = this.listeners.get(type) ?? []
        list.push(fn)
        this.listeners.set(type, list)
      }
      emit(type: string, data?: string) {
        const event = data !== undefined ? new MessageEvent(type, { data }) : new Event(type)
        for (const fn of this.listeners.get(type) ?? []) fn(event)
      }
      close() {}
    }

    let lastSource!: FakeEventSource
    vi.stubGlobal('EventSource', FakeEventSource)

    const received: Array<{ type: SupervisionSSEEventType; envelope: SupervisionEventEnvelope }> = []
    const disconnectedSpy = vi.fn()
    const reconnectSpy = vi.fn()

    const stop = api.watchRun('run-500', {
      snapshot: vi.fn(),
      text: vi.fn(),
      failed: vi.fn(),
      supervisionEvent: (type, envelope) => received.push({ type, envelope }),
      disconnected: disconnectedSpy,
      reconnect: reconnectSpy,
    })

    const env: SupervisionEventEnvelope = {
      eventId: 'evt-1',
      runId: 'run-500',
      revision: 2,
      occurredAt: '2026-12-28T10:00:05Z',
      data: makeExecution({ revision: 2, status: 'retrying' }),
    }
    lastSource.emit('supervision.execution.updated', JSON.stringify(env))
    lastSource.emit(
      'supervision.decision.created',
      JSON.stringify({ ...env, eventId: 'evt-2', data: makeDecision() }),
    )
    lastSource.emit('supervision.retry.scheduled', JSON.stringify({ ...env, eventId: 'evt-3' }))
    lastSource.emit('supervision.intervention.required', JSON.stringify({ ...env, eventId: 'evt-4' }))
    lastSource.emit('supervision.intervention.resolved', JSON.stringify({ ...env, eventId: 'evt-5' }))

    expect(received.map((r) => r.type)).toEqual([
      'supervision.execution.updated',
      'supervision.decision.created',
      'supervision.retry.scheduled',
      'supervision.intervention.required',
      'supervision.intervention.resolved',
    ])

    lastSource.readyState = FakeEventSource.CONNECTING
    lastSource.emit('error')
    expect(disconnectedSpy).toHaveBeenCalledTimes(1)

    lastSource.readyState = FakeEventSource.OPEN
    lastSource.emit('open')
    expect(reconnectSpy).toHaveBeenCalledTimes(1)

    stop()
  })

  it('discards stale execution revisions and deduplicates SSE event IDs and decisions', () => {
    expect(applyExecution(makeExecution({ revision: 5, status: 'retrying' }), { eventId: 'evt-a' })).toBe(true)
    // Duplicate eventId ignored
    expect(applyExecution(makeExecution({ revision: 6, status: 'running' }), { eventId: 'evt-a' })).toBe(false)
    // Stale revision ignored
    expect(applyExecution(makeExecution({ revision: 4, status: 'running' }), { eventId: 'evt-b' })).toBe(false)
    expect(ensureExecutionState('run-500').execution?.revision).toBe(5)

    // Decision deduplication & update in place
    expect(applyDecision(makeDecision({ id: 'd1', outcome: 'pending' }), { eventId: 'evt-d1' })).toBe(true)
    expect(applyDecision(makeDecision({ id: 'd1', outcome: 'succeeded' }), { eventId: 'evt-d1' })).toBe(false)
    expect(applyDecision(makeDecision({ id: 'd1', outcome: 'succeeded' }), { eventId: 'evt-d2' })).toBe(true)
    expect(ensureDecisionsState('run-500').items).toHaveLength(1)
    expect(ensureDecisionsState('run-500').items[0]?.outcome).toBe('succeeded')

    // Partial intervention SSE event updates state cleanly
    handleSupervisionEvent('supervision.intervention.required', {
      eventId: 'evt-int-1',
      runId: 'run-500',
      revision: 6,
      occurredAt: '2026-12-28T10:01:00Z',
      data: {
        intervention: {
          id: 'int-1',
          reason: 'approval_required',
          message: 'Missing required review.',
          availableResolutions: ['recheck_approval'],
          deadlineAt: null,
        },
        allowedCommands: ['resolve', 'stop'],
      },
    })
    expect(ensureExecutionState('run-500').execution?.status).toBe('paused')
    expect(ensureExecutionState('run-500').execution?.intervention?.id).toBe('int-1')
  })

  it('handles 409 STALE_REVISION by refreshing authoritative execution and 401/503 errors with clear guidance', async () => {
    applyExecution(makeExecution({ revision: 10, status: 'paused', allowedCommands: ['resume', 'stop'] }), {
      force: true,
    })

    const fresh = makeExecution({ revision: 12, status: 'running', allowedCommands: ['stop'] })
    vi.spyOn(api, 'submitExecutionCommand').mockRejectedValueOnce(
      new ApiError(409, 'Revision mismatch', 'STALE_REVISION'),
    )
    const loadExecSpy = vi.spyOn(api, 'supervisedExecution').mockResolvedValueOnce(fresh)

    const res = await submitCommand('run-500', { command: 'resume' })
    expect(res).toBeNull()
    expect(loadExecSpy).toHaveBeenCalledWith('run-500', undefined)
    expect(ensureExecutionState('run-500').execution?.revision).toBe(12)
    expect(ensureExecutionState('run-500').staleNotice).toContain('refreshed')

    // 401 unauthorized shows sign-in guidance
    vi.spyOn(api, 'submitExecutionCommand').mockRejectedValueOnce(
      new ApiError(401, 'Unauthorized', 'UNAUTHORIZED'),
    )
    await submitCommand('run-500', { command: 'stop' })
    expect(ensureExecutionState('run-500').unauthorized).toBe(true)
    expect(ensureExecutionState('run-500').commandError).toBe(SIGN_IN_HINT)

    // 503 ENGINE_BUSY reports execution capacity limitation
    vi.spyOn(api, 'submitExecutionCommand').mockRejectedValueOnce(
      new ApiError(503, 'Busy', 'ENGINE_BUSY'),
    )
    await submitCommand('run-500', { command: 'stop' })
    expect(ensureExecutionState('run-500').commandError).toContain('capacity')
  })

  it('treats 404 on loadExecution and loadDecisions as non-error empty state', async () => {
    vi.spyOn(api, 'supervisedExecution').mockRejectedValueOnce(new ApiError(404, 'Not found', 'RUN_NOT_FOUND'))
    vi.spyOn(api, 'supervisorDecisions').mockRejectedValueOnce(new ApiError(404, 'Not found', 'RUN_NOT_FOUND'))

    expect(await loadExecution('run-none')).toBeNull()
    expect(ensureExecutionState('run-none').error).toBeNull()
    expect(ensureExecutionState('run-none').loaded).toBe(true)

    expect(await loadDecisions('run-none')).toEqual([])
    expect(ensureDecisionsState('run-none').error).toBeNull()
  })

  it('rejects unknown fields, unresolved step references, and invalid limits in local validation', () => {
    const config = createDefaultSupervisionConfig(true)
    config.retryPolicy.maxRetries = -1
    config.rules = [
      {
        id: 'r1',
        type: 'if',
        condition: { field: 'shell.exec', operator: 'eq', value: 'rm -rf /' },
        then: [{ action: 'retry' }],
      },
      {
        id: 'r2',
        type: 'if',
        condition: { field: 'steps.missing-step.status', operator: 'eq', value: 'failed' },
        then: [{ action: 'pause' }],
      },
    ]

    const result = validateSupervisionConfigLocally(config, ['build', 'test'])
    expect(result.valid).toBe(false)
    expect(result.errors.some((e) => e.path === 'retryPolicy.maxRetries')).toBe(true)
    expect(result.errors.some((e) => e.code === 'UNKNOWN_FIELD' && e.path === 'rules[0].condition.field')).toBe(true)
    expect(result.errors.some((e) => e.code === 'UNKNOWN_STEP' && e.path === 'rules[1].condition.field')).toBe(true)
  })
})
