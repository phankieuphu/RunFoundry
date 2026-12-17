import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, type IntegrationStatus, type SignalGroup, type SignalStatus } from '@/api/client'
import IntegrationsView from '@/views/IntegrationsView.vue'

const sampleIntegrations: IntegrationStatus[] = [
  {
    id: 'github',
    name: 'GitHub CLI',
    kind: 'scm',
    description: 'Read pull requests and open issues.',
    implemented: true,
    connected: true,
    account: 'octocat',
    mode: 'live',
  },
  {
    id: 'jira',
    name: 'Jira Cloud',
    kind: 'issue-tracker',
    description: 'Read Jira issues and post comments.',
    implemented: true,
    connected: false,
    mode: 'demo',
  },
]

const sampleGroups: SignalGroup[] = [
  { id: 'YWJj+123/==', name: 'Engineering Notifications' },
  { id: 'ZGVmZw==', name: 'Operations' },
]

function mountView() {
  return mount(IntegrationsView, {
    global: {
      stubs: {
        Teleport: true,
      },
    },
  })
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('IntegrationsView Signal card', () => {
  it('shows unconfigured instructions and does not fetch groups', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: false,
      reachable: false,
      account: '',
      liveWritesEnabled: false,
    })
    const groupsSpy = vi.spyOn(api, 'signalGroups')

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-testid="signal-status-pill"]').text()).toBe('Not configured')
    expect(wrapper.get('[data-testid="signal-unconfigured"]').text()).toContain(
      'signal-cli -a +NUMBER daemon --http=127.0.0.1:8080',
    )
    expect(wrapper.get('[data-testid="signal-unconfigured"]').text()).toContain('SIGNAL_CLI_URL')
    expect(groupsSpy).not.toHaveBeenCalled()
  })

  it('shows unreachable error with retry and does not fetch groups', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    const statusSpy = vi
      .spyOn(api, 'signalStatus')
      .mockResolvedValueOnce({
        configured: true,
        reachable: false,
        account: '+••••4567',
        liveWritesEnabled: false,
      })
      .mockResolvedValueOnce({
        configured: true,
        reachable: true,
        account: '+••••4567',
        liveWritesEnabled: true,
      })
    const groupsSpy = vi.spyOn(api, 'signalGroups').mockResolvedValueOnce(sampleGroups)

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-testid="signal-status-pill"]').text()).toBe('Unreachable')
    expect(wrapper.get('[data-testid="signal-unreachable"] [role="alert"]').text()).toContain('Could not reach')
    expect(wrapper.get('[data-testid="signal-account"]').text()).toContain('+••••4567')
    expect(groupsSpy).not.toHaveBeenCalled()

    await wrapper.get('[data-testid="signal-retry-connection"]').trigger('click')
    await flushPromises()

    expect(statusSpy).toHaveBeenCalledTimes(2)
    expect(groupsSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="signal-status-pill"]').text()).toBe('Connected')
  })

  it('isolates Signal status failures from other integration cards', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    vi.spyOn(api, 'signalStatus').mockRejectedValueOnce(new ApiError(503, 'Signal service unavailable'))

    const wrapper = mountView()
    await flushPromises()

    // GitHub & Jira cards still render cleanly
    expect(wrapper.text()).toContain('GitHub CLI')
    expect(wrapper.text()).toContain('Jira Cloud')
    // Signal card renders isolated alert
    expect(wrapper.get('[data-testid="signal-status-pill"]').text()).toBe('Unavailable')
    expect(wrapper.get('[data-testid="signal-status-error"]').text()).toContain('Signal service unavailable')
  })

  it('handles loading groups, empty groups, and group discovery failure recovery', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    vi.spyOn(api, 'signalStatus').mockResolvedValue({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })

    // First call fails group discovery
    const groupsSpy = vi
      .spyOn(api, 'signalGroups')
      .mockRejectedValueOnce(new ApiError(502, 'Daemon returned invalid JSON'))
      .mockResolvedValueOnce([])

    const wrapper = mountView()
    await flushPromises()

    // Preserves Connected status even when group discovery fails
    expect(wrapper.get('[data-testid="signal-status-pill"]').text()).toBe('Connected')
    expect(wrapper.get('[data-testid="signal-groups-error"]').text()).toContain('Daemon returned invalid JSON')

    // Retry groups recovers into empty state
    await wrapper.get('[data-testid="signal-retry-groups"]').trigger('click')
    await flushPromises()

    expect(groupsSpy).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="signal-groups-empty"]').text()).toContain('No eligible Signal groups')
    expect((wrapper.get('[data-testid="signal-send-test"]').element as HTMLButtonElement).disabled).toBe(true)
  })

  it('supports preview and live test messages, resets confirmation on group switch, and prevents double submit', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    const connectedStatus: SignalStatus = {
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    }
    vi.spyOn(api, 'signalStatus').mockResolvedValue(connectedStatus)
    vi.spyOn(api, 'signalGroups').mockResolvedValue(sampleGroups)

    let resolveLive!: (value: { timestamp: number; target: string; dryRun: boolean }) => void
    const testSpy = vi
      .spyOn(api, 'signalTest')
      .mockResolvedValueOnce({ timestamp: 0, target: 'YWJj+123/==', dryRun: true })
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveLive = resolve
          }),
      )

    const wrapper = mountView()
    await flushPromises()

    // Accessible label linked to select
    const label = wrapper.get('label[for="signal-test-group"]')
    expect(label.text()).toContain('Signal group')

    const select = wrapper.get('[data-testid="signal-group-select"]')
    await select.setValue('YWJj+123/==')

    // Default preview send
    expect(wrapper.get('[data-testid="signal-mode-hint"]').text()).toContain('Preview only. No message will be sent.')
    await wrapper.get('[data-testid="signal-send-test"]').trigger('click')
    await flushPromises()

    expect(testSpy).toHaveBeenNthCalledWith(1, { groupId: 'YWJj+123/==', allowWrites: false })
    expect(wrapper.get('[data-testid="signal-test-preview"]').text()).toContain('No message was sent')

    // Enable live send, then switch group -> confirmation resets to false
    const checkbox = wrapper.get('[data-testid="signal-allow-live"]')
    await checkbox.setValue(true)
    expect((checkbox.element as HTMLInputElement).checked).toBe(true)

    await select.setValue('ZGVmZw==')
    await flushPromises()
    expect((checkbox.element as HTMLInputElement).checked).toBe(false)
    expect(wrapper.find('[data-testid="signal-test-preview"]').exists()).toBe(false)

    // Re-confirm for new destination and double-click Send while request is in flight
    await checkbox.setValue(true)
    const sendBtn = wrapper.get('[data-testid="signal-send-test"]')
    await sendBtn.trigger('click')
    await sendBtn.trigger('click')

    expect(testSpy).toHaveBeenCalledTimes(2)
    expect(testSpy).toHaveBeenNthCalledWith(2, { groupId: 'ZGVmZw==', allowWrites: true })
    expect((sendBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.get('[data-testid="signal-sending"]').text()).toContain('Sending test message')

    resolveLive({ timestamp: 1781600000000, target: 'ZGVmZw==', dryRun: false })
    await flushPromises()

    const liveBanner = wrapper.get('[data-testid="signal-test-live"]')
    expect(liveBanner.text()).toContain('Test message accepted by daemon')
    expect(liveBanner.text()).toContain('does not guarantee receipt by every group member')
  })

  it('distinguishes definite delivery failure (502) and unavailable (503) test errors cleanly', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })
    vi.spyOn(api, 'signalGroups').mockResolvedValueOnce(sampleGroups)
    vi.spyOn(api, 'signalTest')
      .mockRejectedValueOnce(new ApiError(502, 'Daemon rejected group send'))
      .mockRejectedValueOnce(new ApiError(503, 'Signal daemon unavailable'))

    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('[data-testid="signal-group-select"]').setValue('YWJj+123/==')
    await wrapper.get('[data-testid="signal-send-test"]').trigger('click')
    await flushPromises()

    const failAlert = wrapper.get('[data-testid="signal-send-error"]')
    expect(failAlert.attributes('role')).toBe('alert')
    expect(failAlert.text()).toContain('Delivery failed.')
    expect(failAlert.text()).toContain('Daemon rejected group send')

    await wrapper.get('[data-testid="signal-send-test"]').trigger('click')
    await flushPromises()

    const unavailAlert = wrapper.get('[data-testid="signal-send-error"]')
    expect(unavailAlert.text()).toContain('Signal unavailable.')
    expect(unavailAlert.text()).toContain('Signal daemon unavailable')
  })

  it('warns on unknown delivery outcome (504 timeout) about potential duplicate delivery', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })
    vi.spyOn(api, 'signalGroups').mockResolvedValueOnce(sampleGroups)
    vi.spyOn(api, 'signalTest').mockRejectedValueOnce(
      new ApiError(504, 'Daemon request timed out before delivery confirmation.'),
    )

    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('[data-testid="signal-group-select"]').setValue('YWJj+123/==')
    await wrapper.get('[data-testid="signal-allow-live"]').setValue(true)
    await wrapper.get('[data-testid="signal-send-test"]').trigger('click')
    await flushPromises()

    const alert = wrapper.get('[data-testid="signal-unknown-outcome"]')
    expect(alert.attributes('role')).toBe('alert')
    expect(alert.text()).toContain('Delivery outcome unknown')
    expect(alert.text()).toContain('duplicate')
  })

  it('disables live test checkbox when liveWritesEnabled is false', async () => {
    vi.spyOn(api, 'integrations').mockResolvedValueOnce(sampleIntegrations)
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '',
      liveWritesEnabled: false,
    })
    vi.spyOn(api, 'signalGroups').mockResolvedValueOnce(sampleGroups)

    const wrapper = mountView()
    await flushPromises()

    const checkbox = wrapper.get('[data-testid="signal-allow-live"]')
    expect((checkbox.element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.get('[data-testid="signal-live-disabled-hint"]').text()).toContain('previews only')
  })
})
