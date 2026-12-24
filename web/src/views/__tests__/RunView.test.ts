import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, type Run } from '@/api/client'
import RunView from '@/views/RunView.vue'

function makeRun(overrides: Partial<Run> = {}): Run {
  return {
    id: 'run-signal-1',
    workflow: 'deploy-notify',
    state: 'failed',
    created: '2026-12-17T10:00:00Z',
    brief: 'Ship v2.0',
    signalAllowWrites: true,
    signalGroups: { notify: 'YWJj+123/==' },
    steps: [
      { id: 'build', provider: 'claude', needs: [] },
      { id: 'notify', provider: 'signal', action: 'send', groupId: '{{ input.group_id }}', message: 'Shipped', needs: ['build'] },
      { id: 'audit', provider: 'github', action: 'create_issue', needs: ['notify'] },
    ],
    attempts: [
      {
        step: 0,
        state: 'succeeded',
        output: 'Build green',
        error: '',
        startedAt: '2026-12-17T10:00:00Z',
        finishedAt: '2026-12-17T10:00:05Z',
        durationMs: 5000,
      },
      {
        step: 1,
        state: 'succeeded',
        output: JSON.stringify({ timestamp: 1781600000000, target: 'group', dryRun: false }),
        error: '',
        startedAt: '2026-12-17T10:00:05Z',
        finishedAt: '2026-12-17T10:00:06Z',
        durationMs: 1000,
      },
      {
        step: 2,
        state: 'failed',
        output: '',
        error: 'GitHub API error',
        startedAt: '2026-12-17T10:00:06Z',
        finishedAt: '2026-12-17T10:00:07Z',
        durationMs: 1000,
      },
    ],
    blocked: [],
    continuable: [],
    stale: [],
    ...overrides,
  }
}

function mountRunView(initialRun: Run) {
  vi.spyOn(api, 'estimates').mockResolvedValue({ steps: {} })
  vi.spyOn(api, 'watchRun').mockImplementation((_id, handlers) => {
    handlers.snapshot(structuredClone(initialRun))
    return vi.fn()
  })

  return mount(RunView, {
    attachTo: document.body,
    props: { id: initialRun.id },
    global: {
      stubs: {
        Teleport: true,
        RouterLink: { template: '<a><slot /></a>' },
        PipelineGraph: { template: '<div data-testid="pipeline-graph-stub" />' },
      },
    },
  })
}

