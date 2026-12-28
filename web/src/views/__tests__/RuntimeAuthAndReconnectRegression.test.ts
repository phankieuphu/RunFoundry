import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, SIGN_IN_HINT, type AIModel, type Chat, type Run, type Supervision } from '@/api/client'
import ModelSelector from '@/components/ModelSelector.vue'
import RuntimeAccessBanner from '@/components/RuntimeAccessBanner.vue'
import SuperviseRunButton from '@/components/SuperviseRunButton.vue'
import { loadModelPreferences, resetModelPreferencesState } from '@/composables/useModelPreferences'
import { loadRuntimeInfo, resetRuntimeInfoState, useRuntimeInfo } from '@/composables/useRuntimeInfo'
import { loadSupervision, resetSupervisionState } from '@/composables/useSupervision'
import ChatView from '@/views/ChatView.vue'
import RunView from '@/views/RunView.vue'

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn() }),
}))

type SSEListener = (event: Event) => void

class FakeEventSource {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSED = 2
  static instances: FakeEventSource[] = []

  readyState = FakeEventSource.OPEN
  closed = false
  private listeners = new Map<string, SSEListener[]>()

  constructor(public readonly url: string) {
    FakeEventSource.instances.push(this)
  }

  addEventListener(type: string, fn: SSEListener) {
    const list = this.listeners.get(type) ?? []
    list.push(fn)
    this.listeners.set(type, list)
  }

  emit(type: string, data?: string) {
    const event = data !== undefined ? new MessageEvent(type, { data }) : new Event(type)
    for (const fn of this.listeners.get(type) ?? []) {
      fn(event)
    }
  }

  close() {
    this.closed = true
    this.readyState = FakeEventSource.CLOSED
  }
}

const sampleModels: AIModel[] = [
  {
    id: 'claude:opus',
    name: 'Claude Opus',
    provider: 'claude',
    available: true,
    isDefault: true,
    capabilities: ['chat', 'run'],
  },
]

function makeRun(overrides: Partial<Run> = {}): Run {
  return {
    id: 'run-2048',
    workflow: 'feature-implementation',
    state: 'running',
    created: '2026-12-24T09:00:00Z',
    brief: 'Verify service recovery',
    selectedModelId: 'claude:opus',
    effectiveModels: { plan: 'claude:opus' },
    supervision: {
      runId: 'run-2048',
      sessionId: null,
      status: 'inactive',
      eligible: true,
      reason: null,
      revision: 0,
      updatedAt: null,
    },
    steps: [{ id: 'plan', provider: 'claude', needs: [] }],
    attempts: [],
    blocked: [],
    continuable: [],
    ...overrides,
  }
}

