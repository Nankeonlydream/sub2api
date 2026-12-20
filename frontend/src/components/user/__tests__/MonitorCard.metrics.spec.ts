import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'

import type { UserMonitorView } from '@/api/channelMonitor'
import zh from '@/i18n/locales/zh/dashboard'
import en from '@/i18n/locales/en/dashboard'
import MonitorCard from '../monitor/MonitorCard.vue'
import MonitorTimeline from '../monitor/MonitorTimeline.vue'

vi.mock('@/utils/featureFlags', () => ({
  isChannelMonitorQuotaVisible: () => false,
}))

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

function mountCard(item: UserMonitorView, options: {
  window?: '7d' | '15d' | '30d'
  availabilityValue?: number
  locale?: 'zh' | 'en'
  metricMode?: 'traffic' | 'probe'
} = {}) {
  const i18n = createI18n({ legacy: false, locale: options.locale ?? 'zh', messages: { zh, en } })
  return mount(MonitorCard, {
    props: {
      item,
      window: options.window ?? '7d',
      availabilityValue: options.availabilityValue ?? item.availability_7d,
      countdownSeconds: 30,
      metricMode: options.metricMode,
    },
    global: { plugins: [i18n] },
  })
}

describe('MonitorCard V1 appearance', () => {
  it('shows one-hour traffic metrics with the median TTFT and its sample count', () => {
    const item = makeItem({ cache_rate_5m: 86.04, ttft_p50_ms: 1840, ttft_sample_count: 20 })
    const wrapper = mountCard(item)
    expect(wrapper.classes()).toContain('min-h-[280px]')
    expect(wrapper.text()).toContain('缓存率86.0%')
    expect(wrapper.text()).toContain('首 TOKEN20 个样本1.8s')
    expect(wrapper.text()).not.toContain('近 1 小时')
    expect(wrapper.text()).not.toContain('样本不足')
    expect(wrapper.text()).not.toContain('3008ms')
    expect(wrapper.text()).not.toContain('monitorCommon.')
    const english = mountCard(item, { locale: 'en' })
    expect(english.text()).toContain('Cache rate86.0%')
    expect(english.text()).toContain('First token20 samples1.8s')
  })

  it('marks fewer than 20 samples while keeping the median visible', () => {
    const item = makeItem({ ttft_p50_ms: 642, ttft_sample_count: 19 })
    expect(mountCard(item).text()).toContain('19 个样本 · 样本不足642ms')
    expect(mountCard({ ...item, ttft_sample_count: 1 }, { locale: 'en' }).text())
      .toContain('1 sample · Low sample count642ms')
  })

  it('distinguishes a measured zero from unavailable data', () => {
    const wrapper = mountCard(makeItem({ cache_rate_5m: 0, ttft_p50_ms: 0, ttft_sample_count: 1 }))
    expect(wrapper.text()).toContain('缓存率0.0%')
    expect(wrapper.text()).toContain('1 个样本 · 样本不足0ms')
    const missing = mountCard(makeItem({ cache_rate_5m: null, ttft_p50_ms: null, ttft_sample_count: 0 }))
    expect(missing.text()).toContain('缓存率-')
    expect(missing.text()).toContain('首 TOKEN0 个样本—')
    expect(missing.text()).not.toContain('—ms')
    expect(missing.text()).not.toContain('-%')
    expect(mountCard(makeItem()).text()).toContain('首 TOKEN—')
  })

  it('keeps probe metrics for the public card variant', () => {
    const wrapper = mountCard(makeItem({
      primary_latency_ms: 952,
      primary_ping_latency_ms: 23,
      ttft_p50_ms: 642,
      ttft_sample_count: 19,
    }), { metricMode: 'probe' })
    expect(wrapper.text()).toContain('对话延迟952ms')
    expect(wrapper.text()).toContain('端点 PING23ms')
    expect(wrapper.text()).not.toContain('19 个样本')
    expect(wrapper.text()).not.toContain('642ms')
  })

  it('keeps 60 slots and shows the newest probe at the right edge', () => {
    const wrapper = mountCard(makeItem({
      availability_7d: 98.4,
      timeline: [{ status: 'operational', latency_ms: 952, ping_latency_ms: 23, checked_at: new Date().toISOString() }],
    }))
    expect(wrapper.text()).toContain('可用性 · 7 天98.40%')
    const timeline = wrapper.getComponent(MonitorTimeline)
    expect(timeline.text()).toContain('近 60 次记录')
    expect(timeline.text()).toContain('30s 后刷新')
    const bars = timeline.findAll('[title]')
    expect(bars).toHaveLength(60)
    expect(bars[0].attributes('title')).toBe('')
    expect(bars[59].attributes('title')).toContain('正常 · 952ms')
  })

  it('shows the model name beside the provider badge', () => {
    const wrapper = mountCard(makeItem())
    expect(wrapper.get('[data-testid="monitor-card-model"]').text()).toContain('gpt-6.2-sol')
  })

  it('shows the selected availability window and extra model count', () => {
    const wrapper = mountCard(
      makeItem({ extra_models: [{ model: 'gpt-mini', status: 'operational', latency_ms: 90 }] }),
      { window: '15d', availabilityValue: 82.25 },
    )
    expect(wrapper.text()).toContain('可用性 · 15 天')
    expect(wrapper.text()).toContain('82.25')
    expect(wrapper.text()).toContain('另有 1 个模型')
  })
})
