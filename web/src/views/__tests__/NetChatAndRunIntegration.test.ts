import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, type AIModel, type Chat, type Run, type Supervision, type WatchHandlers, type Workflow } from '@/api/client'
import ChatView from '@/views/ChatView.vue'
import ChatsView from '@/views/ChatsView.vue'
import NewRunView from '@/views/NewRunView.vue'
import RunView from '@/views/RunView.vue'
import { resetModelPreferencesState } from '@/composables/useModelPreferences'
import { resetRuntimeInfoState } from '@/composables/useRuntimeInfo'
import { resetSupervisionState } from '@/composables/useSupervision'

const pushMock = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

const models: AIModel[] = [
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

const workflow: Workflow = {
  id: 'feature-implementation',
  version: 1,
  steps: [
    { id: 'plan', provider: 'claude', needs: [] },
    { id: 'implement', provider: 'codex', model: 'codex-mini', needs: ['plan'] },
  ],
}

function makeRun(overrides: Partial<Run> = {}): Run {
  return {
    id: 'run-1042',
    workflow: 'feature-implementation',
    state: 'running',
    created: '2026-12-24T08:00:00Z',
    brief: 'Build feature',
    selectedModelId: 'claude:opus',
    effectiveModels: { plan: 'claude:opus', implement: 'codex-mini' },
    supervision: {
      runId: 'run-1042',
      sessionId: null,
      status: 'inactive',
      eligible: true,
      reason: null,
      revision: 0,
      updatedAt: null,
    },
    steps: workflow.steps,
    attempts: [],
    blocked: [],
    continuable: [],
    ...overrides,
  }
}

beforeEach(() => {
  resetModelPreferencesState()
  resetRuntimeInfoState()
  resetSupervisionState()
  pushMock.mockReset()
  vi.spyOn(api, 'supervisedExecution').mockRejectedValue(new ApiError(404, 'Not found', 'RUN_NOT_FOUND'))
  vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({ items: [], nextCursor: null })
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('NetChat (ChatsView & ChatView) integration', () => {
  it('shows full-access banner and model selector in ChatsView and sends selected modelId on run start', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: true, providers: ['claude', 'codex'] })
    vi.spyOn(api, 'workflows').mockResolvedValue([workflow])
    vi.spyOn(api, 'models').mockResolvedValue(models)
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: 'claude:opus', updatedAt: '2026-12-24T08:00:00Z' })
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValue({ id: 'run-900' })

    const wrapper = mount(ChatsView, {
      global: {
        stubs: {
          RouterLink: { template: '<a><slot /></a>' },
          WorkspacePicker: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="runtime-access-banner"]').text()).toContain('Full access enabled')
    expect((wrapper.get('[data-testid="model-selector-select"]').element as HTMLSelectElement).value).toBe('claude:opus')

    await wrapper.get('[data-testid="chats-workflow-select"]').setValue('feature-implementation')
    await wrapper.get('[data-testid="composer-input"]').setValue('Ship persistent model selection')
    await wrapper.get('[data-testid="composer"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'feature-implementation',
      { brief: 'Ship persistent model selection' },
      '',
      { repo: undefined, pullRequests: {} },
      { project: '', issues: {} },
      undefined,
      undefined,
      { modelId: 'claude:opus' },
    )
    expect(pushMock).toHaveBeenCalledWith({ name: 'run', params: { id: 'run-900' } })
  })

  it('does not infer run supervision from chat text, and displays associated run card only when chat.runId is present', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: true, providers: ['claude'] })
    vi.spyOn(api, 'models').mockResolvedValue(models)
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: 'claude:opus', updatedAt: '2026-12-24T08:00:00Z' })

    let chatHandlers!: WatchHandlers<Chat>
    vi.spyOn(api, 'watchChat').mockImplementation((_id, handlers) => {
      chatHandlers = handlers
      handlers.snapshot({
        id: 'chat-1',
        provider: 'claude',
        title: 'Discussing run-1042',
        created: '2026-12-24T08:00:00Z',
        updated: '2026-12-24T08:01:00Z',
        pending: false,
        messages: [
          { role: 'user', content: 'Please check run-1042', state: 'succeeded', error: '', created: '2026-12-24T08:00:00Z' },
        ],
      })
      return vi.fn()
    })

    const watchRunSpy = vi.spyOn(api, 'watchRun').mockImplementation((_id, handlers) => {
      handlers.snapshot(makeRun())
      return vi.fn()
    })
    const superviseSpy = vi.spyOn(api, 'superviseRun').mockResolvedValue({
      runId: 'run-1042',
      sessionId: 'sess-abc',
      status: 'active',
      eligible: false,
      reason: 'ALREADY_ACTIVE',
      revision: 2,
      updatedAt: '2026-12-24T08:10:01Z',
    })

    vi.spyOn(api, 'runs').mockResolvedValue([
      { id: 'run-1042', workflow: 'feature-implementation', state: 'running', created: '2026-12-24T08:00:00Z' },
    ])
    const linkSpy = vi.spyOn(api, 'linkChatRun').mockImplementation(async (id, runId) => ({
      id,
      provider: 'claude',
      title: 'Discussing run-1042',
      created: '2026-12-24T08:00:00Z',
      updated: '2026-12-24T08:02:00Z',
      runId,
      pending: false,
      messages: [
        { role: 'user', content: 'Please check run-1042', state: 'succeeded', error: '', created: '2026-12-24T08:00:00Z' },
      ],
    }))
    const unlinkSpy = vi.spyOn(api, 'unlinkChatRun').mockImplementation(async (id) => ({
      id,
      provider: 'claude',
      title: 'Discussing run-1042',
      created: '2026-12-24T08:00:00Z',
      updated: '2026-12-24T08:03:00Z',
      pending: false,
      messages: [],
    }))

    const wrapper = mount(ChatView, {
      props: { id: 'chat-1' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
        },
      },
    })
    await flushPromises()

    // No explicit runId on chat -> no associated run card even though message mentions "run-1042"
    expect(wrapper.find('[data-testid="chat-associated-run"]').exists()).toBe(false)
    expect(watchRunSpy).not.toHaveBeenCalled()

    // The user links the run explicitly; the server returns the linked chat.
    expect(wrapper.find('[data-testid="chat-link-run"]').exists()).toBe(true)
    await wrapper.get('[data-testid="chat-link-run-select"]').setValue('run-1042')
    await wrapper.get('[data-testid="chat-link-run"]').trigger('submit')
    await flushPromises()
    expect(linkSpy).toHaveBeenCalledWith('chat-1', 'run-1042')
    expect(wrapper.get('[data-testid="chat-link-status"]').text()).toContain('Linked run')
    expect(wrapper.find('[data-testid="chat-link-run"]').exists()).toBe(false)

    expect(wrapper.find('[data-testid="chat-associated-run"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="chat-associated-run-model"]').text()).toContain('Claude Opus')

    // One-click supervise from NetChat
    await wrapper.get('[data-testid="supervise-run-button"]').trigger('click')
    await flushPromises()

    expect(superviseSpy).toHaveBeenCalledWith('run-1042', undefined)
    expect(wrapper.get('[data-testid="supervision-status-label"]').text()).toBe('Supervision: Active')
    expect(wrapper.get('[data-testid="supervision-view-run"]').text()).toBe('View Run')

    // Unlinking returns to the link form.
    await wrapper.get('[data-testid="chat-unlink-run"]').trigger('click')
    await flushPromises()
    expect(unlinkSpy).toHaveBeenCalledWith('chat-1')
    expect(wrapper.find('[data-testid="chat-associated-run"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="chat-link-run"]').exists()).toBe(true)
    void chatHandlers
  })
})

