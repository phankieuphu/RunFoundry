import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, type ExecutionStatus, type SupervisedExecution, type SupervisorDecision } from '@/api/client'
import ExecutionControls from '@/components/supervision/ExecutionControls.vue'
import ExecutionStatusBadge from '@/components/supervision/ExecutionStatusBadge.vue'
import InterventionPanel from '@/components/supervision/InterventionPanel.vue'
import SupervisorTimeline from '@/components/supervision/SupervisorTimeline.vue'
import {
  applyDecision,
  applyExecution,
  loadDecisions,
  resetSupervisionState,
  setConnectionState,
} from '@/composables/useSupervision'

function makeExecution(overrides: Partial<SupervisedExecution> = {}): SupervisedExecution {
  return {
    runId: 'run-700',
    status: 'retrying',
    revision: 4,
    currentStepId: 'create-pr',
    retryCount: 2,
    loopIteration: 3,
    nextAttemptAt: new Date(Date.now() + 15_000).toISOString(),
    allowedCommands: ['stop'],
    intervention: null,
    updatedAt: '2026-12-28T10:00:00Z',
    ...overrides,
  }
}

function makeDecision(overrides: Partial<SupervisorDecision> = {}): SupervisorDecision {
  return {
    id: 'dec-1',
    runId: 'run-700',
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
  document.body.innerHTML = ''
})

describe('ExecutionStatusBadge', () => {
  it('renders visible text and icon for every ExecutionStatus', () => {
    const statuses: ExecutionStatus[] = [
      'pending',
      'running',
      'retrying',
      'waiting',
      'paused',
      'stopped',
      'completed',
      'failed',
    ]
    for (const status of statuses) {
      const wrapper = mount(ExecutionStatusBadge, { props: { status } })
      const badge = wrapper.get('[data-testid="execution-status-badge"]')
      expect(badge.attributes('data-execution-status')).toBe(status)
      expect(badge.find('svg').exists()).toBe(true)
      expect(badge.text().trim().length).toBeGreaterThan(0)
    }
  })
})

describe('ExecutionControls and StopExecutionDialog', () => {
  it('renders metrics, server-provided allowedCommands, confirms Stop via accessible dialog, and restores focus on cancel', async () => {
    applyExecution(makeExecution({ allowedCommands: ['continue', 'stop'] }), { force: true })
    vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({ items: [], nextCursor: null })

    let resolveStop!: (value: { accepted: boolean; requestId: string; execution: SupervisedExecution }) => void
    const cmdSpy = vi.spyOn(api, 'submitExecutionCommand').mockImplementation(
      () => new Promise((resolve) => (resolveStop = resolve)),
    )

    const wrapper = mount(ExecutionControls, {
      attachTo: document.body,
      props: { runId: 'run-700', maxRetries: 3 },
    })

    expect(wrapper.get('[data-testid="execution-current-step"]').text()).toBe('create-pr')
    expect(wrapper.get('[data-testid="execution-retry-count"]').text()).toBe('2 of 3')
    expect(wrapper.get('[data-testid="execution-loop-iteration"]').text()).toBe('3')
    expect(wrapper.get('[data-testid="execution-next-attempt"]').text()).toContain('In ')

    // Only server-provided allowedCommands are rendered
    expect(wrapper.find('[data-testid="exec-cmd-continue"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="exec-cmd-stop"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="exec-cmd-resume"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="exec-cmd-retry"]').exists()).toBe(false)

    // Clicking Stop opens confirmation dialog without issuing a request yet
    const stopBtn = wrapper.get('[data-testid="exec-cmd-stop"]')
    ;(stopBtn.element as HTMLButtonElement).focus()
    await stopBtn.trigger('click')
    await flushPromises()

    const dialog = wrapper.get('[data-testid="stop-execution-dialog"]')
    expect((dialog.element as HTMLDialogElement).open).toBe(true)
    expect(cmdSpy).not.toHaveBeenCalled()

    // Cancel closes dialog and restores focus to trigger
    await wrapper.get('[data-testid="stop-execution-cancel"]').trigger('click')
    await flushPromises()
    expect((dialog.element as HTMLDialogElement).open).toBe(false)
    expect(document.activeElement).toBe(stopBtn.element)

    // Confirm stop with audit reason; status does NOT flip optimistically until backend responds
    await stopBtn.trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="stop-execution-reason"]').setValue('Aborting deploy')
    await wrapper.get('[data-testid="stop-execution-confirm"]').trigger('click')
    await flushPromises()

    expect(cmdSpy).toHaveBeenCalledTimes(1)
    expect(cmdSpy).toHaveBeenCalledWith(
      'run-700',
      expect.objectContaining({
        command: 'stop',
        expectedRevision: 4,
        stepId: 'create-pr',
        reason: 'Aborting deploy',
      }),
      undefined,
    )
    expect(wrapper.find('[data-testid="execution-stopping-indicator"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="execution-status-badge"]').attributes('data-execution-status')).toBe('retrying')

    // Backend confirms stopped state
    resolveStop({
      accepted: true,
      requestId: 'req-stop',
      execution: makeExecution({ status: 'stopped', revision: 5, allowedCommands: [] }),
    })
    await flushPromises()

    expect((dialog.element as HTMLDialogElement).open).toBe(false)
    expect(wrapper.get('[data-testid="execution-status-badge"]').attributes('data-execution-status')).toBe('stopped')
    expect(wrapper.get('[data-testid="execution-terminal-note"]').text()).toContain('stopped')

    wrapper.unmount()
  })

  it('displays reconnecting banner while preserving last-known execution state', () => {
    applyExecution(makeExecution({ status: 'waiting', revision: 7 }), { force: true })
    setConnectionState('run-700', 'reconnecting')

    const wrapper = mount(ExecutionControls, { props: { runId: 'run-700' } })
    expect(wrapper.get('[data-testid="execution-connection-banner"]').text()).toContain('reconnecting')
    expect(wrapper.get('[data-testid="execution-status-badge"]').attributes('data-execution-status')).toBe('waiting')
  })
})

