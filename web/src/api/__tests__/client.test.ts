import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  api,
  ApiError,
  asksForSignalGroup,
  isSignalGroupTemplate,
  isSignalResendConflict,
  isSignalStep,
  signalActionLabel,
  signalDeliveryOutcome,
  signalResendRisk,
  signalResendWarning,
  writesToSignal,
  type Step,
} from '@/api/client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('Signal step helpers', () => {
  it('identifies signal steps and formats action labels', () => {
    const step: Step = { id: 'notify', provider: 'signal', action: 'send', needs: [] }
    expect(isSignalStep(step)).toBe(true)
    expect(signalActionLabel(step)).toBe('Send message')
    expect(writesToSignal(step)).toBe(true)

    const unknownAction: Step = { id: 'custom', provider: 'signal', action: 'ping', needs: [] }
    expect(signalActionLabel(unknownAction)).toBe('ping')
    expect(writesToSignal(unknownAction)).toBe(false)

    const aiStep: Step = { id: 'draft', provider: 'claude', needs: [] }
    expect(isSignalStep(aiStep)).toBe(false)
    expect(writesToSignal(aiStep)).toBe(false)
  })

  it('distinguishes runtime group selection from static group and direct recipient steps', () => {
    expect(isSignalGroupTemplate('{{ input.group_id }}')).toBe(true)
    expect(isSignalGroupTemplate('YWJjZA==')).toBe(false)
    // Matches the backend: only the input.group_id placeholder asks at run start.
    expect(isSignalGroupTemplate('{{input.group_id}}')).toBe(true)
    expect(isSignalGroupTemplate('{{ steps.report.output }}')).toBe(false)
    expect(isSignalGroupTemplate(' {{ input.group_id }}')).toBe(false)

    // Template group_id requires runtime selection
    expect(
      asksForSignalGroup({
        id: 'notify',
        provider: 'signal',
        action: 'send',
        groupId: '{{ input.group_id }}',
        needs: [],
      }),
    ).toBe(true)

    // Missing groupId and recipient requires runtime selection
    expect(
      asksForSignalGroup({
        id: 'notify',
        provider: 'signal',
        action: 'send',
        needs: [],
      }),
    ).toBe(true)

    // Static base64 group ID does NOT require runtime picker
    expect(
      asksForSignalGroup({
        id: 'notify',
        provider: 'signal',
        action: 'send',
        groupId: 'YWJj+123/==',
        needs: [],
      }),
    ).toBe(false)

    // Direct recipient does NOT require runtime picker
    expect(
      asksForSignalGroup({
        id: 'notify',
        provider: 'signal',
        action: 'send',
        recipient: '+15559876543',
        needs: [],
      }),
    ).toBe(false)
  })
})

describe('Signal API client methods', () => {
  it('calls GET /api/integrations/signal/status', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      jsonResponse({
        configured: true,
        reachable: true,
        account: '+••••4567',
        liveWritesEnabled: true,
      }),
    )

    const status = await api.signalStatus()
    expect(status).toEqual({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })
    expect(fetchSpy).toHaveBeenCalledWith('/api/integrations/signal/status', {
      method: 'GET',
      headers: undefined,
      body: undefined,
    })
  })

  it('calls GET /api/integrations/signal/groups and preserves opaque base64 IDs', async () => {
    const groups = [
      { id: 'YWJj+123/==', name: 'Engineering' },
      { id: 'ZGVmZw==', name: 'Operations' },
    ]
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(jsonResponse(groups))

    const result = await api.signalGroups()
    expect(result).toEqual(groups)
    expect(fetchSpy).toHaveBeenCalledWith('/api/integrations/signal/groups', {
      method: 'GET',
      headers: undefined,
      body: undefined,
    })
  })

  it('calls POST /api/integrations/signal/test defaulting allowWrites to false', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      jsonResponse({ timestamp: 0, target: 'YWJjZA==', dryRun: true }),
    )

    const result = await api.signalTest({ groupId: 'YWJjZA==' })
    expect(result).toEqual({ timestamp: 0, target: 'YWJjZA==', dryRun: true })
    expect(fetchSpy).toHaveBeenCalledWith('/api/integrations/signal/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ groupId: 'YWJjZA==', allowWrites: false }),
    })
  })

  it('surfaces ApiError status and sanitized backend error message', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      jsonResponse({ error: 'Daemon request timed out; delivery could not be confirmed.' }, 504),
    )

    await expect(api.signalTest({ groupId: 'YWJjZA==', allowWrites: true })).rejects.toMatchObject({
      status: 504,
      message: 'Daemon request timed out; delivery could not be confirmed.',
    })
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      jsonResponse({ error: 'Signal is unavailable.' }, 503),
    )
    await expect(api.signalStatus()).rejects.toBeInstanceOf(ApiError)
  })

  it('extends startRun with signalGroups and signalAllowWrites only when provided', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse({ id: 'run-1' }))
      .mockResolvedValueOnce(jsonResponse({ id: 'run-2' }))

    // Non-Signal workflow omits Signal fields completely
    await api.startRun('plain-wf', { brief: 'hello' })
    const firstBody = JSON.parse(String(fetchSpy.mock.calls[0]?.[1]?.body)) as Record<string, unknown>
    expect(firstBody).not.toHaveProperty('signalGroups')
    expect(firstBody).not.toHaveProperty('signalAllowWrites')

    // Signal workflow includes exact group IDs and explicit write flag
    await api.startRun('signal-wf', { brief: 'deploy' }, undefined, undefined, undefined, {
      signalGroups: { notify: 'YWJj+123/==' },
      signalAllowWrites: true,
    })
    const secondBody = JSON.parse(String(fetchSpy.mock.calls[1]?.[1]?.body)) as Record<string, unknown>
    expect(secondBody.signalGroups).toEqual({ notify: 'YWJj+123/==' })
    expect(secondBody.signalAllowWrites).toBe(true)
  })
})

