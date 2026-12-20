<template>
  <button
    type="button"
    class="monitor-card group text-left p-5 rounded-2xl min-h-[280px] w-full min-w-0 bg-white/70 backdrop-blur-xl border border-gray-200/80 shadow-card dark:bg-dark-800/60 dark:border-dark-700/70 hover:shadow-card-hover dark:hover:border-primary-500/30 hover:border-gray-300 transition duration-300 ease-out flex flex-col"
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
            class="shrink-0 rounded px-1.5 py-0.5"
            :class="providerBadgeClass(item.provider)"
          >
            {{ providerLabel(item.provider) }}
          </span>
          <span
            v-if="groupMultiplierLabel"
            class="min-w-0 max-w-full truncate rounded bg-gray-100 px-1.5 py-0.5 font-mono text-gray-500 dark:bg-dark-700 dark:text-gray-400"
            :title="groupMultiplierLabel"
            data-testid="monitor-card-multiplier"
          >
            {{ groupMultiplierLabel }}
          </span>
          <span
            v-else-if="metricMode === 'probe' || item.primary_model === 'quota'"
            class="min-w-0 max-w-full truncate font-mono text-xs text-gray-500 dark:text-gray-400"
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

    <MonitorMetricPair
      v-if="metricMode === 'probe'"
      primary-icon="bolt"
      :primary-label="t('monitorCommon.dialogLatency')"
      :primary-value="formatLatency(item.primary_latency_ms)"
      primary-unit="ms"
      secondary-icon="globe"
      :secondary-label="t('monitorCommon.endpointPing')"
      :secondary-value="formatLatency(item.primary_ping_latency_ms)"
      secondary-unit="ms"
    />
    <MonitorMetricPair
      v-else
      :primary-label="t('monitorCommon.cacheRate')"
      :primary-value="cacheRate.value"
      :primary-unit="cacheRate.unit"
      :secondary-label="t('monitorCommon.firstToken')"
      :secondary-value="medianFirstToken.value"
      :secondary-unit="medianFirstToken.unit"
    />

    <MonitorQuotaView v-if="quotaVisible" :snapshot="item.latest_quota" class="mt-2" />

    <div class="mt-4 border-t border-gray-100 dark:border-dark-700/60" />
    <MonitorAvailabilityRow
      :window-label="availabilityLabel"
      :value="availabilityValue"
      :samples-label="extraModelsCountLabel"
    />

    <MonitorTimeline
      class="mt-auto"
      :buckets="item.timeline"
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
import MonitorMetricPair from './MonitorMetricPair.vue'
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

const props = defineProps<{
  item: UserMonitorView
  window: MonitorWindow
  availabilityValue: number | null
  countdownSeconds: number | null
  metricMode?: 'traffic' | 'probe'
}>()

const emit = defineEmits<{
  (e: 'click'): void
}>()

const { t } = useI18n()
const { statusLabel, statusBadgeClass, providerLabel, providerBadgeClass, formatLatency, formatMonitorModel } = useChannelMonitorFormat()

const providerTintClass = computed(
  () => PROVIDER_TINT[props.item.provider] ?? 'text-gray-500 dark:text-gray-300'
)
const quotaVisible = computed(
  () => isChannelMonitorQuotaVisible() && !!props.item.latest_quota
)

function isValidMetric(value: number | null | undefined): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
}

const groupMultiplierLabel = computed(() => {
  const rate = props.item.group_rate_multiplier
  if (props.metricMode === 'probe' || !isValidMetric(rate)) return undefined
  return `${t('monitorCommon.groupMultiplier')} ${formatMultiplier(rate)}x`
})

const emptyMetric = () => ({ value: t('monitorCommon.latencyEmpty'), unit: '' })

const cacheRate = computed(() => {
  const value = props.item.cache_rate_5m
  return isValidMetric(value) ? { value: value.toFixed(1), unit: '%' } : emptyMetric()
})

const medianFirstToken = computed(() => {
  const value = props.item.ttft_p50_ms
  if (!isValidMetric(value)) return { value: '—', unit: '' }
  const ms = Math.round(value)
  return ms >= 1000 ? { value: (ms / 1000).toFixed(1), unit: 's' } : { value: String(ms), unit: 'ms' }
})

const availabilityLabel = computed(() => {
  const windowLabel = t(`channelStatus.windowTab.${props.window}`)
  return `${t('monitorCommon.availabilityPrefix')} · ${windowLabel}`
})

const extraModelsCountLabel = computed(() => {
  const count = props.item.extra_models?.length ?? 0
  return count === 0 ? undefined : t('monitorCommon.extraModelsCount', { n: count })
})
</script>

<style scoped>
/* 浅色 V1 卡片使用 Tailwind 的原始 gray 回退色，避免站点的蓝灰色覆盖。 */
html:not(.dark) .monitor-card {
  --c-neutral-50: initial;
  --c-neutral-100: initial;
  --c-neutral-200: initial;
  --c-neutral-300: initial;
  --c-neutral-400: initial;
  --c-neutral-500: initial;
  --c-neutral-900: initial;
}
</style>
