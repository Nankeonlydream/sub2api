<template>
  <!-- 与 V2 被动监控卡片同款：无图标、小号标签、数值和单位同字号 -->
  <dl class="mt-5 grid grid-cols-2 gap-2">
    <div
      v-for="metric in metrics"
      :key="metric.label"
      class="min-w-0 rounded-2xl border border-gray-100 bg-gray-50/70 px-2.5 py-3 dark:border-dark-700/60 dark:bg-dark-900/40"
      data-testid="monitor-metric"
    >
      <dt class="truncate text-[10px] tracking-wide text-gray-500 dark:text-gray-400" :title="metric.label">
        {{ metric.label }}
      </dt>
      <dd
        class="mt-1.5 font-mono text-base font-semibold tabular-nums"
        :class="metric.valueClass || 'text-gray-800 dark:text-gray-100'"
      >
        {{ metric.value }}{{ metric.unit }}
      </dd>
    </div>
  </dl>
</template>

<script setup lang="ts">
export interface MonitorMetricItem {
  label: string
  value: string
  unit: string
  valueClass?: string
}

defineProps<{
  metrics: MonitorMetricItem[]
}>()
</script>
