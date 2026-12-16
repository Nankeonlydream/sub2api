<template>
  <button
    type="button"
    class="group text-left p-5 rounded-2xl w-full bg-white/70 backdrop-blur-xl border border-gray-200/80 shadow-card dark:bg-dark-800/60 dark:border-dark-700/70 hover:-translate-y-1 hover:shadow-card-hover dark:hover:border-primary-500/30 hover:border-gray-300 transition-all duration-300 ease-out flex flex-col"
    @click="emit('click')"
  >
    <!-- Header: icon + name/model + status chip -->
    <div class="flex items-start gap-3">
      <span
        class="w-9 h-9 rounded-xl ring-1 ring-black/5 dark:ring-white/10 grid place-items-center flex-shrink-0"
        :class="[providerGradient(item.provider), providerTintClass]"
      >
        <ProviderIcon :provider="item.provider" :size="20" />
      </span>
      <div class="flex-1 min-w-0">
        <div class="text-base font-semibold truncate text-gray-900 dark:text-gray-100">
          {{ item.name }}
        </div>
        <!-- 平台标签 + 分组倍率 -->
        <div class="mt-1 flex min-w-0 flex-wrap items-center gap-1 text-[10px]">
          <span
            class="rounded px-1.5 py-0.5 font-medium flex-shrink-0"
            :class="providerBadgeClass(item.provider)"
          >
            {{ providerLabel(item.provider) }}
          </span>
          <span
            v-if="item.group_rate_multiplier != null"
            class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-gray-500 dark:bg-dark-700 dark:text-gray-400"
          >
            {{ t('monitorCommon.groupMultiplier') }} {{ formatMultiplier(item.group_rate_multiplier) }}x
          </span>
        </div>
      </div>
      <span
        class="px-2.5 py-1 rounded-full text-xs font-semibold flex-shrink-0"
        :class="statusBadgeClass(item.primary_status)"
      >
        {{ statusLabel(item.primary_status) }}
      </span>
    </div>

    <!-- Metrics -->
    <!-- 缓存率 / 首 Token：同分组同模型近 1 小时真实流量；可用率：主模型近 7 天探测可用率 -->
    <MonitorMetricPair :metrics="metrics" />

    <!-- 配额模式：最新用量/余额快照（服务端已按系统开关剥离，此处 flag 为纵深防御） -->
    <MonitorQuotaView v-if="quotaVisible" :snapshot="item.latest_quota" class="mt-2" />

    <!-- Timeline -->
    <MonitorTimeline
      :buckets="item.timeline"
      :length="18"
      :countdown-seconds="countdownSeconds"
    />
  </button>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UserMonitorView } from '@/api/channelMonitor'
import {
  useChannelMonitorFormat,
  providerGradient,
} from '@/composables/useChannelMonitorFormat'
import { isChannelMonitorQuotaVisible } from '@/utils/featureFlags'
import { formatMultiplier } from '@/utils/formatters'
import ProviderIcon from './ProviderIcon.vue'
import MonitorMetricPair, { type MonitorMetricItem } from './MonitorMetricPair.vue'
import MonitorTimeline from './MonitorTimeline.vue'
import MonitorQuotaView from '@/components/common/MonitorQuotaView.vue'

// 图标配色与 utils/platformColors.ts 的平台色对齐（新 4 家 + ollama_cloud）。
const PROVIDER_TINT: Record<string, string> = {
  openai: 'text-emerald-600 dark:text-emerald-300',
  anthropic: 'text-orange-600 dark:text-orange-300',
  gemini: 'text-sky-600 dark:text-sky-300',
  grok: 'text-zinc-700 dark:text-zinc-200',
  antigravity: 'text-purple-600 dark:text-purple-300',
  kimi: 'text-pink-600 dark:text-pink-300',
  zhipu: 'text-indigo-600 dark:text-indigo-300',
  deepseek: 'text-teal-600 dark:text-teal-300',
  opencode_go: 'text-amber-700 dark:text-amber-300',
  ollama_cloud: 'text-stone-600 dark:text-stone-300',
}

const props = defineProps<{
  item: UserMonitorView
  countdownSeconds: number
}>()

const emit = defineEmits<{
  (e: 'click'): void
}>()

const { t } = useI18n()
const {
  statusLabel,
  statusBadgeClass,
  providerLabel,
  providerBadgeClass,
} = useChannelMonitorFormat()

const providerTintClass = computed(() =>
  PROVIDER_TINT[props.item.provider] ?? 'text-gray-500 dark:text-gray-300'
)

const quotaVisible = computed(
  () => isChannelMonitorQuotaVisible() && !!props.item.latest_quota
)

type MetricDisplay = Omit<MonitorMetricItem, 'label'>

function finiteOrNull(v: number | null | undefined): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null
}

function emptyMetric(): MetricDisplay {
  return { value: t('monitorCommon.latencyEmpty'), unit: '' }
}

// 与 V2 被动监控一致：只有健康时才用绿色，其余保持中性色，不再分黄/红档。
// 健康阈值对齐后端 channel_monitor_v2 默认值 —— 错误率 < 5%（即可用率 > 95%）算健康。
const V2_WARNING_ERROR_RATE = 0.05
const HEALTHY_TEXT_CLASS = 'text-emerald-600 dark:text-emerald-300'

function isAvailabilityHealthy(percent: number): boolean {
  return 1 - percent / 100 < V2_WARNING_ERROR_RATE
}

// 与 V2 被动监控卡片一致：缓存率、首 Token 用中性色，只有可用率按健康度着色。
const cacheRate = computed<MetricDisplay>(() => {
  const v = finiteOrNull(props.item.cache_rate_5m)
  if (v === null) return emptyMetric()
  return { value: v.toFixed(1), unit: '%' }
})

// 可用率取主模型近 7 天探测可用率（与后台「7 天可用率」列同源），
// 尚无探测记录（primary_status 为空）时显示占位符。
const availability7d = computed<MetricDisplay>(() => {
  const v = finiteOrNull(props.item.availability_7d)
  if (v === null || !props.item.primary_status) return emptyMetric()
  return {
    value: v.toFixed(1),
    unit: '%',
    valueClass: isAvailabilityHealthy(v) ? HEALTHY_TEXT_CLASS : undefined,
  }
})

// 与 V2 一致：1s 以上显示秒（保留 1 位），否则显示毫秒。
const firstToken = computed<MetricDisplay>(() => {
  const v = finiteOrNull(props.item.ttft_p50_ms)
  if (v === null) return emptyMetric()
  return v >= 1000
    ? { value: (v / 1000).toFixed(1), unit: 's' }
    : { value: String(Math.round(v)), unit: 'ms' }
})

const metrics = computed<MonitorMetricItem[]>(() => [
  { label: t('monitorCommon.cacheRate'), ...cacheRate.value },
  { label: t('monitorCommon.passiveAvailability'), ...availability7d.value },
  { label: t('monitorCommon.firstToken'), ...firstToken.value },
])
</script>
