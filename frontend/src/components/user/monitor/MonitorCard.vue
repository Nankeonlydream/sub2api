<template>
  <button
    type="button"
    class="group text-left p-5 rounded-2xl min-h-[280px] w-full bg-white/70 backdrop-blur-xl border border-gray-200/80 shadow-card dark:bg-dark-800/60 dark:border-dark-700/70 hover:-translate-y-1 hover:shadow-card-hover dark:hover:border-primary-500/30 hover:border-gray-300 transition-all duration-300 ease-out flex flex-col"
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
        <!-- 与 V2 卡片一致：平台、模型用同款小标签；倍率统一显示在分区标题 -->
        <div class="mt-1 flex min-w-0 flex-wrap items-center gap-1 text-[10px]">
          <span
            class="rounded px-1.5 py-0.5 font-medium flex-shrink-0"
            :class="providerBadgeClass(item.provider)"
          >
            {{ providerLabel(item.provider) }}
          </span>
          <!-- 纯配额模式主模型是占位符 "quota"，展示层替换为本地化「配额」标签 -->
          <span
            class="min-w-0 max-w-full truncate rounded bg-gray-100 px-1.5 py-0.5 font-mono text-gray-500 dark:bg-dark-700 dark:text-gray-400"
            :title="formatMonitorModel(item.primary_model)"
            data-testid="monitor-card-model"
          >
            {{ formatMonitorModel(item.primary_model) }}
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
    <!-- 与 V2 被动监控一致：缓存率 / 可用率 / 首 Token，均为同分组同模型近 1 小时真实流量 -->
    <MonitorMetricPair :metrics="metrics" />

    <!-- 配额模式：最新用量/余额快照（服务端已按系统开关剥离，此处 flag 为纵深防御） -->
    <MonitorQuotaView v-if="quotaVisible" :snapshot="item.latest_quota" class="mt-2" />

    <!-- Divider -->
    <div class="mt-4 border-t border-gray-100 dark:border-dark-700/60"></div>

    <!-- Availability row -->
    <MonitorAvailabilityRow
      :window-label="availabilityLabel"
      :value="availabilityValue"
      :samples-label="extraModelsCountLabel"
    />

    <!-- Timeline -->
    <MonitorTimeline
      :buckets="item.timeline"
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
import { LATENCY_TEXT_CLASSES, type LatencySeverity } from '@/utils/latencyHealth'
import ProviderIcon from './ProviderIcon.vue'
import MonitorMetricPair, { type MonitorMetricItem } from './MonitorMetricPair.vue'
import MonitorAvailabilityRow from './MonitorAvailabilityRow.vue'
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
  window: '7d' | '15d' | '30d'
  availabilityValue: number | null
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
  formatMonitorModel,
} = useChannelMonitorFormat()

const providerTintClass = computed(() =>
  PROVIDER_TINT[props.item.provider] ?? 'text-gray-500 dark:text-gray-300'
)

const quotaVisible = computed(
  () => isChannelMonitorQuotaVisible() && !!props.item.latest_quota
)

const availabilityLabel = computed(() => {
  const win = t(`channelStatus.windowTab.${props.window}`)
  return `${t('monitorCommon.availabilityPrefix')} · ${win}`
})

type MetricDisplay = Omit<MonitorMetricItem, 'label'>

function finiteOrNull(v: number | null | undefined): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null
}

function emptyMetric(): MetricDisplay {
  return { value: t('monitorCommon.latencyEmpty'), unit: '' }
}

// 可用率分档：99% 及以上正常，95-99 偏低，90-95 较差，90 以下严重。
function availabilitySeverity(percent: number): LatencySeverity {
  if (percent >= 99) return 'good'
  if (percent >= 95) return 'warn'
  if (percent >= 90) return 'slow'
  return 'critical'
}

// 与 V2 被动监控卡片一致：缓存率、首 Token 用中性色，只有可用率按健康度着色。
const cacheRate = computed<MetricDisplay>(() => {
  const v = finiteOrNull(props.item.cache_rate_5m)
  if (v === null) return emptyMetric()
  return { value: v.toFixed(1), unit: '%' }
})

const passiveAvailability = computed<MetricDisplay>(() => {
  const v = finiteOrNull(props.item.passive_availability)
  if (v === null) return emptyMetric()
  return { value: v.toFixed(1), unit: '%', valueClass: LATENCY_TEXT_CLASSES[availabilitySeverity(v)] }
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
  { label: t('monitorCommon.passiveAvailability'), ...passiveAvailability.value },
  { label: t('monitorCommon.firstToken'), ...firstToken.value },
])

const extraModelsCountLabel = computed(() => {
  const count = props.item.extra_models?.length ?? 0
  if (count === 0) return undefined
  return t('monitorCommon.extraModelsCount', { n: count })
})
</script>
