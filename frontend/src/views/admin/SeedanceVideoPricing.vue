<template>
  <div class="border-t pt-4" data-testid="seedance-video-pricing">
    <label class="flex items-center gap-2 font-medium text-gray-700 dark:text-gray-300">
      <input type="checkbox" class="rounded" :checked="enabled" @change="toggle" />
      {{ t('admin.groups.videoPricing.seedanceEnable') }}
    </label>
    <div v-if="enabled" class="mt-2">
      <button type="button" class="btn btn-secondary btn-sm" data-testid="seedance-catalog-open" @click="catalogOpen = true">
        {{ t('admin.groups.videoPricing.seedanceCatalogManage') }}
      </button>
      <span v-if="customized" class="ml-2 text-xs text-primary-600 dark:text-primary-400">{{ t('admin.groups.videoPricing.seedanceCatalogCustomized') }}</span>
    </div>
    <SeedanceCatalogEditor :group-id="grokOnly ? undefined : groupId" :tariff="tariff" :multiplier="multiplier" :prefer-zen="zenGroup" :show="catalogOpen" @close="catalogOpen = false" @saved="onCatalogSaved" />
    <div v-if="enabled" class="mt-3 space-y-4">
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.videoPricing.seedanceHint') }}</p>
      <button v-if="zenGroup" type="button" class="btn btn-secondary btn-sm" @click="showOthers = !showOthers">
        {{ t('admin.groups.videoPricing.seedanceCatalog.' + (showOthers ? 'onlyZen' : 'showOther')) }}
      </button>
      <div class="space-y-2">
        <label v-for="row in rows" :key="row.model" class="grid grid-cols-1 items-center gap-2 sm:grid-cols-[1fr_9rem_8rem]">
          <span class="min-w-0 text-xs">
            <strong v-if="row.model.startsWith('zenveo-')" class="block">{{ zenVeoOptionLabel(row, effectivePrice(row.model)) }}</strong>
            <code class="font-mono">{{ row.model }}</code>
            <span class="block break-words text-gray-700 dark:text-gray-300">{{ row.note || row.name }}</span>
          </span>
          <input type="number" class="input" min="0" step="any" :data-model="row.model" :placeholder="t('admin.groups.videoPricing.seedanceDisabled')" :value="tariff[row.model] ?? ''" @input="changePrice(row.model, $event)" @focus="editing = true" @blur="stopEditing" />
          <span class="text-xs text-gray-500 dark:text-gray-400">
            <template v-if="row.model.startsWith('zenveo-')">{{ row.perRequest ? '元/条' : '元/s' }}</template>
            <template v-else>
              {{ t(row.perRequest ? 'admin.groups.videoPricing.seedancePerRequest' : 'admin.groups.videoPricing.seedancePerSecond') }}
              <span v-if="tariff[row.model] !== null && tariff[row.model] !== undefined && tariff[row.model] !== ''" class="block">→ {{ finalPriceFor(tariff[row.model]) }}</span>
            </template>
          </span>
        </label>
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.videoPricing.seedanceMultiplier', { multiplier }) }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getSeedanceCatalog } from '@/api/admin/seedanceCatalog'
import { zenVeoOptionLabel, applySeedanceCatalog, isGrokRelayVideoModel, isMuseVideoModel, seedanceCatalogModels, SEEDANCE_VIDEO_PRICE_FAMILY as family, sortSeedanceModels, type SeedanceVideoTier } from '@/utils/seedanceVideo'
import SeedanceCatalogEditor from './SeedanceCatalogEditor.vue'
import type { VideoModelPricesForm } from './groupsVideoModelPricing'

// One USD price per catalog model: per second or per request as the upstream
// sells it. A blank model is not sold in this group. Grok groups (grokOnly)
// list the relay Grok lines (e.g. heavy-grok-720p) plus muse-video.
const props = defineProps<{ modelValue: VideoModelPricesForm; multiplier: number; grokOnly?: boolean; groupId?: number }>()
const emit = defineEmits<{ 'update:modelValue': [value: VideoModelPricesForm] }>()
const { t } = useI18n()
type Row = SeedanceVideoTier & { model: string }
// The saved catalog decides which models can be priced; until it loads (or
// when none is saved) the built-in catalog is shown.
const customized = ref(false)
const catalogOpen = ref(false)
// Rows follow sortSeedanceModels (resolution, per-request first, cheapest
// first). Prices typed into a field only re-sort once it loses focus, so the
// row does not jump away while it is being edited.
const editing = ref(false)
const sortPrices = ref<Record<string, number | string | null>>({})
const showOthers = ref(false)
const zenGroup = computed(() => {
  if (props.grokOnly) return false
  const priced = Object.keys(tariff.value).filter(id => tariff.value[id] != null && tariff.value[id] !== '')
  return priced.length > 0 && priced.every(id => id.startsWith('zenveo-'))
})
function effectivePrice(model: string) {
  const base = tariff.value[model]
  return base == null || base === '' || (model.startsWith('zenveo-') && Number(base) <= 0) ? undefined : Number(base) * Math.max(0, props.multiplier)
}
const rows = computed<Row[]>(() => {
  const tiers = new Map(seedanceCatalogModels()
    .filter(([model]) => !zenGroup.value || showOthers.value || model.startsWith('zenveo-'))
    .filter(([model]) => (isGrokRelayVideoModel(model) || isMuseVideoModel(model)) === Boolean(props.grokOnly)))
  return sortSeedanceModels([...tiers.keys()], sortPrices.value).map(model => ({ ...tiers.get(model)!, model }))
})
function stopEditing() {
  editing.value = false
  sortPrices.value = { ...tariff.value }
}
function onCatalogSaved(state: { customized: boolean }) {
  customized.value = state.customized
  // Do not submit removed IDs from the group form that opened the editor.
  const active = new Set(seedanceCatalogModels().map(([id]) => id))
  const next = { ...tariff.value }
  for (const id of Object.keys(next)) {
    if (id.startsWith('zenveo-') && !active.has(id)) delete next[id]
  }
  if (Object.keys(next).length !== Object.keys(tariff.value).length) replace(next)
}
onMounted(async () => {
  try {
    const state = await getSeedanceCatalog()
    applySeedanceCatalog(state)
    customized.value = state.customized
  } catch {
    // Keep showing the built-in catalog.
  }
})
const tariff = computed(() => props.modelValue[family] ?? {})
const enabled = computed(() => family in props.modelValue)
watch(tariff, value => { if (!editing.value) sortPrices.value = { ...value } }, { immediate: true })

function finalPriceFor(value: number | string | null | undefined) {
  return `$${(Number(value) * props.multiplier).toFixed(6)}`
}
function replace(next: Record<string, number | string | null> | undefined) {
  const form = { ...props.modelValue }
  delete form[family]
  if (next) form[family] = next
  emit('update:modelValue', form)
}
function toggle(event: Event) {
  replace((event.target as HTMLInputElement).checked ? {} : undefined)
}
function changePrice(model: string, event: Event) {
  const raw = (event.target as HTMLInputElement).value
  // Keep intermediate decimal input such as "0." intact until serialization.
  replace({ ...tariff.value, [model]: raw === '' ? null : raw })
}
</script>