describe('NewRunView & RunView model, banner, and SSE supervision integration', () => {
  it('shows full-access banner, workflow model overrides, and sends saved modelId from NewRunView', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: true, providers: ['claude', 'codex'] })
    vi.spyOn(api, 'workflow').mockResolvedValue(workflow)
    vi.spyOn(api, 'models').mockResolvedValue(models)
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: 'claude:opus', updatedAt: '2026-12-24T08:00:00Z' })
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValue({ id: 'run-new-1' })

    const wrapper = mount(NewRunView, {
      props: { id: 'feature-implementation' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          WorkspacePicker: { template: '<div />' },
          RunAccounts: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="runtime-access-banner"]').text()).toContain('Full access enabled')
    expect(wrapper.get('[data-testid="model-selector-overrides"]').text()).toContain('implement (codex-mini)')

    await wrapper.get('[data-testid="new-run-brief"]').setValue('Implement feature')
    await wrapper.get('[data-testid="new-run-form"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'feature-implementation',
      { brief: 'Implement feature' },
      '',
      { repo: undefined, pullRequests: {} },
      { project: '', issues: {} },
      undefined,
      undefined,
      { modelId: 'claude:opus' },
    )
  })

  it('reconciles SSE supervision.updated revisions and refreshes state on SSE reconnect in RunView', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: true, providers: ['claude'] })
    vi.spyOn(api, 'estimates').mockResolvedValue({ steps: {} })
    let runHandlers!: WatchHandlers<Run>
    vi.spyOn(api, 'watchRun').mockImplementation((_id, handlers) => {
      runHandlers = handlers
      handlers.snapshot(makeRun())
      return vi.fn()
    })

    const refreshedSupervision: Supervision = {
      runId: 'run-1042',
      sessionId: 'sess-1',
      status: 'waiting_for_user',
      eligible: false,
      reason: 'ALREADY_ACTIVE',
      revision: 3,
      updatedAt: '2026-12-24T08:15:00Z',
    }
    const getRunSpy = vi.spyOn(api, 'run').mockResolvedValue(makeRun({ supervision: refreshedSupervision }))
    const getSupervisionSpy = vi.spyOn(api, 'supervision').mockResolvedValue(refreshedSupervision)

    const wrapper = mount(RunView, {
      props: { id: 'run-1042' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          PipelineGraph: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="runtime-access-banner"]').text()).toContain('Full access enabled')
    expect(wrapper.get('[data-testid="run-selected-model"]').text()).toContain('claude:opus')
    expect(wrapper.get('[data-testid="run-effective-models"]').text()).toContain('implement → codex-mini')

    // SSE pushes revision 2 (active)
    runHandlers.supervision?.({
      runId: 'run-1042',
      sessionId: 'sess-1',
      status: 'active',
      eligible: false,
      reason: 'ALREADY_ACTIVE',
      revision: 2,
      updatedAt: '2026-12-24T08:10:01Z',
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="supervision-status-label"]').text()).toBe('Supervision: Active')

    // Outdated SSE revision 1 (starting) is ignored
    runHandlers.supervision?.({
      runId: 'run-1042',
      sessionId: 'sess-1',
      status: 'starting',
      eligible: false,
      reason: 'ALREADY_REQUESTED',
      revision: 1,
      updatedAt: '2026-12-24T08:10:00Z',
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="supervision-status-label"]').text()).toBe('Supervision: Active')

    // SSE reconnect reconciles authoritative run + supervision state from server
    runHandlers.reconnect?.()
    await flushPromises()
    expect(getRunSpy).toHaveBeenCalledWith('run-1042')
    expect(getSupervisionSpy).toHaveBeenCalledWith('run-1042', expect.any(AbortSignal))
    expect(wrapper.get('[data-testid="supervision-status-label"]').text()).toBe('Waiting for your input')
  })
})