describe('InterventionPanel', () => {
  it('renders blocking reason, sanitized evidence, safe View PR link, permitted resolutions, and prevents duplicate submissions', async () => {
    applyExecution(
      makeExecution({
        status: 'paused',
        revision: 12,
        currentStepId: 'merge-pr',
        allowedCommands: ['resolve', 'stop'],
        intervention: {
          id: 'int-123',
          reason: 'approval_required',
          message: 'A required review is missing.',
          details: {
            pullRequest: '#142',
            targetBranch: 'master',
            prUrl: 'https://github.com/acme/repo/pull/142',
          },
          availableResolutions: ['recheck_approval'],
          deadlineAt: '2026-12-29T10:00:00Z',
        },
      }),
      { force: true },
    )
    vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({ items: [], nextCursor: null })

    let resolveCmd!: (val: { accepted: boolean; requestId: string; execution: SupervisedExecution }) => void
    const cmdSpy = vi.spyOn(api, 'submitExecutionCommand').mockImplementation(
      () => new Promise((resolve) => (resolveCmd = resolve)),
    )

    const wrapper = mount(InterventionPanel, { props: { runId: 'run-700' } })

    expect(wrapper.get('[data-testid="intervention-reason"]').text()).toContain('Approval required')
    expect(wrapper.get('[data-testid="intervention-message"]').text()).toBe('A required review is missing.')
    expect(wrapper.get('[data-testid="intervention-evidence"]').text()).toContain('#142')
    expect(wrapper.get('[data-testid="intervention-evidence"]').text()).toContain('master')
    expect(wrapper.get('[data-testid="intervention-view-pr"]').attributes('href')).toBe(
      'https://github.com/acme/repo/pull/142',
    )
    expect(wrapper.find('[data-testid="intervention-deadline"]').exists()).toBe(true)

    const btn = wrapper.get('[data-testid="intervention-resolution-recheck_approval"]')
    expect(btn.text()).toBe('Recheck and resume')

    // Rapid double click sends only a single command; panel stays visible until confirmed
    await btn.trigger('click')
    await btn.trigger('click')
    expect(cmdSpy).toHaveBeenCalledTimes(1)
    expect(cmdSpy).toHaveBeenCalledWith(
      'run-700',
      expect.objectContaining({
        command: 'resolve',
        interventionId: 'int-123',
        resolution: 'recheck_approval',
        expectedRevision: 12,
      }),
      undefined,
    )
    expect(wrapper.find('[data-testid="intervention-panel"]').exists()).toBe(true)

    // Backend confirms resolution -> panel hides
    resolveCmd({
      accepted: true,
      requestId: 'req-1',
      execution: makeExecution({ status: 'running', revision: 13, intervention: null, allowedCommands: ['stop'] }),
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="intervention-panel"]').exists()).toBe(false)
  })
})

describe('SupervisorTimeline', () => {
  it('renders empty state, paginated history, and source filters', async () => {
    const wrapper = mount(SupervisorTimeline, { props: { runId: 'run-700' } })
    expect(wrapper.get('[data-testid="timeline-empty"]').text()).toContain('No supervisor decisions yet')

    vi.spyOn(api, 'supervisorDecisions')
      .mockResolvedValueOnce({
        items: [
          makeDecision({ id: 'd2', source: 'ai', action: 'fix_and_retry', createdAt: '2026-12-28T10:02:00Z' }),
        ],
        nextCursor: 'cursor-next',
      })
      .mockResolvedValueOnce({
        items: [
          makeDecision({ id: 'd1', source: 'safety', action: 'pause', outcome: 'blocked', createdAt: '2026-12-28T10:01:00Z' }),
        ],
        nextCursor: null,
      })

    await loadDecisions('run-700', { reset: true })
    await flushPromises()

    expect(wrapper.findAll('[data-testid="supervisor-decision-item"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="timeline-load-more"]').exists()).toBe(true)

    await wrapper.get('[data-testid="timeline-load-more"]').trigger('click')
    await flushPromises()

    expect(wrapper.findAll('[data-testid="supervisor-decision-item"]')).toHaveLength(2)
    expect(wrapper.find('[data-testid="timeline-load-more"]').exists()).toBe(false)

    // Filter to Safety only
    await wrapper.get('[data-testid="timeline-filter-safety"]').trigger('click')
    expect(wrapper.findAll('[data-testid="supervisor-decision-item"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="decision-outcome"]').text()).toBe('Blocked')

    // Deduplicated live decision update
    applyDecision(makeDecision({ id: 'd3', source: 'rule', createdAt: '2026-12-28T10:03:00Z' }))
    await wrapper.get('[data-testid="timeline-filter-all"]').trigger('click')
    expect(wrapper.findAll('[data-testid="supervisor-decision-item"]')).toHaveLength(3)
  })
})
