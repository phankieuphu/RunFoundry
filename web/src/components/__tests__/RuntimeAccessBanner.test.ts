import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api } from '@/api/client'
import RuntimeAccessBanner from '@/components/RuntimeAccessBanner.vue'
import { resetRuntimeInfoState } from '@/composables/useRuntimeInfo'

beforeEach(() => {
  resetRuntimeInfoState()
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('RuntimeAccessBanner', () => {
  it('renders persistent full-access warning banner when fullAccess is enabled', async () => {
    vi.spyOn(api, 'info').mockResolvedValueOnce({
      live: true,
      fullAccess: true,
      providers: ['claude', 'codex'],
    })

    const wrapper = mount(RuntimeAccessBanner)
    await flushPromises()

    const banner = wrapper.get('[data-testid="runtime-access-banner"]')
    expect(banner.attributes('role')).toBe('status')
    expect(banner.text()).toContain('Full access enabled')
    expect(banner.text()).toContain('without sandbox restrictions')
    expect(banner.text()).toContain('runfoundry restart --no-full-access')
  })

  it('hides full-access banner when fullAccess is false', async () => {
    vi.spyOn(api, 'info').mockResolvedValueOnce({
      live: true,
      fullAccess: false,
      providers: ['claude'],
    })

    const wrapper = mount(RuntimeAccessBanner)
    await flushPromises()

    expect(wrapper.find('[data-testid="runtime-access-banner"]').exists()).toBe(false)
  })

  it('renders compact Live · Full access pill when compact is true', async () => {
    vi.spyOn(api, 'info').mockResolvedValueOnce({
      live: true,
      fullAccess: true,
      providers: ['claude'],
    })

    const wrapper = mount(RuntimeAccessBanner, { props: { compact: true } })
    await flushPromises()

    const pill = wrapper.get('[data-testid="runtime-status-pill"]')
    expect(pill.text()).toBe('Live · Full access')
  })
})
