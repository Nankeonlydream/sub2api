<template>
  <section class="space-y-3 rounded-xl border border-primary-200 bg-primary-50/40 p-3 text-xs dark:border-dark-600 dark:bg-dark-800" data-testid="zen-review">
    <header class="flex flex-wrap items-center gap-2">
      <h3 class="mr-auto text-sm font-semibold">{{ tr('title') }}</h3>
      <select v-if="options.length > 1" class="input w-auto text-xs" :aria-label="tr('account')" :value="account"
        :disabled="busy || disabled" @change="selectAccount">
        <option v-for="a in options" :key="a.id" :value="a.id">{{ a.name }} · #{{ a.id }}</option>
      </select>
      <span v-else-if="options.length">{{ options[0].name }} · #{{ account }}</span>
      <button type="button" class="btn btn-sm btn-secondary" :disabled="busy || disabled" data-action="check" @click="run()">
        {{ tr(busy ? 'loading' : 'refresh') }}
      </button>
    </header>
    <p v-if="failure" role="alert" class="text-amber-700 dark:text-amber-300">{{ failure }}</p>
    <template v-if="review">
      <p class="text-gray-600 dark:text-gray-300">{{ tr('summary', { count: available, managed: managed, time: checked }) }}</p>
      <div class="flex flex-wrap items-center gap-1.5">
        <button v-for="key in tabs" :key="key" type="button" class="btn btn-sm" :data-filter="key"
          :class="filter === key ? 'btn-primary' : 'btn-secondary'" :aria-pressed="filter === key" @click="filter = key">
          {{ tr(key) }} · {{ groups[key].length }}
        </button>
      </div>
      <div v-if="groups[filter].length" class="max-h-80 divide-y overflow-y-auto rounded-lg bg-white px-3 dark:divide-dark-600 dark:bg-dark-900">
        <article v-for="row in groups[filter]" :key="row.model || row.id" class="space-y-1.5 py-3" :data-upstream="row.id">
          <div class="flex flex-wrap items-center gap-2">
            <strong class="mr-auto break-all text-sm">{{ row.id }}{{ row.resolution ? ' · ' + row.resolution : '' }}</strong>
            <span v-if="row.status !== 'listed'" class="font-medium text-primary-700 dark:text-primary-300">{{ tr(row.status) }}</span>
            <span v-else-if="!row.linked" class="text-amber-700 dark:text-amber-300">{{ tr('unlinked') }}</span>
            <button v-if="row.draft && !staged.includes(row.id)" type="button" class="btn btn-secondary btn-sm" data-action="stage"
              :disabled="disabled || busy || tariff[row.draft.model] != null" @click="emit('stage', row.draft)">{{ tr('stage') }}</button>
            <button v-if="staged.includes(row.id)" type="button" class="btn btn-sm btn-secondary" @click="emit('locate', row.model || row.id)">
              {{ tr(row.status === 'new' ? 'staged' : 'locate') }}
            </button>
            <button v-if="row.model && row.status === 'listed' && !row.linked && !row.changes.length && Number(tariff[row.model]) > 0"
              type="button" class="btn btn-primary btn-sm" data-action="link" :disabled="disabled || busy || dirty" @click="run(row.model)">{{ tr('link') }}</button>
          </div>
          <div v-if="row.prices" class="flex flex-wrap gap-x-4 gap-y-1 tabular-nums">
            <span>{{ tr('cost') }} <del v-if="row.previous">{{ amount(row.previous) }} {{ tr(row.previous_unit || row.unit) }}</del><span v-if="row.previous"> → </span>{{ amount(row.prices) }} {{ tr(row.unit) }}</span>
            <span v-if="row.model">{{ tr('sale') }} {{ sale(row.model) }}</span>
          </div>
          <p v-if="row.description" class="break-words text-gray-500 dark:text-gray-400">{{ row.description }}</p>
          <p v-if="row.draft && tariff[row.draft.model] != null" class="text-amber-700 dark:text-amber-300">{{ tr('oldPrice') }}</p>
          <div v-if="row.changes.length" class="flex flex-wrap gap-1">
            <span v-for="code in row.changes" :key="code" class="rounded bg-amber-50 px-1.5 py-1 text-amber-800 dark:bg-amber-950 dark:text-amber-200">{{ tr(code) }}</span>
          </div>
        </article>
      </div>
      <p v-else>{{ tr('empty') }}</p>
      <p class="leading-5 text-gray-600 dark:text-gray-300">{{ tr('hint') }}</p>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span>{{ tr('baseline') }}</span>
        <button type="button" class="btn btn-sm btn-secondary" data-action="accept" :disabled="busy || disabled || dirty" @click="run('', true)">{{ tr('accept') }}</button>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { checkZenVeo, type ZenReview, type ZenVeoEntry } from '@/api/admin/seedanceCatalog'
