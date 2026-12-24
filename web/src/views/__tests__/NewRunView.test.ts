import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, type Workflow } from '@/api/client'
import NewRunView from '@/views/NewRunView.vue'

const pushMock = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

const signalWorkflow: Workflow = {
  id: 'release-notify',
  version: 1,
  steps: [
    { id: 'report', provider: 'claude', needs: [] },
    { id: 'notify', provider: 'signal', action: 'send', groupId: '{{ input.group_id }}', needs: ['report'] },
  ],
}

const plainWorkflow: Workflow = {
  id: 'code-review',
  version: 2,
  steps: [{ id: 'review', provider: 'claude', needs: [] }],
}

function mountNewRun(id: string) {
  return mount(NewRunView, {
    props: { id },
    global: {
      stubs: {
        Teleport: true,
        RouterLink: { template: '<a><slot /></a>' },
        WorkspacePicker: { template: '<div data-testid="workspace-picker-stub" />' },
        RunAccounts: { name: 'RunAccounts', template: '<div data-testid="run-accounts-stub" />' },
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
  pushMock.mockReset()
})

describe('NewRunView Signal integration', () => {
  it('renders Signal action preview, requires group selection before start, and submits exact group IDs with live sends allowed', async () => {
    vi.spyOn(api, 'workflow').mockResolvedValueOnce(signalWorkflow)
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })
    vi.spyOn(api, 'signalGroups').mockResolvedValueOnce([
      { id: 'YWJj+123/==', name: 'Engineering' },
      { id: 'ZGVmZw==', name: 'Operations' },
    ])
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValueOnce({ id: 'run-42' })

    const wrapper = mountNewRun('release-notify')
    await flushPromises()

    // Pipeline preview displays Signal action label
    expect(wrapper.get('[data-testid="new-run-steps"]').text()).toContain('signal Send message')
    expect(wrapper.find('[data-testid="signal-fields"]').exists()).toBe(true)

    const submitBtn = wrapper.get('[data-testid="new-run-submit"]')

    // Brief alone is not enough when a required Signal group is unselected
    await wrapper.get('[data-testid="new-run-brief"]').setValue('Deploy v1.2.3')
    expect((submitBtn.element as HTMLButtonElement).disabled).toBe(true)

    // Selecting the required group enables submission
    await wrapper.get('[data-testid="signal-group-notify"]').setValue('YWJj+123/==')
    await flushPromises()
    expect((submitBtn.element as HTMLButtonElement).disabled).toBe(false)

    await wrapper.get('[data-testid="new-run-form"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'release-notify',
      { brief: 'Deploy v1.2.3' },
      '',
      { repo: undefined, pullRequests: {} },
      { project: '', issues: {} },
      {
        signalGroups: { notify: 'YWJj+123/==' },
        signalAllowWrites: true,
      },
    )
    expect(pushMock).toHaveBeenCalledWith({ name: 'run', params: { id: 'run-42' } })
  })

  it('allows live sends without a confirmation when the server runs live', async () => {
    vi.spyOn(api, 'workflow').mockResolvedValueOnce({
      id: 'direct-notify',
      version: 1,
      steps: [{ id: 'dm', provider: 'signal', action: 'send', recipient: '+15559876543', needs: [] }],
    })
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValueOnce({ id: 'run-99' })

    const wrapper = mountNewRun('direct-notify')
    await flushPromises()

    // Direct recipient does not require group selection
    await wrapper.get('[data-testid="new-run-brief"]').setValue('Hello direct')
    const submitBtn = wrapper.get('[data-testid="new-run-submit"]')
    expect((submitBtn.element as HTMLButtonElement).disabled).toBe(false)

    await wrapper.get('[data-testid="new-run-form"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'direct-notify',
      { brief: 'Hello direct' },
      '',
      { repo: undefined, pullRequests: {} },
      { project: '', issues: {} },
      {
        signalGroups: undefined,
        signalAllowWrites: true,
      },
    )
  })

  it('preserves existing behaviour for workflows without Signal steps', async () => {
    vi.spyOn(api, 'workflow').mockResolvedValueOnce(plainWorkflow)
    const statusSpy = vi.spyOn(api, 'signalStatus')
    const groupsSpy = vi.spyOn(api, 'signalGroups')
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValueOnce({ id: 'run-7' })

    const wrapper = mountNewRun('code-review')
    await flushPromises()

    expect(wrapper.find('[data-testid="signal-fields"]').exists()).toBe(false)
    expect(statusSpy).not.toHaveBeenCalled()
    expect(groupsSpy).not.toHaveBeenCalled()

    await wrapper.get('[data-testid="new-run-brief"]').setValue('Review PR #12')
    await wrapper.get('[data-testid="new-run-form"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'code-review',
      { brief: 'Review PR #12' },
      '',
      { repo: undefined, pullRequests: {} },
      { project: '', issues: {} },
      undefined,
    )
  })
})

describe('NewRunView accounts', () => {
  it('sends the chosen GitHub account and provider profiles', async () => {
    vi.spyOn(api, 'workflow').mockResolvedValueOnce(plainWorkflow)
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValueOnce({ id: 'run-7' })

    const wrapper = mountNewRun('code-review')
    await flushPromises()
    const accounts = wrapper.findComponent({ name: 'RunAccounts' })
    accounts.vm.$emit('update:account', 'work-bot')
    accounts.vm.$emit('update:profiles', { claude: 'work' })
    await wrapper.get('[data-testid="new-run-brief"]').setValue('Review it')
    await wrapper.get('[data-testid="new-run-form"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'code-review',
      { brief: 'Review it' },
      '',
      { account: 'work-bot', repo: undefined, pullRequests: {} },
      { project: '', issues: {} },
      undefined,
      { claude: 'work' },
    )
  })
})

describe('NewRunView supervisor', () => {
  it('turns the supervisor off when the box is unticked', async () => {
    vi.spyOn(api, 'workflow').mockResolvedValueOnce(plainWorkflow)
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValueOnce({ id: 'run-8' })

    const wrapper = mountNewRun('code-review')
    await flushPromises()
    expect((wrapper.get('[data-testid="supervise"]').element as HTMLInputElement).checked).toBe(true)
    await wrapper.get('[data-testid="supervise"]').setValue(false)
    await wrapper.get('[data-testid="new-run-brief"]').setValue('Review it')
    await wrapper.get('[data-testid="new-run-form"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'code-review',
      { brief: 'Review it' },
      '',
      { repo: undefined, pullRequests: {} },
      { project: '', issues: {} },
      undefined,
      undefined,
      { supervise: false },
    )
  })

  it('names the workflow supervisor provider', async () => {
    vi.spyOn(api, 'workflow').mockResolvedValueOnce({ ...plainWorkflow, supervisor: { provider: 'codex' } })

    const wrapper = mountNewRun('code-review')
    await flushPromises()

    expect(wrapper.get('[data-testid="supervise-hint"]').text()).toContain('codex')
  })
})
