<template>
  <div>
    <div
      v-if="loading && items.length === 0"
      class="grid gap-5 grid-cols-1 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4"
    >
      <div
        v-for="i in 6"
        :key="i"
        class="p-5 rounded-2xl min-h-[280px] bg-white/70 dark:bg-dark-800/60 border border-gray-200/80 dark:border-dark-700/70 animate-pulse"
      >
        <div class="flex items-start gap-3">
          <div class="w-9 h-9 rounded-xl bg-gray-200 dark:bg-dark-700"></div>
          <div class="flex-1 space-y-2">
            <div class="h-4 w-2/3 rounded bg-gray-200 dark:bg-dark-700"></div>
            <div class="h-3 w-1/2 rounded bg-gray-200 dark:bg-dark-700"></div>
          </div>
          <div class="h-6 w-16 rounded-full bg-gray-200 dark:bg-dark-700"></div>
        </div>
        <div class="mt-5 grid grid-cols-2 gap-2">
          <div class="h-16 rounded-xl bg-gray-100 dark:bg-dark-900/40"></div>
          <div class="h-16 rounded-xl bg-gray-100 dark:bg-dark-900/40"></div>
        </div>
        <div class="mt-6 h-5 w-full rounded bg-gray-100 dark:bg-dark-900/40"></div>
      </div>
    </div>

    <EmptyState
      v-else-if="items.length === 0"
      :title="t('channelStatus.empty.title')"
      :description="t('channelStatus.empty.description')"
    />

    <div v-else class="space-y-8">
      <section
        v-for="section in sections"
        :key="section.key"
        data-testid="monitor-section"
      >
        <div
          v-if="showSectionHeaders"
          class="mb-3 flex items-center gap-2"
        >
          <!-- 与 V2 分组标题一致：圆形平台图标 + 标题 + 倍率 + 胶囊计数 -->
          <span
            class="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-200"
            data-testid="monitor-section-icon"
          >
            <ProviderIcon :provider="section.provider" :size="19" />
          </span>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">
            {{ section.title }}
          </h2>
          <span
            v-if="section.multiplierLabel"
            class="rounded-full bg-emerald-50 px-2.5 py-0.5 text-sm font-semibold text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300"
            :title="t('monitorCommon.groupMultiplier')"
            data-testid="monitor-section-multiplier"
          >
            {{ t('monitorCommon.groupMultiplier') }} {{ section.multiplierLabel }}
          </span>
          <span
            class="rounded-full bg-gray-100 px-2.5 py-0.5 text-sm text-gray-500 dark:bg-dark-700 dark:text-gray-400"
            data-testid="monitor-section-count"
          >
            {{ t('monitorCommon.sectionModelCount', { n: section.items.length }) }}
          </span>
        </div>
        <div class="grid gap-5 grid-cols-1 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
          <MonitorCard
            v-for="item in section.items"
            :key="item.id"
            :item="item"
            :window="window"
            :availability-value="resolveAvailability(item)"
            :countdown-seconds="countdownSeconds"
            @click="emit('cardClick', item)"
          />
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UserMonitorView, UserMonitorDetail } from '@/api/channelMonitor'
import { useChannelMonitorFormat } from '@/composables/useChannelMonitorFormat'
import EmptyState from '@/components/common/EmptyState.vue'
import { formatMultiplier } from '@/utils/formatters'
import MonitorCard from './MonitorCard.vue'
import ProviderIcon from './ProviderIcon.vue'

const props = defineProps<{
  items: UserMonitorView[]
  window: '7d' | '15d' | '30d'
  countdownSeconds: number
  loading: boolean
  detailCache: Record<number, UserMonitorDetail>
}>()

const emit = defineEmits<{
  (e: 'cardClick', item: UserMonitorView): void
}>()

const { t } = useI18n()
const { providerLabel } = useChannelMonitorFormat()

interface MonitorSection {
  key: string
  title: string
  // 标题图标：自定义分区取区内第一张卡的供应商
  provider: string
  items: UserMonitorView[]
  // 区内卡片的分组倍率：全部相同显示一个值，不同显示区间，都没有则为空
  multiplierLabel: string
}

// 至少两位小数，0.035 这类三位倍率不被四舍五入成 0.04
function sectionMultiplierLabel(items: UserMonitorView[]): string {
  const rates = items
    .map((i) => i.group_rate_multiplier)
    .filter((v): v is number => typeof v === 'number' && Number.isFinite(v))
  if (rates.length === 0) return ''
  const min = Math.min(...rates)
  const max = Math.max(...rates)
  return min === max
    ? `${formatMultiplier(min)}x`
    : `${formatMultiplier(min)}–${formatMultiplier(max)}x`
}

// 按管理端「分区名称」(group_name) 分区；未填时按供应商分区（OpenAI / Anthropic ...）。
// 后端已按管理端排序 (sort_order, id) 返回：区域顺序取该区第一张卡出现的位置，区内保持原顺序。
const sections = computed<MonitorSection[]>(() => {
  const byKey = new Map<string, MonitorSection>()
  for (const item of props.items) {
    const name = (item.group_name || '').trim()
    const key = name ? `group:${name}` : `provider:${item.provider}`
    let section = byKey.get(key)
    if (!section) {
      section = {
        key,
        title: name || providerLabel(item.provider),
        provider: item.provider,
        items: [],
        multiplierLabel: '',
      }
      byKey.set(key, section)
    }
    section.items.push(item)
  }
  const out = [...byKey.values()]
  for (const section of out) section.multiplierLabel = sectionMultiplierLabel(section.items)
  return out
})

// 多个区，或管理端手动填了分区名称时显示区域标题；
// 只有一个按供应商自动生成的区时保持原来的平铺样式。
const showSectionHeaders = computed(
  () => sections.value.length > 1 || sections.value.some((s) => s.key.startsWith('group:'))
)

function resolveAvailability(item: UserMonitorView): number | null {
  if (props.window === '7d') {
    return item.availability_7d ?? null
  }
  const detail = props.detailCache[item.id]
  if (!detail) return null
  const primary = detail.models.find(m => m.model === item.primary_model)
  if (!primary) return null
  return props.window === '15d' ? primary.availability_15d ?? null : primary.availability_30d ?? null
}
</script>
