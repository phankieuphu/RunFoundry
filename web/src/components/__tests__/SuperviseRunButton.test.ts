import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, type Supervision } from '@/api/client'
import SuperviseRunButton from '@/components/SuperviseRunButton.vue'
import SupervisionStatus from '@/components/SupervisionStatus.vue'
import { applySupervision, resetSupervisionState } from '@/composables/useSupervision'

function makeSupervision(overrides: Partial<Supervision> = {}): Supervision {
  return {
    runId: 'run-1042',
    sessionId: null,
    status: 'inactive',
    eligible: true,
    reason: null,
    revision: 0,
    updatedAt: null,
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

describe('SuperviseRunButton and SupervisionStatus', () => {
  it('activates supervision with one click and blocks repeated clicks while starting', async () => {
    let resolveSupervise!: (value: Supervision) => void
    const superviseSpy = vi.spyOn(api, 'superviseRun').mockImplementation(
      () => new Promise<Supervision>((resolve) => (resolveSupervise = resolve)),
    )

    const wrapper = mount(SuperviseRunButton, {
      props: {
        runId: 'run-1042',
        supervision: makeSupervision(),
        autoLoad: false,
      },
    })

    const btn = wrapper.get('[data-testid="supervise-run-button"]')
    expect(btn.text()).toBe('Supervise Run')
    expect((btn.element as HTMLButtonElement).disabled).toBe(false)

    // Repeated rapid clicks send only a single request
    await btn.trigger('click')
    await btn.trigger('click')
    expect(superviseSpy).toHaveBeenCalledTimes(1)
    expect(superviseSpy).toHaveBeenCalledWith('run-1042', undefined)
    expect((btn.element as HTMLButtonElement).disabled).toBe(true)
    expect(btn.attributes('aria-busy')).toBe('true')
    expect(btn.text()).toBe('Starting supervision…')
    expect(wrapper.get('[data-testid="supervise-run-live"]').text()).toContain('Starting supervision…')

    resolveSupervise(
      makeSupervision({
        sessionId: 'sess-1',
        status: 'active',
        eligible: false,
        reason: 'ALREADY_ACTIVE',
        revision: 2,
        updatedAt: '2026-12-24T08:10:01Z',
      }),
    )
    await flushPromises()

    expect(btn.text()).toBe('Supervision active')
    expect((btn.element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.get('[data-testid="supervise-run-live"]').text()).toContain('Supervision active')
  })

  it('reconciles authoritative state after a network timeout before offering another request', async () => {
    vi.spyOn(api, 'superviseRun').mockRejectedValueOnce(new TypeError('Failed to fetch'))
    const getSupervisionSpy = vi.spyOn(api, 'supervision').mockResolvedValueOnce(
      makeSupervision({
        sessionId: 'sess-recovered',
        status: 'active',
        eligible: false,
        reason: 'ALREADY_ACTIVE',
        revision: 2,
        updatedAt: '2026-12-24T08:10:05Z',
      }),
    )

    const wrapper = mount(SuperviseRunButton, {
      props: {
        runId: 'run-1042',
        supervision: makeSupervision(),
        autoLoad: false,
      },
    })

    await wrapper.get('[data-testid="supervise-run-button"]').trigger('click')
    await flushPromises()

    expect(getSupervisionSpy).toHaveBeenCalledWith('run-1042', undefined)
    expect(wrapper.get('[data-testid="supervise-run-button"]').text()).toBe('Supervision active')
    expect(wrapper.find('[data-testid="supervise-run-error"]').exists()).toBe(false)
  })

  it('renders failed state with accessible alert and retries using expectedRevision', async () => {
    const retrySpy = vi.spyOn(api, 'retrySupervision').mockResolvedValueOnce(
      makeSupervision({
        sessionId: 'sess-1',
        status: 'starting',
        eligible: false,
        reason: 'ALREADY_REQUESTED',
        revision: 4,
        updatedAt: '2026-12-24T08:12:00Z',
      }),
    )

    const wrapper = mount(SuperviseRunButton, {
      props: {
        runId: 'run-1042',
        supervision: makeSupervision({
          sessionId: 'sess-1',
          status: 'failed',
          eligible: false,
          revision: 3,
          errorCode: 'PROVIDER_UNAVAILABLE',
        }),
        autoLoad: false,
      },
    })

    const btn = wrapper.get('[data-testid="supervise-run-button"]')
    expect(btn.text()).toBe('Retry supervision')
    expect((btn.element as HTMLButtonElement).disabled).toBe(false)
    expect(wrapper.get('[data-testid="supervise-run-error"]').attributes('role')).toBe('alert')

    await btn.trigger('click')
    await flushPromises()

    expect(retrySpy).toHaveBeenCalledWith('run-1042', 3, undefined)
    expect(btn.text()).toBe('Starting supervision…')
  })

  it('provides accessible explanation for ineligible runs and supports waiting/completed states', async () => {
    const wrapper = mount(SuperviseRunButton, {
      props: {
        runId: 'run-done',
        supervision: makeSupervision({
          runId: 'run-done',
          status: 'inactive',
          eligible: false,
          reason: 'ALREADY_COMPLETED',
        }),
        autoLoad: false,
      },
    })

    const btn = wrapper.get('[data-testid="supervise-run-button"]')
    const reason = wrapper.get('[data-testid="supervise-run-reason"]')
    expect((btn.element as HTMLButtonElement).disabled).toBe(true)
    expect(btn.attributes('aria-describedby')).toBe(reason.attributes('id'))
    expect(reason.text()).toContain('already completed')

    // Transition to waiting_for_user then completed via shared store
    applySupervision(
      makeSupervision({
        runId: 'run-done',
        sessionId: 'sess-2',
        status: 'waiting_for_user',
        eligible: false,
        revision: 2,
      }),
    )
    await flushPromises()
    expect(btn.text()).toBe('Waiting for your input')

    // Stale revision 1 is ignored!
    const applied = applySupervision(
      makeSupervision({
        runId: 'run-done',
        sessionId: 'sess-2',
        status: 'starting',
        eligible: false,
        revision: 1,
      }),
    )
    expect(applied).toBe(false)
    await flushPromises()
    expect(btn.text()).toBe('Waiting for your input')

    applySupervision(
      makeSupervision({
        runId: 'run-done',
        sessionId: 'sess-2',
        status: 'completed',
        eligible: false,
        revision: 3,
      }),
    )
    await flushPromises()
    expect(btn.text()).toBe('Supervision completed')
  })

  it('handles 403 unauthorized responses by explaining permission requirement', async () => {
    vi.spyOn(api, 'superviseRun').mockRejectedValueOnce(new ApiError(403, 'Run management permission required.', 'FORBIDDEN'))

    const wrapper = mount(SuperviseRunButton, {
      props: {
        runId: 'run-1042',
        supervision: makeSupervision(),
        autoLoad: false,
      },
    })

    await wrapper.get('[data-testid="supervise-run-button"]').trigger('click')
    await flushPromises()

    expect((wrapper.get('[data-testid="supervise-run-button"]').element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.get('[data-testid="supervise-run-error"]').text()).toContain('Run management permission required.')
  })

  it('renders SupervisionStatus with active description and View Run link when enabled', () => {
    const wrapper = mount(SupervisionStatus, {
      props: {
        runId: 'run-1042',
        supervision: makeSupervision({
          sessionId: 'sess-1',
          status: 'active',
          eligible: false,
          revision: 2,
        }),
        showViewRun: true,
      },
      global: {
        stubs: {
          RouterLink: { template: '<a data-testid="supervision-view-run"><slot /></a>' },
        },
      },
    })

    expect(wrapper.get('[data-testid="supervision-status-label"]').text()).toBe('Supervision: Active')
    expect(wrapper.get('[data-testid="supervision-status-detail"]').text()).toContain(
      'The supervisor will review failed and warning steps.',
    )
    expect(wrapper.get('[data-testid="supervision-view-run"]').text()).toBe('View Run')
  })
})
