import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '@/api/client'
import { modelsApi } from '@/api/models'
import { supervisionApi, type Supervision } from '@/api/supervision'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('Models and preferences API contract', () => {
  it('calls GET /api/models and returns the models array', async () => {
    const models = [
      {
        id: 'claude:opus',
        name: 'Claude Opus',
        provider: 'claude',
        available: true,
        isDefault: true,
        capabilities: ['chat', 'run'],
      },
      {
        id: 'claude:sonnet',
        name: 'Claude Sonnet',
        provider: 'claude',
        available: true,
        isDefault: false,
        capabilities: ['chat', 'run'],
      },
    ]
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(jsonResponse({ models }))

    const result = await modelsApi.getModels()
    expect(result).toEqual(models)
    expect(fetchSpy).toHaveBeenCalledWith('/api/models', {
      method: 'GET',
      headers: undefined,
      body: undefined,
    })
  })

  it('calls GET and PUT /api/preferences/model and preserves structured ApiError codes', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse({ modelId: 'claude:opus', updatedAt: '2026-12-24T08:00:00Z' }))
      .mockResolvedValueOnce(jsonResponse({ modelId: 'claude:sonnet', updatedAt: '2026-12-24T08:05:00Z' }))
      .mockResolvedValueOnce(
        jsonResponse({ error: 'The selected model is unavailable.', code: 'MODEL_UNAVAILABLE', requestId: 'req-1' }, 422),
      )

    const pref = await api.modelPreference()
    expect(pref).toEqual({ modelId: 'claude:opus', updatedAt: '2026-12-24T08:00:00Z' })

    const updated = await api.setModelPreference('claude:sonnet')
    expect(updated).toEqual({ modelId: 'claude:sonnet', updatedAt: '2026-12-24T08:05:00Z' })
    expect(fetchSpy).toHaveBeenNthCalledWith(2, '/api/preferences/model', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ modelId: 'claude:sonnet' }),
    })

    await expect(api.setModelPreference('claude:broken')).rejects.toMatchObject({
      status: 422,
      message: 'The selected model is unavailable.',
      code: 'MODEL_UNAVAILABLE',
      requestId: 'req-1',
    })
  })

  it('extends POST /api/runs with optional modelId only when provided', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse({ id: 'run-1' }))
      .mockResolvedValueOnce(
        jsonResponse({
          id: 'run-2',
          selectedModelId: 'claude:opus',
          effectiveModels: { planning: 'claude:opus' },
        }),
      )

    await api.startRun('feature-impl', { brief: 'Hello' })
    const firstBody = JSON.parse(String(fetchSpy.mock.calls[0]?.[1]?.body)) as Record<string, unknown>
    expect(firstBody).not.toHaveProperty('modelId')

    const created = await api.startRun('feature-impl', { brief: 'Hello' }, undefined, undefined, undefined, undefined, undefined, {
      modelId: 'claude:opus',
      supervise: false,
    })
    const secondBody = JSON.parse(String(fetchSpy.mock.calls[1]?.[1]?.body)) as Record<string, unknown>
    expect(secondBody.modelId).toBe('claude:opus')
    expect(secondBody.supervise).toBe(false)
    expect(created.selectedModelId).toBe('claude:opus')
  })
})

describe('Supervision API contract and SSE handling', () => {
  const activePayload: Supervision = {
    runId: 'run-1042',
    sessionId: 'cde76dc9-441e-4858-8b80-12cb70d7d203',
    status: 'starting',
    eligible: false,
    reason: 'ALREADY_REQUESTED',
    revision: 1,
    updatedAt: '2026-12-24T08:10:00Z',
  }

  it('parses 202 Accepted JSON responses from POST /api/runs/{id}/supervise and retry', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse(activePayload, 202))
      .mockResolvedValueOnce(jsonResponse({ ...activePayload, status: 'active', revision: 2 }, 200))
      .mockResolvedValueOnce(jsonResponse({ ...activePayload, status: 'starting', revision: 4 }, 202))
      .mockResolvedValueOnce(jsonResponse({ error: 'This run has already completed.', code: 'RUN_NOT_ELIGIBLE' }, 409))

    const started = await supervisionApi.superviseRun('run-1042')
    expect(started).toEqual(activePayload)
    expect(fetchSpy).toHaveBeenNthCalledWith(1, '/api/runs/run-1042/supervise', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({}),
    })

    const repeated = await api.superviseRun('run-1042')
    expect(repeated.status).toBe('active')
    expect(repeated.revision).toBe(2)

    const retried = await supervisionApi.retrySupervision('run-1042', 3)
    expect(retried.revision).toBe(4)
    expect(fetchSpy).toHaveBeenNthCalledWith(3, '/api/runs/run-1042/supervision/retry', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ expectedRevision: 3 }),
    })

    await expect(api.superviseRun('run-done')).rejects.toBeInstanceOf(ApiError)
  })

  it('calls GET /api/runs/{id}/supervision and GET /api/info with fullAccess', async () => {
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse({ ...activePayload, status: 'active', revision: 2 }))
      .mockResolvedValueOnce(jsonResponse({ live: true, fullAccess: true, providers: ['claude', 'codex'] }))

    const sup = await api.supervision('run-1042')
    expect(sup.status).toBe('active')
    const info = await api.info()
    expect(info.fullAccess).toBe(true)
    expect(info.live).toBe(true)
  })

  it('delivers supervision.updated SSE events and fires reconnect handler after transient disconnect', () => {
    type Listener = (event: Event) => void
    class FakeEventSource {
      static CONNECTING = 0
      static OPEN = 1
      static CLOSED = 2
      readyState = FakeEventSource.OPEN
      listeners = new Map<string, Listener[]>()
      closed = false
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
      close() {
        this.closed = true
      }
    }

    let lastSource!: FakeEventSource
    vi.stubGlobal('EventSource', FakeEventSource)

    const supervisionSpy = vi.fn()
    const reconnectSpy = vi.fn()
    const failedSpy = vi.fn()

    const stop = api.watchRun('run-1042', {
      snapshot: vi.fn(),
      text: vi.fn(),
      supervision: supervisionSpy,
      reconnect: reconnectSpy,
      failed: failedSpy,
    })

    // Initial open should NOT trigger reconnect.
    lastSource.emit('open')
    expect(reconnectSpy).not.toHaveBeenCalled()

    // Live supervision.updated SSE event.
    lastSource.emit('supervision.updated', JSON.stringify(activePayload))
    expect(supervisionSpy).toHaveBeenCalledWith(activePayload)

    // Transient disconnect (CONNECTING) followed by open triggers reconnect reconciliation.
    lastSource.readyState = FakeEventSource.CONNECTING
    lastSource.emit('error')
    expect(failedSpy).not.toHaveBeenCalled()

    lastSource.readyState = FakeEventSource.OPEN
    lastSource.emit('open')
    expect(reconnectSpy).toHaveBeenCalledTimes(1)

    stop()
    expect(lastSource.closed).toBe(true)
  })
})