beforeEach(() => {
  FakeEventSource.instances = []
  resetRuntimeInfoState()
  resetModelPreferencesState()
  resetSupervisionState()
  vi.spyOn(api, 'supervisedExecution').mockRejectedValue(new ApiError(404, 'Not found', 'RUN_NOT_FOUND'))
  vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({ items: [], nextCursor: null })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

describe('Runtime access preservation (managed restricted default and post-restart refresh)', () => {
  it('renders restricted Live pill without full-access warning when fullAccess is false', async () => {
    vi.spyOn(api, 'info').mockResolvedValueOnce({
      live: true,
      fullAccess: false,
      providers: ['claude'],
      signedIn: true,
    })

    const bannerWrapper = mount(RuntimeAccessBanner)
    const pillWrapper = mount(RuntimeAccessBanner, { props: { compact: true, autoLoad: false } })
    await flushPromises()

    expect(bannerWrapper.find('[data-testid="runtime-access-banner"]').exists()).toBe(false)
    const pill = pillWrapper.get('[data-testid="runtime-status-pill"]')
    expect(pill.attributes('role')).toBe('status')
    expect(pill.attributes('aria-label')).toBe('Runtime mode: Live')
    expect(pill.text()).toBe('Live')
    expect(pill.classes()).not.toContain('full-access')
  })

  it('renders Demo pill without full-access warning when running in demo mode', async () => {
    vi.spyOn(api, 'info').mockResolvedValueOnce({
      live: false,
      fullAccess: false,
      providers: [],
      signedIn: false,
    })

    const pillWrapper = mount(RuntimeAccessBanner, { props: { compact: true } })
    await flushPromises()

    const pill = pillWrapper.get('[data-testid="runtime-status-pill"]')
    expect(pill.attributes('aria-label')).toBe('Runtime mode: Demo')
    expect(pill.text()).toBe('Demo')
    expect(pill.classes()).toContain('demo')
  })

  it('handles transient /api/info failure during restart and refreshes into restricted mode on recovery', async () => {
    const infoSpy = vi
      .spyOn(api, 'info')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce({ live: true, fullAccess: true, providers: ['claude'] })
      .mockResolvedValueOnce({ live: true, fullAccess: false, providers: ['claude'] })

    const bannerWrapper = mount(RuntimeAccessBanner)
    const pillWrapper = mount(RuntimeAccessBanner, { props: { compact: true, autoLoad: false } })
    await flushPromises()

    // While unavailable during service restart, neither pill nor warning banner renders.
    expect(bannerWrapper.find('[data-testid="runtime-access-banner"]').exists()).toBe(false)
    expect(pillWrapper.find('[data-testid="runtime-status-pill"]').exists()).toBe(false)
    expect(useRuntimeInfo().state.error).toBe('Failed to fetch')

    // After recovery in full-access mode, banner and warning pill appear.
    await loadRuntimeInfo(true)
    await flushPromises()
    expect(bannerWrapper.find('[data-testid="runtime-access-banner"]').exists()).toBe(true)
    expect(pillWrapper.get('[data-testid="runtime-status-pill"]').text()).toBe('Live · Full access')

    // After restarting into restricted mode, warning banner clears and pill reverts to Live.
    await loadRuntimeInfo(true)
    await flushPromises()
    expect(infoSpy).toHaveBeenCalledTimes(3)
    expect(bannerWrapper.find('[data-testid="runtime-access-banner"]').exists()).toBe(false)
    expect(pillWrapper.get('[data-testid="runtime-status-pill"]').text()).toBe('Live')
  })
})

describe('Browser authentication flow (runfoundry open sign-in and recovery)', () => {
  it('shows accessible runfoundry open guidance on 401 and restores ModelSelector after sign-in', async () => {
    vi.spyOn(api, 'models')
      .mockRejectedValueOnce(new ApiError(401, 'Authentication required', 'UNAUTHORIZED'))
      .mockResolvedValueOnce(sampleModels)
    vi.spyOn(api, 'modelPreference')
      .mockRejectedValueOnce(new ApiError(401, 'Authentication required', 'UNAUTHORIZED'))
      .mockResolvedValueOnce({ modelId: 'claude:opus', updatedAt: '2026-12-24T09:05:00Z' })

    const wrapper = mount(ModelSelector)
    await flushPromises()

    const alert = wrapper.get('[data-testid="model-selector-unauthorized"]')
    expect(alert.attributes('role')).toBe('alert')
    expect(alert.text()).toBe(SIGN_IN_HINT)
    expect(alert.text()).toContain('runfoundry open')
    expect((wrapper.get('[data-testid="model-selector-select"]').element as HTMLSelectElement).disabled).toBe(true)

    // After the user signs in via `runfoundry open`, reloading restores preferences.
    await loadModelPreferences(true)
    await flushPromises()

    expect(wrapper.find('[data-testid="model-selector-unauthorized"]').exists()).toBe(false)
    const select = wrapper.get('[data-testid="model-selector-select"]').element as HTMLSelectElement
    expect(select.disabled).toBe(false)
    expect(select.value).toBe('claude:opus')
  })

  it('blocks supervision with an accessible alert on 401 and re-enables after sign-in reload', async () => {
    vi.spyOn(api, 'supervision')
      .mockRejectedValueOnce(new ApiError(401, 'Authentication required', 'UNAUTHORIZED'))
      .mockResolvedValueOnce({
        runId: 'run-2048',
        sessionId: null,
        status: 'inactive',
        eligible: true,
        reason: null,
        revision: 0,
        updatedAt: null,
      })

    const wrapper = mount(SuperviseRunButton, {
      props: { runId: 'run-2048' },
    })
    await flushPromises()

    expect((wrapper.get('[data-testid="supervise-run-button"]').element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.get('[data-testid="supervise-run-error"]').attributes('role')).toBe('alert')

    await loadSupervision('run-2048')
    await flushPromises()

    expect(wrapper.find('[data-testid="supervise-run-error"]').exists()).toBe(false)
    expect((wrapper.get('[data-testid="supervise-run-button"]').element as HTMLButtonElement).disabled).toBe(false)
    expect(wrapper.get('[data-testid="supervise-run-button"]').text()).toBe('Supervise Run')
  })
})

describe('SSE reconnect after OS-supervised service recovery', () => {
  it('reconciles authoritative RunView state via real EventSource reconnect without duplicate supervision calls', async () => {
    vi.stubGlobal('EventSource', FakeEventSource)
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'estimates').mockResolvedValue({ steps: {} })

    const recoveredSupervision: Supervision = {
      runId: 'run-2048',
      sessionId: 'sess-recovered',
      status: 'active',
      eligible: false,
      reason: 'ALREADY_ACTIVE',
      revision: 2,
      updatedAt: '2026-12-24T09:10:00Z',
    }
    const getRunSpy = vi
      .spyOn(api, 'run')
      .mockResolvedValue(makeRun({ supervision: recoveredSupervision }))
    const getSupervisionSpy = vi.spyOn(api, 'supervision').mockResolvedValue(recoveredSupervision)
    const superviseSpy = vi.spyOn(api, 'superviseRun')

    const wrapper = mount(RunView, {
      props: { id: 'run-2048' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          PipelineGraph: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    const runStream = FakeEventSource.instances.find((s) => s.url === '/api/runs/run-2048/events')
    expect(runStream).toBeDefined()

    // Initial connection and snapshot from before service restart.
    runStream!.emit('open')
    runStream!.emit('snapshot', JSON.stringify(makeRun()))
    await flushPromises()

    expect(wrapper.find('[data-testid="runtime-access-banner"]').exists()).toBe(false)
    expect(getRunSpy).not.toHaveBeenCalled()

    // Simulate OS-supervised crash and restart: EventSource drops to CONNECTING, then reopens.
    runStream!.readyState = FakeEventSource.CONNECTING
    runStream!.emit('error')
    runStream!.readyState = FakeEventSource.OPEN
    runStream!.emit('open')
    await flushPromises()

    expect(getRunSpy).toHaveBeenCalledTimes(1)
    expect(getRunSpy).toHaveBeenCalledWith('run-2048')
    expect(getSupervisionSpy).toHaveBeenCalledWith('run-2048', expect.any(AbortSignal))
    expect(superviseSpy).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="supervision-status-label"]').text()).toBe('Supervision: Active')
    expect((wrapper.get('[data-testid="supervise-run-button"]').element as HTMLButtonElement).disabled).toBe(true)

    wrapper.unmount()
    expect(runStream!.closed).toBe(true)
  })

  it('reconciles linked run state in ChatView when EventSource reconnects after service recovery', async () => {
    vi.stubGlobal('EventSource', FakeEventSource)
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'models').mockResolvedValue(sampleModels)
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: 'claude:opus', updatedAt: '2026-12-24T09:00:00Z' })
    vi.spyOn(api, 'runs').mockResolvedValue([])

    const chatSnapshot: Chat = {
      id: 'chat-7',
      provider: 'claude',
      title: 'Monitor service recovery',
      created: '2026-12-24T09:00:00Z',
      updated: '2026-12-24T09:01:00Z',
      runId: 'run-2048',
      pending: false,
      messages: [
        { role: 'user', content: 'Track this run', state: 'succeeded', error: '', created: '2026-12-24T09:00:00Z' },
      ],
    }

    const recoveredSupervision: Supervision = {
      runId: 'run-2048',
      sessionId: 'sess-chat-1',
      status: 'waiting_for_user',
      eligible: false,
      reason: 'ALREADY_ACTIVE',
      revision: 3,
      updatedAt: '2026-12-24T09:12:00Z',
    }
    const getRunSpy = vi.spyOn(api, 'run').mockResolvedValue(makeRun({ supervision: recoveredSupervision }))
    const getSupervisionSpy = vi.spyOn(api, 'supervision').mockResolvedValue(recoveredSupervision)
    const superviseSpy = vi.spyOn(api, 'superviseRun')

    const wrapper = mount(ChatView, {
      props: { id: 'chat-7' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
        },
      },
    })
    await flushPromises()

    const chatStream = FakeEventSource.instances.find((s) => s.url === '/api/chats/chat-7/events')
    expect(chatStream).toBeDefined()
    chatStream!.emit('open')
    chatStream!.emit('snapshot', JSON.stringify(chatSnapshot))
    await flushPromises()

    const runStream = FakeEventSource.instances.find((s) => s.url === '/api/runs/run-2048/events')
    expect(runStream).toBeDefined()
    runStream!.emit('open')
    runStream!.emit('snapshot', JSON.stringify(makeRun()))
    await flushPromises()

    expect(wrapper.find('[data-testid="chat-associated-run"]').exists()).toBe(true)
    expect(getRunSpy).not.toHaveBeenCalled()

    // Simulate transient disconnect + reconnect on the linked run SSE stream.
    runStream!.readyState = FakeEventSource.CONNECTING
    runStream!.emit('error')
    runStream!.readyState = FakeEventSource.OPEN
    runStream!.emit('open')
    await flushPromises()

    expect(getRunSpy).toHaveBeenCalledTimes(1)
    expect(getRunSpy).toHaveBeenCalledWith('run-2048')
    expect(getSupervisionSpy).toHaveBeenCalledWith('run-2048', expect.any(AbortSignal))
    expect(superviseSpy).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="supervision-status-label"]').text()).toBe('Waiting for your input')

    wrapper.unmount()
    expect(chatStream!.closed).toBe(true)
    expect(runStream!.closed).toBe(true)
  })
})
