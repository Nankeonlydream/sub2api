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
    props: { item, countdownSeconds: 0 },
    global: { stubs: { MonitorTimeline: true, Icon: true } },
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
      makeItem({ cache_rate_5m: 86.04, availability_7d: 97.5, ttft_p50_ms: 1840 }),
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
    const cells = metricTexts(makeItem({ cache_rate_5m: null, primary_status: '', ttft_p50_ms: null }))
    expect(cells).toEqual([
      'monitorCommon.cacheRate -',
      'monitorCommon.passiveAvailability -',
      'monitorCommon.firstToken -',
    ])
  })

  it('uses the 7-day probe availability instead of the 1-hour passive rate', () => {
    const cells = metricTexts(makeItem({ availability_7d: 83.33, passive_availability: 100 }))
    expect(cells[1]).toBe('monitorCommon.passiveAvailability 83.3%')
  })

  it('keeps sub-second first token in milliseconds', () => {
    expect(metricTexts(makeItem({ ttft_p50_ms: 642 }))[2]).toBe('monitorCommon.firstToken 642ms')
  })

  function availabilityClasses(item: UserMonitorView): string[] {
    const wrapper = mount(MonitorCard, {
      props: { item, countdownSeconds: 0 },
      global: { stubs: { MonitorTimeline: true, Icon: true } },
    })
    return wrapper.findAll('[data-testid="monitor-metric"] dd')[1].classes()
  }

  it('colors only availability, like the V2 cards', () => {
    const wrapper = mount(MonitorCard, {
      props: { item: makeItem({ cache_rate_5m: 30, availability_7d: 99, ttft_p50_ms: 45000 }), countdownSeconds: 0 },
      global: { stubs: { MonitorTimeline: true, Icon: true } },
    })
    const values = wrapper.findAll('[data-testid="monitor-metric"] dd').map((d) => d.classes())
    expect(values[0]).toContain('text-gray-800')
    expect(values[1]).toContain('text-emerald-600')
    expect(values[2]).toContain('text-gray-800')
  })

  it('stays green above the V2 warning threshold even when not near 100%', () => {
    expect(availabilityClasses(makeItem({ availability_7d: 97 }))).toContain('text-emerald-600')
    expect(availabilityClasses(makeItem({ availability_7d: 99.8 }))).toContain('text-emerald-600')
  })

  it('falls back to the neutral color instead of yellow or red when unhealthy', () => {
    for (const percent of [95, 94, 80, 0]) {
      const classes = availabilityClasses(makeItem({ availability_7d: percent }))
      expect(classes).toContain('text-gray-800')
      expect(classes).not.toContain('text-amber-600')
      expect(classes).not.toContain('text-red-600')
    }
  })

  it('does not render the duplicated availability row below the metrics', () => {
    const wrapper = mount(MonitorCard, {
      props: { item: makeItem({ availability_7d: 99.8 }), countdownSeconds: 0 },
      global: { stubs: { MonitorTimeline: true, Icon: true } },
    })
    expect(wrapper.text()).not.toContain('monitorCommon.availabilityPrefix')
    expect(wrapper.text()).not.toContain('monitorCommon.extraModelsCount')
  })
})
