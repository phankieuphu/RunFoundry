import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import { api, ApiError, type SignalGroup, type Step } from '@/api/client'
import SignalFields from '@/components/SignalFields.vue'

const groupsFixture: SignalGroup[] = [
  { id: 'YWJj+123/==', name: 'Engineering' },
  { id: 'ZGVmZw==', name: 'Operations' },
]

afterEach(() => {
  vi.restoreAllMocks()
})

describe('SignalFields', () => {
  it('renders nothing and makes no API calls when no Signal steps exist', async () => {
    const statusSpy = vi.spyOn(api, 'signalStatus')
    const groupsSpy = vi.spyOn(api, 'signalGroups')

    const wrapper = mount(SignalFields, {
      props: {
        steps: [{ id: 'summarize', provider: 'claude', needs: [] }],
        groups: {},
        allowWrites: false,
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="signal-fields"]').exists()).toBe(false)
    expect(statusSpy).not.toHaveBeenCalled()
    expect(groupsSpy).not.toHaveBeenCalled()
  })

  it('fetches groups once, preserves raw base64 IDs, resets write confirmation on change, and validates required fields', async () => {
    const statusSpy = vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })
    const groupsSpy = vi.spyOn(api, 'signalGroups').mockResolvedValueOnce(groupsFixture)

    const steps: Step[] = [
      { id: 'report', provider: 'claude', needs: [] },
      { id: 'notify', provider: 'signal', action: 'send', groupId: '{{ input.group_id }}', needs: ['report'] },
      { id: 'notify_ops', provider: 'signal', action: 'send', needs: ['report'] },
    ]

    const groupsModel = ref<Record<string, string>>({})
    const allowWritesModel = ref(false)

    const wrapper = mount(SignalFields, {
      props: {
        steps,
        groups: groupsModel.value,
        'onUpdate:groups': (val: Record<string, string>) => {
          groupsModel.value = val
          wrapper.setProps({ groups: val })
        },
        allowWrites: allowWritesModel.value,
        'onUpdate:allowWrites': (val: boolean) => {
          allowWritesModel.value = val
          wrapper.setProps({ allowWrites: val })
        },
      },
    })
    await flushPromises()

    expect(statusSpy).toHaveBeenCalledTimes(1)
    expect(groupsSpy).toHaveBeenCalledTimes(1)

    // Accessible labels bound to selects
    expect(wrapper.get('label[for="signal-group-notify"]').text()).toContain('notify')
    expect(wrapper.get('label[for="signal-group-notify_ops"]').text()).toContain('notify_ops')

    // Blurring without selection displays accessible required-field validation alert
    const notifySelect = wrapper.get('[data-testid="signal-group-notify"]')
    await notifySelect.trigger('blur')
    expect(notifySelect.attributes('aria-invalid')).toBe('true')
    expect(wrapper.get('[data-testid="signal-group-error-notify"]').attributes('role')).toBe('alert')

    // Selecting group emits exact base64 ID and clears validation alert
    await notifySelect.setValue('YWJj+123/==')
    await flushPromises()
    expect(groupsModel.value).toEqual({ notify: 'YWJj+123/==' })
    expect(wrapper.find('[data-testid="signal-group-error-notify"]').exists()).toBe(false)

    // Live sends are allowed without a confirmation, and stay allowed after a destination change
    expect(wrapper.find('[data-testid="signal-allow-writes"]').exists()).toBe(false)
    expect(allowWritesModel.value).toBe(true)
    await wrapper.get('[data-testid="signal-group-notify_ops"]').setValue('ZGVmZw==')
    await flushPromises()
    expect(groupsModel.value).toEqual({ notify: 'YWJj+123/==', notify_ops: 'ZGVmZw==' })
    expect(allowWritesModel.value).toBe(true)
  })

  it('does not render group selectors for static group ID or direct recipient steps', async () => {
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '+••••4567',
      liveWritesEnabled: true,
    })
    const groupsSpy = vi.spyOn(api, 'signalGroups')

    const steps: Step[] = [
      { id: 'static_notify', provider: 'signal', action: 'send', groupId: 'YWJjZA==', needs: [] },
      { id: 'dm_notify', provider: 'signal', action: 'send', recipient: '+15559876543', needs: [] },
    ]

    const wrapper = mount(SignalFields, {
      props: {
        steps,
        groups: {},
        allowWrites: false,
      },
    })
    await flushPromises()

    expect(groupsSpy).not.toHaveBeenCalled()
    expect(wrapper.find('select').exists()).toBe(false)
    expect(wrapper.find('[data-testid="signal-write-notice"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="signal-preview-only"]').exists()).toBe(false)
  })

  it('shows actionable error and recovers when group discovery fails', async () => {
    vi.spyOn(api, 'signalStatus').mockResolvedValueOnce({
      configured: true,
      reachable: true,
      account: '',
      liveWritesEnabled: false,
    })
    const groupsSpy = vi
      .spyOn(api, 'signalGroups')
      .mockRejectedValueOnce(new ApiError(503, 'Signal daemon temporarily unavailable'))
      .mockResolvedValueOnce(groupsFixture)

    const wrapper = mount(SignalFields, {
      props: {
        steps: [{ id: 'notify', provider: 'signal', action: 'send', groupId: '{{ input.group_id }}', needs: [] }],
        groups: {},
        allowWrites: false,
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="signal-groups-error"]').attributes('role')).toBe('alert')
    expect(wrapper.get('[data-testid="signal-groups-error"]').text()).toContain('temporarily unavailable')

    await wrapper.get('[data-testid="signal-groups-error"] button').trigger('click')
    await flushPromises()

    expect(groupsSpy).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-testid="signal-groups-error"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="signal-group-notify"] option')).toHaveLength(3)
    expect(wrapper.get('[data-testid="signal-preview-only"]').text()).toContain('not running live')
  })

  it('allows live sends automatically when the server runs live', async () => {
    vi.spyOn(api, 'signalStatus').mockResolvedValue({ configured: true, reachable: true, account: '', liveWritesEnabled: true })
    const allowWrites = ref(false)
    mount(SignalFields, {
      props: {
        steps: [{ id: 'dm_notify', provider: 'signal', action: 'send', recipient: '+15559876543', needs: [] }],
        groups: {},
        allowWrites: false,
        'onUpdate:allowWrites': (v: boolean) => (allowWrites.value = v),
      },
    })
    await flushPromises()
    expect(allowWrites.value).toBe(true)
  })

  it('does not allow live sends when the server disables them', async () => {
    vi.spyOn(api, 'signalStatus').mockResolvedValue({ configured: true, reachable: true, account: '', liveWritesEnabled: false })
    const allowWrites = ref(false)
    const wrapper = mount(SignalFields, {
      props: {
        steps: [{ id: 'dm_notify', provider: 'signal', action: 'send', recipient: '+15559876543', needs: [] }],
        groups: {},
        allowWrites: false,
        'onUpdate:allowWrites': (v: boolean) => (allowWrites.value = v),
      },
    })
    await flushPromises()
    expect(allowWrites.value).toBe(false)
    expect(wrapper.find('[data-testid="signal-preview-only"]').exists()).toBe(true)
  })
})
