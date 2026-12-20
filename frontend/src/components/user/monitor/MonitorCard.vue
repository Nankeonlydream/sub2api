<template>
  <button
    type="button"
    class="group text-left p-5 rounded-2xl w-full bg-white/70 backdrop-blur-xl border border-gray-200/80 shadow-card dark:bg-dark-800/60 dark:border-dark-700/70 hover:-translate-y-1 hover:shadow-card-hover dark:hover:border-primary-500/30 hover:border-gray-300 transition-all duration-300 ease-out flex flex-col"
    @click="emit('click')"
  >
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
        <div class="mt-1 flex min-w-0 flex-wrap items-center gap-1 text-[10px]">
          <span
            class="rounded px-1.5 py-0.5 font-medium flex-shrink-0"
            :class="providerBadgeClass(item.provider)"
          >
            {{ providerLabel(item.provider) }}
          </span>
          <span
            v-if="showMultiplier && item.group_rate_multiplier != null"
            class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-gray-500 dark:bg-dark-700 dark:text-gray-400"
            data-testid="monitor-card-multiplier"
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

    <MonitorMetricPair :metrics="metrics" />

    <MonitorQuotaView v-if="quotaVisible" :snapshot="item.latest_quota" class="mt-2" />

    <div class="mt-4 border-t border-gray-100 dark:border-dark-700/60" />
    <MonitorAvailabilityRow
      :window-label="availabilityLabel"
      :value="availabilityValue"
      :samples-label="extraModelsCountLabel"
    />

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
import type { MonitorWindow } from './MonitorHero.vue'
import { useChannelMonitorFormat, providerGradient } from '@/composables/useChannelMonitorFormat'
import { isChannelMonitorQuotaVisible } from '@/utils/featureFlags'
import { formatMultiplier } from '@/utils/formatters'
import ProviderIcon from './ProviderIcon.vue'
import MonitorMetricPair, { type MonitorMetricItem } from './MonitorMetricPair.vue'
import MonitorAvailabilityRow from './MonitorAvailabilityRow.vue'
import MonitorTimeline from './MonitorTimeline.vue'
import MonitorQuotaView from '@/components/common/MonitorQuotaView.vue'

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

const props = withDefaults(defineProps<{
  item: UserMonitorView
  window: MonitorWindow
  availabilityValue: number | null
  countdownSeconds: number | null
  showMultiplier?: boolean
}>(), {
  showMultiplier: true,
})

const emit = defineEmits<{
  (e: 'click'): void
}>()

const { t } = useI18n()
const { statusLabel, statusBadgeClass, providerLabel, providerBadgeClass } = useChannelMonitorFormat()

const providerTintClass = computed(
  () => PROVIDER_TINT[props.item.provider] ?? 'text-gray-500 dark:text-gray-300'
)
const quotaVisible = computed(
  () => isChannelMonitorQuotaVisible() && !!props.item.latest_quota
)

type MetricDisplay = Omit<MonitorMetricItem, 'label'>

function finiteOrNull(value: number | null | undefined): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

function emptyMetric(): MetricDisplay {
  return { value: t('monitorCommon.latencyEmpty'), unit: '' }
}

const cacheRate = computed<MetricDisplay>(() => {
  const value = finiteOrNull(props.item.cache_rate_5m)
  return value === null ? emptyMetric() : { value: value.toFixed(1), unit: '%' }
})

const firstToken = computed<MetricDisplay>(() => {
  const value = finiteOrNull(props.item.ttft_p50_ms)
  if (value === null) return emptyMetric()
  return value >= 1000
    ? { value: (value / 1000).toFixed(1), unit: 's' }
    : { value: String(Math.round(value)), unit: 'ms' }
})

const metrics = computed<MonitorMetricItem[]>(() => [
  { label: t('monitorCommon.cacheRate'), ...cacheRate.value },
  { label: t('monitorCommon.firstToken'), ...firstToken.value },
])

const availabilityLabel = computed(() => {
  const windowLabel = t(`channelStatus.windowTab.${props.window}`)
  return `${t('monitorCommon.availabilityPrefix')} · ${windowLabel}`
})

const extraModelsCountLabel = computed(() => {
  const count = props.item.extra_models?.length ?? 0
  return count === 0 ? undefined : t('monitorCommon.extraModelsCount', { n: count })
})
</script>