describe('Signal resend safety', () => {
  const steps: Step[] = [
    { id: 'report', provider: 'bot', prompt: 'x', needs: [] } as unknown as Step,
    { id: 'notify', provider: 'signal', action: 'send', message: 'hi', needs: [] } as unknown as Step,
  ]
  const attempt = (state: string, output: string, deliveryUnknown = false) =>
    ({ step: 1, state, output, error: '', deliveryUnknown }) as never

  it('flags sent and unconfirmed Signal sends, not previews or other steps', () => {
    expect(signalResendRisk({ steps, attempts: [attempt('succeeded', '{"timestamp":1,"target":"group","dryRun":false}')] }, 'notify')).toBe('sent')
    expect(signalResendRisk({ steps, attempts: [attempt('failed', '', true)] }, 'notify')).toBe('unknown')
    expect(signalResendRisk({ steps, attempts: [attempt('succeeded', '{"timestamp":0,"target":"group","dryRun":true}')] }, 'notify')).toBeNull()
    expect(signalResendRisk({ steps, attempts: [attempt('failed', '')] }, 'notify')).toBeNull()
    expect(signalResendRisk({ steps, attempts: [] }, 'notify')).toBeNull()
    expect(signalResendRisk({ steps, attempts: [] }, 'report')).toBeNull()
    expect(signalResendWarning('notify', 'unknown')).toContain('second time')
  })

  it('sends resendSignal only when confirmed', async () => {
    const fetchMock = vi.fn().mockImplementation(async () => new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)
    await api.retryRun('r1', 'notify')
    await api.retryRun('r1', 'notify', true)
    expect(fetchMock.mock.calls[0]![0]).toBe('/api/runs/r1/retry?step=notify')
    expect(fetchMock.mock.calls[1]![0]).toBe('/api/runs/r1/retry?step=notify&resendSignal=true')
  })

  it('classifies preview, accepted, failed, unknown, and unavailable Signal delivery outcomes', () => {
    const signalStep = steps[1]!
    const aiStep = steps[0]!

    expect(signalDeliveryOutcome(aiStep, attempt('succeeded', 'ok'))).toBeNull()
    expect(signalDeliveryOutcome(signalStep, attempt('succeeded', '{"timestamp":0,"target":"group","dryRun":true}'))).toMatchObject({
      state: 'preview',
      label: 'Preview',
    })
    expect(
      signalDeliveryOutcome(signalStep, attempt('succeeded', '{"timestamp":1781600000000,"target":"group","dryRun":false}')),
    ).toMatchObject({
      state: 'accepted',
      label: 'Accepted by daemon',
      timestamp: 1781600000000,
    })
    expect(signalDeliveryOutcome(signalStep, attempt('failed', '', true))).toMatchObject({
      state: 'unknown',
      label: 'Delivery not confirmed',
    })
    expect(
      signalDeliveryOutcome(signalStep, { step: 1, state: 'failed', output: '', error: 'Signal daemon unreachable at SIGNAL_CLI_URL' }),
    ).toMatchObject({
      state: 'unavailable',
      label: 'Signal unavailable',
    })
    expect(
      signalDeliveryOutcome(signalStep, { step: 1, state: 'failed', output: '', error: 'Group rejected message' }),
    ).toMatchObject({
      state: 'failed',
      label: 'Delivery failed',
    })
  })

  it('matches the backend partial-delivery, unavailable and resend-conflict wording', () => {
    const signalStep = steps[1]!
    // signalOutput from internal/domain/services/signal_steps.go with Failed > 0.
    expect(
      signalDeliveryOutcome(
        signalStep,
        attempt('succeeded', '{"timestamp":1781600000000,"target":"group","dryRun":false,"recipients":5,"failed":2}'),
      ),
    ).toMatchObject({ state: 'accepted', label: 'Partially delivered', timestamp: 1781600000000 })
    expect(
      signalDeliveryOutcome(signalStep, attempt('succeeded', '{"timestamp":1781600000000,"target":"group","dryRun":false,"recipients":5,"failed":2}'))!
        .detail,
    ).toContain('2 of 5')
    // entity.ErrSignalUnavailable as wrapped by the adapter.
    expect(
      signalDeliveryOutcome(signalStep, {
        step: 1,
        state: 'failed',
        output: '',
        error: 'signal unavailable: the signal-cli daemon cannot be reached; check that it is running and SIGNAL_CLI_URL',
      }),
    ).toMatchObject({ state: 'unavailable' })
    // entity.ErrSignalResendUnconfirmed as returned with HTTP 409.
    const backend409 = new ApiError(
      409,
      'action unavailable in this run state: confirm sending the Signal message again: Signal step "notify" may already have sent its message; retrying it could deliver the message twice. Check the group, then confirm the resend to send it again',
    )
    expect(isSignalResendConflict(backend409, signalStep)).toBe(true)
  })

  it('detects HTTP 409 Signal resend confirmation conflicts only for Signal steps', () => {
    const signalStep = steps[1]!
    const aiStep = steps[0]!
    const resendConflict = new ApiError(
      409,
      'Signal step "notify" already sent its message; confirm the resend to send it again',
    )
    expect(isSignalResendConflict(resendConflict, signalStep)).toBe(true)
    expect(isSignalResendConflict(resendConflict, aiStep)).toBe(false)
    expect(isSignalResendConflict(new ApiError(409, 'run is already running'), signalStep)).toBe(false)
    expect(isSignalResendConflict(new ApiError(503, 'Signal unavailable'), signalStep)).toBe(false)
  })
})
