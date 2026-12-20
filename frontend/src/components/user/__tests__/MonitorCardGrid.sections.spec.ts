import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'

import type { UserMonitorDetail, UserMonitorView } from '@/api/channelMonitor'
import MonitorCardGrid from '../monitor/MonitorCardGrid.vue'
import MonitorCard from '../monitor/MonitorCard.vue'

vi.mock('@/utils/featureFlags', () => ({
  isChannelMonitorQuotaVisible: () => false,
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => (params ? `${key}:${JSON.stringify(params)}` : key),
      te: () => true,
    }),
  }
})

function makeItem(overrides: Partial<UserMonitorView> = {}): UserMonitorView {
  return {
    id: 1,
    name: 'monitor',
    provider: 'openai',
    group_name: '',
    primary_model: 'gpt-6.3-astra',
    primary_status: 'operational',
    primary_latency_ms: 100,
    primary_ping_latency_ms: 10,
    availability_7d: 100,
    extra_models: [],
    timeline: [],
    ...overrides,
  }
}

function mountGrid(
  items: UserMonitorView[],
  window: '7d' | '15d' | '30d' = '7d',
  detailCache: Record<number, UserMonitorDetail> = {},
) {
  return mount(MonitorCardGrid, {
    props: { items, window, countdownSeconds: 0, loading: false, detailCache },
    global: {
      stubs: {
        MonitorMetricPair: true,
        MonitorTimeline: true,
      },
    },
  })
}

describe('MonitorCardGrid sections', () => {
  it('groups by section name in first-seen order and keeps server order inside a section', () => {
    const wrapper = mountGrid([
      makeItem({ id: 1, name: 'gpt-a', group_name: 'GPT' }),
      makeItem({ id: 2, name: 'claude-a', provider: 'anthropic', group_name: 'Claude' }),
      makeItem({ id: 3, name: 'gpt-b', group_name: 'GPT' }),
    ])
    const sections = wrapper.findAll('[data-testid="monitor-section"]')
    expect(sections).toHaveLength(2)
    expect(sections[0].find('h2').text()).toBe('GPT')
    expect(sections[0].findComponent(MonitorCard).text()).not.toContain('GPT')
    expect(sections[0].findAllComponents(MonitorCard).map(c => c.props('item').id)).toEqual([1, 3])
    expect(sections[1].find('h2').text()).toBe('Claude')
  })

  it('falls back to provider sections when no section name is set', () => {
    const wrapper = mountGrid([
      makeItem({ id: 1, provider: 'openai' }),
      makeItem({ id: 2, provider: 'anthropic' }),
    ])
    const titles = wrapper.findAll('[data-testid="monitor-section"] h2').map(h => h.text())
    expect(titles).toEqual(['monitorCommon.providers.openai', 'monitorCommon.providers.anthropic'])
  })

  it('renders a flat grid without headers when there is only one section', () => {
    const wrapper = mountGrid([makeItem({ id: 1 }), makeItem({ id: 2 })])
    expect(wrapper.findAll('[data-testid="monitor-section"]')).toHaveLength(1)
    expect(wrapper.find('h2').exists()).toBe(false)
  })

  it('keeps the section multiplier and shows it on cards with a known rate', () => {
    const wrapper = mountGrid([
      makeItem({ id: 1, group_name: '薅羊毛', group_rate_multiplier: 0.035 }),
      makeItem({ id: 2, group_name: '薅羊毛', group_rate_multiplier: 0.035 }),
      makeItem({ id: 3, group_name: '均衡', group_rate_multiplier: null }),
    ])
    expect(wrapper.findAll('[data-testid="monitor-card-multiplier"]').map(badge => badge.text()))
      .toEqual(['monitorCommon.groupMultiplier 0.035x', 'monitorCommon.groupMultiplier 0.035x'])
    const badges = wrapper.findAll('[data-testid="monitor-section-multiplier"]')
    expect(badges).toHaveLength(1)
    expect(badges[0].text()).toBe('monitorCommon.groupMultiplier 0.035x')
    expect(wrapper.find('[data-testid="monitor-section-count"]').text()).toBe('monitorCommon.sectionModelCount:{"n":2}')
  })

  it('uses cached detail availability for the selected 15-day window', () => {
    const wrapper = mountGrid(
      [makeItem({ id: 17, primary_model: 'gpt-6.3-astra' })],
      '15d',
      {
        17: {
          id: 17,
          name: 'monitor',
          provider: 'openai',
          group_name: '',
          models: [{
            model: 'gpt-6.3-astra',
            latest_status: 'operational',
            latest_latency_ms: 100,
            availability_7d: 100,
            availability_15d: 92.5,
            availability_30d: 90,
            avg_latency_7d_ms: 100,
          }],
        },
      },
    )
    expect(wrapper.findComponent(MonitorCard).props('availabilityValue')).toBe(92.5)
  })

  it('shows a range when cards in one section resolve different multipliers', () => {
    const wrapper = mountGrid([
      makeItem({ id: 1, group_name: 'GPT', group_rate_multiplier: 0.1 }),
      makeItem({ id: 2, group_name: 'GPT', group_rate_multiplier: 0.03 }),
    ])
    expect(wrapper.find('[data-testid="monitor-section-multiplier"]').text()).toBe('monitorCommon.groupMultiplier 0.03–0.10x')
    expect(wrapper.findAll('[data-testid="monitor-card-multiplier"]').map(badge => badge.text()))
      .toEqual(['monitorCommon.groupMultiplier 0.10x', 'monitorCommon.groupMultiplier 0.03x'])
  })
})
