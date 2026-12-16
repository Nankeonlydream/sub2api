import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'

import type { UserMonitorView } from '@/api/channelMonitor'
import MonitorCard from '../monitor/MonitorCard.vue'

vi.mock('@/utils/featureFlags', () => ({
  isChannelMonitorQuotaVisible: () => false,
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => (key === 'monitorCommon.latencyEmpty' ? '-' : key), te: () => true }),
  }
})

function makeItem(overrides: Partial<UserMonitorView> = {}): UserMonitorView {
  return {
    id: 1,
    name: 'gpt-main',
    provider: 'openai',
    group_name: '',
    primary_model: 'gpt-6.2-sol',
    primary_status: 'operational',
    primary_latency_ms: 3008,
    primary_ping_latency_ms: 366,
    availability_7d: 91.18,
    extra_models: [],
    timeline: [],
    ...overrides,
  }
}

function metricTexts(item: UserMonitorView): string[] {
  const wrapper = mount(MonitorCard, {
    props: { item, window: '7d', availabilityValue: 91.18, countdownSeconds: 0 },
    global: { stubs: { MonitorAvailabilityRow: true, MonitorTimeline: true, Icon: true } },
  })
  return wrapper.findAll('[data-testid="monitor-metric"]').map((cell) => {
    const label = cell.find('dt').text().trim()
    const value = cell.find('dd').text().replace(/\s+/g, '')
    return `${label} ${value}`
  })
}

describe('MonitorCard passive metrics', () => {
  it('shows cache rate, availability and first token in that order', () => {
    const cells = metricTexts(
      makeItem({ cache_rate_5m: 86.04, passive_availability: 97.5, ttft_p50_ms: 1840 }),
    )
    expect(cells).toEqual([
      'monitorCommon.cacheRate 86.0%',
      'monitorCommon.passiveAvailability 97.5%',
      'monitorCommon.firstToken 1.8s',
    ])
  })

  it('drops dialog latency and endpoint ping', () => {
    const text = metricTexts(makeItem()).join(' ')
    expect(text).not.toContain('3008')
    expect(text).not.toContain('366')
  })

  it('renders placeholders without units when there is no traffic', () => {
    const cells = metricTexts(makeItem({ cache_rate_5m: null, passive_availability: null, ttft_p50_ms: null }))
    expect(cells).toEqual([
      'monitorCommon.cacheRate -',
      'monitorCommon.passiveAvailability -',
      'monitorCommon.firstToken -',
    ])
  })

  it('keeps sub-second first token in milliseconds', () => {
    expect(metricTexts(makeItem({ ttft_p50_ms: 642 }))[2]).toBe('monitorCommon.firstToken 642ms')
  })

  it('colors only availability, like the V2 cards', () => {
    const wrapper = mount(MonitorCard, {
      props: { item: makeItem({ cache_rate_5m: 30, passive_availability: 80, ttft_p50_ms: 45000 }), window: '7d', availabilityValue: 100, countdownSeconds: 0 },
      global: { stubs: { MonitorAvailabilityRow: true, MonitorTimeline: true, Icon: true } },
    })
    const values = wrapper.findAll('[data-testid="monitor-metric"] dd').map((d) => d.classes())
    expect(values[0]).toContain('text-gray-800')
    expect(values[1]).toContain('text-red-600')
    expect(values[2]).toContain('text-gray-800')
  })
})
