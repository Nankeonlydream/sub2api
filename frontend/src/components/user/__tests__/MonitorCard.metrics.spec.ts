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

function mountCard(item: UserMonitorView, options: { window?: '7d' | '15d' | '30d'; availabilityValue?: number | null } = {}) {
  return mount(MonitorCard, {
    props: {
      item,
      window: options.window ?? '7d',
      availabilityValue: options.availabilityValue ?? item.availability_7d,
      countdownSeconds: 0,
    },
    global: { stubs: { MonitorTimeline: true, Icon: true } },
  })
}

function metricTexts(item: UserMonitorView): string[] {
  const wrapper = mountCard(item)
  return wrapper.findAll('[data-testid="monitor-metric"]').map((cell) => {
    const label = cell.find('dt').text().trim()
    const value = cell.find('dd').text().replace(/\s+/g, '')
    return `${label} ${value}`
  })
}

describe('MonitorCard passive metrics', () => {
  it('keeps cache rate and first-token metrics', () => {
    const cells = metricTexts(makeItem({ cache_rate_5m: 86.04, ttft_p50_ms: 1840 }))
    expect(cells).toEqual([
      'monitorCommon.cacheRate 86.0%',
      'monitorCommon.firstToken 1.8s',
    ])
  })

  it('drops dialog latency and endpoint ping', () => {
    const text = metricTexts(makeItem()).join(' ')
    expect(text).not.toContain('3008')
    expect(text).not.toContain('366')
  })

  it('renders placeholders without units when there is no traffic', () => {
    const cells = metricTexts(makeItem({ cache_rate_5m: null, ttft_p50_ms: null }))
    expect(cells).toEqual([
      'monitorCommon.cacheRate -',
      'monitorCommon.firstToken -',
    ])
  })

  it('keeps sub-second first token in milliseconds', () => {
    expect(metricTexts(makeItem({ ttft_p50_ms: 642 }))[1]).toBe('monitorCommon.firstToken 642ms')
  })

  it('shows the selected availability window and sample count', () => {
    const wrapper = mountCard(
      makeItem({ extra_models: [{ model: 'gpt-mini', status: 'operational', latency_ms: 90 }] }),
      { window: '15d', availabilityValue: 82.25 },
    )
    expect(wrapper.text()).toContain('channelStatus.windowTab.15d')
    expect(wrapper.text()).toContain('82.25')
    expect(wrapper.text()).toContain('monitorCommon.extraModelsCount')
  })
})