import { useAppStore } from '@/stores/app'

const props = defineProps<{
  groupId: number; revision: string; staged: string[]; dirty: boolean; disabled: boolean
  tariff: Record<string, string | number | null>; multiplier: number
}>()
const emit = defineEmits<{ stage: [entry: ZenVeoEntry]; locate: [id: string] }>()
const { t } = useI18n()
const tr = (key: string, params = {}) => t('admin.groups.videoPricing.seedanceCatalog.review.' + key, params)
const app = useAppStore()
const review = ref<ZenReview>()
const account = ref(0)
const options = ref<ZenReview['accounts']>([])
const busy = ref(false)
const failure = ref('')
const checked = ref('')
const tabs = ['new', 'removed', 'price', 'warnings', 'pending', 'all'] as const
const filter = ref<typeof tabs[number]>('new')
const groups = computed(() => {
  const all = review.value?.rows || []
  return {
    new: all.filter(r => r.status === 'new'),
    removed: all.filter(r => r.status !== 'new' && r.status !== 'listed'),
    price: all.filter(r => r.changes.includes('price')),
    warnings: all.filter(r => r.changes.some(change => change !== 'price')),
    pending: all.filter(r => r.status === 'listed' && (!r.linked || !r.model || !(Number(props.tariff[r.model]) > 0))),
    all,
  }
})
const available = computed(() => new Set(groups.value.all.filter(r => r.status === 'listed' || r.status === 'new').map(r => r.id)).size)
const managed = computed(() => groups.value.all.filter(row => row.model).length)
function amount(prices: Record<string, number>) {
  return Object.entries(prices).map(([k, v]) => (k === 'base' ? '' : k + ' ') + Number(v.toFixed(8))).join(' / ')
}
function sale(id: string) {
  const value = props.tariff[id]
  return !(Number(value) > 0) ? tr('unpriced') : Number((Number(value) * props.multiplier).toFixed(6)) + tr('yuan')
}
function selectAccount(e: Event) {
  review.value = undefined
  account.value = Number((e.target as HTMLSelectElement).value)
  void run()
}
let generation = 0
async function run(model = '', accept = false) {
  if ((model || accept) && (!review.value || props.dirty || !window.confirm(tr(model ? 'confirmLink' : 'confirmAccept', { model, account: account.value })))) return
  const token = ++generation
  const digest = model || accept ? review.value!.digest : ''
  failure.value = ''
  busy.value = true
  try {
    let result = await checkZenVeo(props.groupId, props.revision, account.value, digest, model)
    if (token !== generation) return
    if (digest) {
      app.showSuccess(tr(model ? 'linked' : 'accepted'))
      result = await checkZenVeo(props.groupId, props.revision, account.value)
      if (token !== generation) return
    }
    review.value = result
    options.value = result.accounts
    account.value = result.account_id
    checked.value = new Date().toLocaleTimeString()
    filter.value = tabs.find(key => groups.value[key].length) || 'all'
  } catch (err) {
    if (token !== generation) return
    review.value = undefined
    failure.value = (err as { message?: string })?.message || tr('failed')
  } finally {
    if (token === generation) busy.value = false
  }
}
watch(() => [props.groupId, props.revision], () => {
  account.value = 0
  options.value = []
  review.value = undefined
  void run()
}, { immediate: true })
onBeforeUnmount(() => { generation++ })
</script>