// The views now load runtime info, the model catalog and supervision state;
// stub them so the tests never reach the network.
beforeEach(() => {
  vi.spyOn(api, 'info').mockResolvedValue({ live: false, fullAccess: false, providers: [] })
  vi.spyOn(api, 'models').mockResolvedValue([])
  vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
  vi.spyOn(api, 'supervision').mockRejectedValue(new Error('not stubbed'))
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('RunView Signal resend confirmation and delivery status', () => {
  it('enforces accessible confirmation on Inspector retry control, cancels without sending, restores focus, and confirms resendSignal=true', async () => {
    const retrySpy = vi.spyOn(api, 'retryRun').mockResolvedValue(undefined)
    const wrapper = mountRunView(makeRun())
    await flushPromises()

    // Select the Signal step in Inspector
    await wrapper.get('[data-testid="rail-step-notify"]').trigger('click')
    await flushPromises()

    // Delivery status clearly shows Accepted by daemon without implying receipt by every member
    const status = wrapper.get('[data-testid="inspector-signal-status"]')
    expect(status.attributes('data-delivery-state')).toBe('accepted')
    expect(status.text()).toContain('Accepted by daemon')
    expect(status.text()).toContain('does not guarantee receipt by every group member')

    // Click Inspector retry button
    const retryBtn = wrapper.get('[data-testid="inspector-step-retry"]')
    ;(retryBtn.element as HTMLButtonElement).focus()
    await retryBtn.trigger('click')
    await flushPromises()

    // Confirmation dialog opens; NO retry request was issued yet
    const dialog = wrapper.get('[data-testid="confirm-dialog"]')
    expect((dialog.element as HTMLDialogElement).open).toBe(true)
    expect(dialog.text()).toContain('Retry Signal notification?')
    expect(dialog.text()).toContain('duplicate message')
    expect(retrySpy).not.toHaveBeenCalled()

    // Focus moved inside dialog to Cancel button
    const cancelBtn = wrapper.get('[data-testid="confirm-dialog-cancel"]')
    expect(document.activeElement).toBe(cancelBtn.element)

    // Cancel closes dialog without calling API and restores focus to trigger button
    await cancelBtn.trigger('click')
    await flushPromises()
    expect((dialog.element as HTMLDialogElement).open).toBe(false)
    expect(retrySpy).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(retryBtn.element)

    // Open again and explicitly confirm resend
    await retryBtn.trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()

    expect(retrySpy).toHaveBeenCalledTimes(1)
    expect(retrySpy).toHaveBeenCalledWith('run-signal-1', 'notify', true)
    expect((dialog.element as HTMLDialogElement).open).toBe(false)

    wrapper.unmount()
  })

  it('enforces confirmation on Timeline (StepList) retry control for unknown delivery, announces alert, and restores focus on cancel', async () => {
    const retrySpy = vi.spyOn(api, 'retryRun').mockResolvedValue(undefined)
    const unknownRun = makeRun({
      attempts: [
        { step: 0, state: 'succeeded', output: 'Build green', error: '' },
        {
          step: 1,
          state: 'failed',
          output: '',
          error: 'Signal daemon timed out before confirming delivery.',
          deliveryUnknown: true,
        },
      ],
      blocked: ['audit'],
    })
    const wrapper = mountRunView(unknownRun)
    await flushPromises()

    // Inspector view ALSO announces unknown delivery with role="alert"
    const inspectorUnknown = wrapper.get('[data-testid="inspector-delivery-unknown"]')
    expect(inspectorUnknown.attributes('role')).toBe('alert')
    expect(inspectorUnknown.text()).toContain('Delivery not confirmed')
    expect(inspectorUnknown.text()).toContain('duplicate message')

    // Switch to Timeline view
    await wrapper.get('[data-testid="run-view-timeline"]').trigger('click')
    await flushPromises()

    const stepUnknown = wrapper.get('[data-testid="step-delivery-unknown-notify"]')
    expect(stepUnknown.attributes('role')).toBe('alert')
    expect(stepUnknown.text()).toContain('Delivery not confirmed')
    expect(stepUnknown.text()).toContain('duplicate message')

    // Click Timeline retry control
    const timelineRetryBtn = wrapper.get('[data-testid="step-retry-notify"]')
    ;(timelineRetryBtn.element as HTMLButtonElement).focus()
    await timelineRetryBtn.trigger('click')
    await flushPromises()

    const dialog = wrapper.get('[data-testid="confirm-dialog"]')
    expect((dialog.element as HTMLDialogElement).open).toBe(true)
    expect(dialog.text()).toContain('delivery could not be confirmed')
    expect(retrySpy).not.toHaveBeenCalled()

    // Cancel via Escape restores focus and sends nothing
    await dialog.trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect((dialog.element as HTMLDialogElement).open).toBe(false)
    expect(retrySpy).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(timelineRetryBtn.element)

    // Confirm sends resendSignal=true
    await timelineRetryBtn.trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(retrySpy).toHaveBeenCalledTimes(1)
    expect(retrySpy).toHaveBeenCalledWith('run-signal-1', 'notify', true)

    wrapper.unmount()
  })

  it('prevents duplicate submissions while a confirmed resend is in flight', async () => {
    let resolveRetry!: () => void
    const retrySpy = vi.spyOn(api, 'retryRun').mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveRetry = resolve
        }),
    )
    const wrapper = mountRunView(makeRun())
    await flushPromises()

    await wrapper.get('[data-testid="rail-step-notify"]').trigger('click')
    await wrapper.get('[data-testid="inspector-step-retry"]').trigger('click')
    await flushPromises()

    const confirmBtn = wrapper.get('[data-testid="confirm-dialog-confirm"]')
    await confirmBtn.trigger('click')
    await confirmBtn.trigger('click')

    expect(retrySpy).toHaveBeenCalledTimes(1)
    expect((confirmBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect(confirmBtn.attributes('aria-busy')).toBe('true')

    resolveRetry()
    await flushPromises()
    expect((wrapper.get('[data-testid="confirm-dialog"]').element as HTMLDialogElement).open).toBe(false)

    wrapper.unmount()
  })

  it('handles HTTP 409 resend-confirmation responses consistently on step retry and displays 409 alerts on run retry', async () => {
    // Case 1: server returns 409 requiring confirmation even when client attempted without resendSignal=true
    const retrySpy = vi
      .spyOn(api, 'retryRun')
      .mockRejectedValueOnce(
        new ApiError(
          409,
          'Signal step "notify" already sent its message; retrying it could deliver the message twice. Check the group, then confirm the resend to send it again',
        ),
      )
      .mockResolvedValueOnce(undefined)

    // Simulate stale client state where attempt output wasn't yet flagged as live sent
    const staleClientRun = makeRun({
      attempts: [
        { step: 0, state: 'succeeded', output: 'Build green', error: '' },
        { step: 1, state: 'failed', output: '', error: 'Connection interrupted' },
      ],
    })
    const wrapper = mountRunView(staleClientRun)
    await flushPromises()

    await wrapper.get('[data-testid="rail-step-notify"]').trigger('click')
    await wrapper.get('[data-testid="inspector-step-retry"]').trigger('click')
    await flushPromises()

    // First call did NOT include resendSignal=true; 409 opened the confirmation dialog instead of silently resending
    expect(retrySpy).toHaveBeenNthCalledWith(1, 'run-signal-1', 'notify')
    const dialog = wrapper.get('[data-testid="confirm-dialog"]')
    expect((dialog.element as HTMLDialogElement).open).toBe(true)
    expect(dialog.text()).toContain('deliver the message twice')
    expect(wrapper.find('[data-testid="run-action-error"]').exists()).toBe(false)

    // Confirming sends resendSignal=true
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(retrySpy).toHaveBeenNthCalledWith(2, 'run-signal-1', 'notify', true)

    // Case 2: whole-run retry returns HTTP 409 -> displays accessible alert and never auto-resends
    retrySpy.mockRejectedValueOnce(
      new ApiError(
        409,
        'Signal step "notify" may already have sent its message; check the group, then retry that step on its own if it should be sent again',
      ),
    )
    await wrapper.get('[data-testid="run-retry"]').trigger('click')
    await flushPromises()

    const alert = wrapper.get('[data-testid="run-action-error"]')
    expect(alert.attributes('role')).toBe('alert')
    expect(alert.text()).toContain('may already have sent its message')
    expect(retrySpy).toHaveBeenCalledTimes(3)

    wrapper.unmount()
  })

  it('distinguishes Preview, Failed, and Unavailable Signal outcomes and skips confirmation for previews and non-Signal steps', async () => {
    const retrySpy = vi.spyOn(api, 'retryRun').mockResolvedValue(undefined)

    // Preview Signal step
    const previewRun = makeRun({
      signalAllowWrites: false,
      attempts: [
        { step: 0, state: 'succeeded', output: 'Build green', error: '' },
        { step: 1, state: 'succeeded', output: JSON.stringify({ timestamp: 0, target: 'group', dryRun: true }), error: '' },
        { step: 2, state: 'failed', output: '', error: 'GitHub API error' },
      ],
    })
    const previewWrapper = mountRunView(previewRun)
    await flushPromises()

    await previewWrapper.get('[data-testid="rail-step-notify"]').trigger('click')
    const previewStatus = previewWrapper.get('[data-testid="inspector-signal-status"]')
    expect(previewStatus.attributes('data-delivery-state')).toBe('preview')
    expect(previewStatus.text()).toContain('No message was sent')

    // Retrying a preview step does not require resend confirmation
    await previewWrapper.get('[data-testid="inspector-step-retry"]').trigger('click')
    await flushPromises()
    expect((previewWrapper.get('[data-testid="confirm-dialog"]').element as HTMLDialogElement).open).toBe(false)
    expect(retrySpy).toHaveBeenCalledWith('run-signal-1', 'notify')

    // Retrying a non-Signal (GitHub) step does not trigger Signal confirmation
    await previewWrapper.get('[data-testid="rail-step-audit"]').trigger('click')
    await previewWrapper.get('[data-testid="inspector-step-retry"]').trigger('click')
    await flushPromises()
    expect(retrySpy).toHaveBeenCalledWith('run-signal-1', 'audit')
    previewWrapper.unmount()

    // Unavailable Signal failure
    const unavailableRun = makeRun({
      attempts: [
        { step: 0, state: 'succeeded', output: 'Build green', error: '' },
        { step: 1, state: 'failed', output: '', error: 'Signal daemon is unreachable at SIGNAL_CLI_URL' },
      ],
    })
    const unavailWrapper = mountRunView(unavailableRun)
    await flushPromises()
    await unavailWrapper.get('[data-testid="rail-step-notify"]').trigger('click')
    expect(unavailWrapper.get('[data-testid="inspector-signal-status"]').attributes('data-delivery-state')).toBe('unavailable')
    expect(unavailWrapper.get('[data-testid="inspector-signal-status"]').text()).toContain('configuration or daemon connection')
    unavailWrapper.unmount()

    // Definite delivery failure
    const failedRun = makeRun({
      attempts: [
        { step: 0, state: 'succeeded', output: 'Build green', error: '' },
        { step: 1, state: 'failed', output: '', error: 'Signal rejected recipient' },
      ],
    })
    const failedWrapper = mountRunView(failedRun)
    await flushPromises()
    await failedWrapper.get('[data-testid="rail-step-notify"]').trigger('click')
    expect(failedWrapper.get('[data-testid="inspector-signal-status"]').attributes('data-delivery-state')).toBe('failed')
    expect(failedWrapper.get('[data-testid="inspector-signal-status"]').text()).toContain('Delivery failed')
    failedWrapper.unmount()
  })

  it('enforces confirmation when retrying a failed uncertain Signal step while the run is still running', async () => {
    const retrySpy = vi.spyOn(api, 'retryRun').mockResolvedValue(undefined)
    const activeRun = makeRun({
      state: 'running',
      attempts: [
        { step: 0, state: 'succeeded', output: 'Build green', error: '' },
        { step: 1, state: 'failed', output: '', error: 'Timed out', deliveryUnknown: true },
        { step: 2, state: 'running', output: 'Working…', error: '' },
      ],
    })
    const wrapper = mountRunView(activeRun)
    await flushPromises()

    await wrapper.get('[data-testid="rail-step-notify"]').trigger('click')
    await wrapper.get('[data-testid="inspector-step-retry"]').trigger('click')
    await flushPromises()

    expect((wrapper.get('[data-testid="confirm-dialog"]').element as HTMLDialogElement).open).toBe(true)
    expect(retrySpy).not.toHaveBeenCalled()

    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(retrySpy).toHaveBeenCalledWith('run-signal-1', 'notify', true)

    wrapper.unmount()
  })
})
