<template>
  <BaseDialog :show="show" :title="tc('title')" width="extra-wide" :z-index="70" @close="emit('close')">
    <div class="space-y-3" :data-testid="isMiniMax ? 'minimax-catalog-editor' : 'seedance-catalog-editor'">
      <div v-if="!isMiniMax" class="flex gap-2">
        <button v-for="line in (['zenveo', 'legacy'] as const)" :key="line" type="button"
          class="btn btn-sm" :class="isZen === (line === 'zenveo') ? 'btn-primary' : 'btn-secondary'"
          :disabled="busy" :aria-pressed="isZen === (line === 'zenveo')" :data-line="line"
          @click="switchLine(line === 'zenveo')">{{ line === 'zenveo' ? 'ZenVeo' : tc('legacy') }}</button>
      </div>
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ tc(isZen || isMiniMax ? 'zenHint' : 'hint') }}</p>
      <ZenVeoReview v-if="show && isZen && groupId && revision && !failed"
        :group-id="groupId" :revision="revision" :tariff="tariff || {}" :multiplier="multiplier ?? 1"
        :staged="rows.map(row => row.upstream.trim())" :dirty="initial !== JSON.stringify(rows)" :disabled="busy"
        @stage="stage" @locate="locate" />
      <div v-for="(row, index) in rows" :id="'catalog-row-' + row.key" :key="row.key" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600" data-testid="seedance-catalog-row">
        <div class="grid grid-cols-1 gap-2" :class="isZen ? 'sm:grid-cols-2' : 'sm:grid-cols-3'">
          <label v-if="isZen || isMiniMax" class="text-xs">{{ tc('model') }}
            <input v-model="row.upstream" class="input mt-1 font-mono" data-field="upstream" />
          </label>
          <label class="text-xs">{{ tc(isZen || isMiniMax ? 'siteModel' : 'model') }}
            <input v-model="row.model" class="input mt-1 font-mono" :readonly="(isZen || (isMiniMax && !!row.upstream)) && row.saved"
              :placeholder="isZen || (isMiniMax && !!row.upstream) ? zenID(row) : ''" data-field="model" />
          </label>
          <label class="text-xs">{{ tc('name') }}
            <input v-model="row.name" class="input mt-1" maxlength="100" data-field="name" />
          </label>
          <label class="text-xs">{{ tc('note') }}
            <input v-model="row.note" class="input mt-1" maxlength="300" data-field="note" />
          </label>
        </div>
        <div class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-6">
          <label class="text-xs">{{ tc('resolution') }}
            <select v-model="row.resolution" class="input mt-1">
              <option v-for="r in resolutions" :key="r" :value="r">{{ r }}</option>
            </select>
          </label>
          <label class="text-xs">{{ tc('billing') }}
            <select v-model="row.perRequest" class="input mt-1">
              <option :value="false">{{ tc('perSecond') }}</option>
              <option :value="true">{{ tc(isZen ? 'perClip' : 'perRequest') }}</option>
            </select>
          </label>
          <label class="text-xs">{{ tc('minSeconds') }}
            <input v-model.number="row.minSeconds" type="number" min="1" class="input mt-1" />
          </label>
          <label class="text-xs">{{ tc('maxSeconds') }}
            <input v-model.number="row.maxSeconds" type="number" min="1" class="input mt-1" />
          </label>
          <label class="text-xs sm:col-span-2">{{ tc('allowedSeconds') }}
            <input v-model="row.allowedText" class="input mt-1" placeholder="5, 10, 15" />
          </label>
        </div>
        <fieldset class="mt-2 text-xs" data-field="aspect-ratios">
          <legend>{{ tc('aspectRatios') }}</legend>
          <div class="mt-1 flex flex-wrap gap-x-4 gap-y-1">
            <label v-for="ratio in aspectRatioOptions" :key="ratio" class="inline-flex items-center gap-1">
              <input v-model="row.aspectRatios" type="checkbox" :value="ratio" />{{ ratio }}
            </label>
          </div>
        </fieldset>
        <div class="mt-2 flex flex-wrap items-end justify-between gap-2">
          <label class="text-xs">{{ tc('referenceImages') }}
            <input v-model.number="row.maxReferenceImages" type="number" min="0" :max="isMiniMax ? 9 : 100" class="input mt-1 w-28" data-field="reference-images" />
          </label>
          <label v-if="isZen || isMiniMax" class="text-xs">{{ tc('videos') }}
            <input v-model.number="row.videos" type="number" min="0" max="10" class="input mt-1 w-20" data-field="videos" />
          </label>
          <label v-if="isZen || isMiniMax" class="text-xs">{{ tc('audios') }}
            <input v-model.number="row.audios" type="number" min="0" max="10" class="input mt-1 w-20" data-field="audios" />
          </label>
          <label v-if="isMiniMax" class="inline-flex items-center gap-1 text-xs">
            <input v-model="row.requiresReference" type="checkbox" data-field="requires-reference" />{{ tc('requiresReference') }}
          </label>
          <span class="flex gap-2">
            <button type="button" class="btn btn-secondary btn-sm" :disabled="index === 0" @click="move(index, -1)">{{ tc('moveUp') }}</button>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="index === rows.length - 1" @click="move(index, 1)">{{ tc('moveDown') }}</button>
            <button type="button" class="btn btn-secondary btn-sm" data-action="remove" @click="rows.splice(index, 1)">{{ tc('remove') }}</button>
          </span>
        </div>
      </div>
      <p v-if="!busy && !rows.length && !failed" class="text-xs text-amber-600">{{ tc(isZen ? 'zenEmpty' : 'empty') }}</p>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || failed" data-action="add" @click="rows.push(blankRow())">{{ tc('add') }}</button>
    </div>
    <template #footer>
      <div class="flex justify-between gap-2">
        <button type="button" class="btn btn-secondary" :disabled="busy" v-if="!isZen" data-action="reset" @click="reset">{{ tc('reset') }}</button>
        <button type="button" class="btn btn-primary" :disabled="busy || failed || (!isZen && !rows.length)" data-action="save" @click="save">
          {{ busy ? tc('saving') : tc('save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ZenVeoReview from './ZenVeoReview.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAppStore } from '@/stores/app'
import { getZenVeoCatalog, saveZenVeoCatalog, type ZenVeoEntry, getSeedanceCatalog, resetSeedanceCatalog, saveSeedanceCatalog } from '@/api/admin/seedanceCatalog'
import { getMiniMaxCatalog, resetMiniMaxCatalog, saveMiniMaxCatalog } from '@/api/admin/miniMaxCatalog'
import {
  applyMiniMaxCatalog,
  builtinMiniMaxCatalogEntries,
  MINIMAX_H3_RESOLUTIONS,
  type MiniMaxCatalogEntry,
  type MiniMaxCatalogState,
} from '@/utils/miniMaxH3'
import {
  applySeedanceCatalog,
  builtinSeedanceCatalogEntries,
  SEEDANCE_CATALOG_ASPECT_RATIOS,
  ZENVEO_ASPECT_RATIOS,
  type SeedanceCatalogEntry,
  type SeedanceCatalogState,
  type SeedanceVideoTier,
} from '@/utils/seedanceVideo'

// Edits the catalog of relay model IDs (Seedance, or MiniMax-H3 with
// family="minimax"). Saving replaces the whole list; the backend validates it
// again.
const props = defineProps<{ show: boolean; groupId?: number; tariff?: Record<string, string | number | null>; multiplier?: number; preferZen?: boolean; family?: 'seedance' | 'minimax' }>()
const emit = defineEmits<{ close: []; saved: [state: SeedanceCatalogState | MiniMaxCatalogState] }>()
const { t, te } = useI18n()
const appStore = useAppStore()
const isMiniMax = props.family === 'minimax'
const isZen = ref(false)
type CatalogEntry = SeedanceCatalogEntry | MiniMaxCatalogEntry | ZenVeoEntry
type CatalogState = SeedanceCatalogState | MiniMaxCatalogState
// Functions are resolved on call, so partial API mocks in tests stay valid.
const api = isMiniMax
  ? {
      get: () => getMiniMaxCatalog(),
      save: (entries: CatalogEntry[]) => saveMiniMaxCatalog(entries as MiniMaxCatalogEntry[]),
      reset: () => resetMiniMaxCatalog(),
      apply: (state: CatalogState) => applyMiniMaxCatalog(state as MiniMaxCatalogState),
      builtin: (): CatalogEntry[] => builtinMiniMaxCatalogEntries(),
    }
  : {
      get: () => getSeedanceCatalog(),
      save: (entries: CatalogEntry[]) => saveSeedanceCatalog(entries as SeedanceCatalogEntry[]),
      reset: () => resetSeedanceCatalog(),
      apply: (state: CatalogState) => applySeedanceCatalog(state as SeedanceCatalogState),
      builtin: (): CatalogEntry[] => builtinSeedanceCatalogEntries(),
    }

// MiniMax reuses the Seedance strings except where it names the family.
function tc(key: string, params?: Record<string, unknown>) {
  const own = `admin.groups.videoPricing.h3Catalog.${key}`
  return t(isMiniMax && te(own) ? own : `admin.groups.videoPricing.seedanceCatalog.${key}`, params || {})
}

interface Row {
  key: number
  upstream: string
  saved: boolean
  videos: number
  audios: number
  model: string
  name: string
  note: string
  resolution: string
  perRequest: boolean
  minSeconds: number
  maxSeconds: number
  allowedText: string
  maxReferenceImages: number
  requiresReference: boolean
  aspectRatios: string[]
}

// Shown when a model lists no ratios of its own.
const DEFAULT_ASPECT_RATIOS = ['16:9', '9:16', '1:1']
const aspectRatioOptions = SEEDANCE_CATALOG_ASPECT_RATIOS

const resolutions = computed(() => isMiniMax ? MINIMAX_H3_RESOLUTIONS
  : isZen.value ? ['480p', '720p', '768p', '1080p', '2k', '4k'] : ['480p', '720p', '1080p'])
const rows = ref<Row[]>([])
const busy = ref(false)
const failed = ref(false)
const initial = ref('')
const revision = ref('')
let nextKey = 0
let request = 0

function zenID(row: Row) {
  return row.model.trim() || (isMiniMax ? 'minimax-h3-zen-' : 'zenveo-') + row.upstream.trim().toLowerCase()
}

function switchLine(zen: boolean) {
  if (isZen.value === zen) return
  if (initial.value !== JSON.stringify(rows.value) && !window.confirm(tc('discard'))) return
  isZen.value = zen
  void load()
}

function blankRow(): Row {
  return { key: nextKey++, upstream: '', saved: false, videos: 0, audios: 0, model: '', name: '', note: '', resolution: isMiniMax ? '768p' : '720p', perRequest: false, minSeconds: 5, maxSeconds: 15, allowedText: '', maxReferenceImages: 9, requiresReference: false, aspectRatios: [...(isZen.value ? ZENVEO_ASPECT_RATIOS : DEFAULT_ASPECT_RATIOS)] }
}

function rowFromEntry(entry: CatalogEntry): Row {
  return {
    key: nextKey++,
    saved: true,
    upstream: 'upstream_model' in entry ? entry.upstream_model || '' : '',
    videos: 'max_reference_videos' in entry ? (entry.max_reference_videos ?? 0) : 0,
    audios: 'max_reference_audios' in entry ? (entry.max_reference_audios ?? 0) : 0,
    model: entry.model,
    name: entry.name,
    note: entry.note,
    resolution: entry.resolution,
    perRequest: entry.per_request,
    minSeconds: entry.min_seconds,
    maxSeconds: entry.max_seconds,
    allowedText: (entry.allowed_seconds || []).join(', '),
    maxReferenceImages: entry.max_reference_images,
    requiresReference: 'requires_reference' in entry && entry.requires_reference,
    aspectRatios: entry.aspect_ratios?.length ? [...entry.aspect_ratios] : [...(isZen.value ? ZENVEO_ASPECT_RATIOS : DEFAULT_ASPECT_RATIOS)],
  }
}

function locate(id: string) {
  const row = rows.value.find(row => zenID(row) === id) || rows.value.find(row => row.upstream === id)
  if (!row) return
  const element = document.getElementById('catalog-row-' + row.key)
  element?.scrollIntoView?.({ block: 'center' })
  element?.querySelector<HTMLInputElement>('input[data-field="name"]')?.focus({ preventScroll: true })
}

function stage(entry: ZenVeoEntry) {
  if (busy.value || !isZen.value || rows.value.some(row => row.upstream.trim() === entry.upstream_model || zenID(row).toLowerCase() === entry.model)) return
  rows.value.unshift({ ...rowFromEntry(entry), saved: false })
  void nextTick(() => locate(entry.upstream_model))
}

function parseAllowed(text: string): number[] | null {
  const parts = text.split(/[\s,，、]+/).filter(Boolean)
  const numbers = parts.map(Number)
  return numbers.every(n => Number.isInteger(n) && n >= 1) ? numbers : null
}

function move(index: number, delta: -1 | 1) {
  const target = index + delta
  if (target < 0 || target >= rows.value.length) return
  const next = [...rows.value]
  ;[next[index], next[target]] = [next[target], next[index]]
  rows.value = next
}

function messageOf(error: unknown): string {
  const e = error as { response?: { data?: { message?: string } }; message?: string }
  return e?.response?.data?.message || e?.message || ''
}

async function load() {
  const id = ++request
  busy.value = true
  failed.value = false
  rows.value = []
  revision.value = ''
  try {
    if (isZen.value) {
      const state = await getZenVeoCatalog()
      if (id !== request) return
      revision.value = state.revision
      rows.value = state.entries.map(rowFromEntry)
    } else {
      const state = await api.get()
      if (id !== request) return
      rows.value = (state.customized && state.entries.length ? state.entries as CatalogEntry[] : api.builtin()).map(rowFromEntry)
    }
  } catch (error) {
    if (id !== request) return
    failed.value = true
    appStore.showError(messageOf(error) || tc('loadFailed'))
  } finally {
    if (id === request) {
      initial.value = JSON.stringify(rows.value)
      busy.value = false
    }
  }
}

async function save() {
  if (isZen.value && !rows.value.length && !window.confirm(tc('clearZen'))) return
  if (isZen.value && rows.value.some(row => !row.saved && props.tariff?.[zenID(row).toLowerCase()] != null)) {
    appStore.showError(tc('review.oldPrice'))
    return
  }
  const entries: CatalogEntry[] = []
  for (const [index, row] of rows.value.entries()) {
    const allowed = row.allowedText.trim() ? parseAllowed(row.allowedText) : []
    if (!allowed) {
      appStore.showError(tc('invalidSeconds', { index: index + 1 }))
      return
    }
    if (!row.aspectRatios.length) {
      appStore.showError(tc('noAspectRatio', { index: index + 1 }))
      return
    }
    // Keep the editor's option order; the first ratio is Creator Studio's fallback.
    const ratios = isZen.value ? [...row.aspectRatios] : aspectRatioOptions.filter(ratio => row.aspectRatios.includes(ratio))
    entries.push({
      model: isZen.value || (isMiniMax && row.upstream.trim()) ? zenID(row) : row.model.trim(),
      ...(isZen.value || (isMiniMax && row.upstream.trim()) ? {
        upstream_model: row.upstream.trim(),
        max_reference_videos: Number(row.videos),
        max_reference_audios: Number(row.audios),
      } : {}),
      name: row.name.trim(),
      note: row.note.trim(),
      resolution: row.resolution as SeedanceVideoTier['resolution'],
      min_seconds: Number(row.minSeconds) || 0,
      max_seconds: Number(row.maxSeconds) || 0,
      ...(allowed.length ? { allowed_seconds: allowed } : {}),
      per_request: row.perRequest,
      max_reference_images: Number(row.maxReferenceImages) || 0,
      ...(isMiniMax ? { requires_reference: row.requiresReference } : {}),
      ...(isZen.value || ratios.join() !== DEFAULT_ASPECT_RATIOS.join() ? { aspect_ratios: ratios } : {}),
    })
  }
  busy.value = true
  try {
    const state = isZen.value
      ? await saveZenVeoCatalog({ entries: entries as ZenVeoEntry[], revision: revision.value })
      : await api.save(entries)
    api.apply(state)
    appStore.showSuccess(tc('saved'))
    emit('saved', state)
    emit('close')
  } catch (error) {
    appStore.showError(messageOf(error))
  } finally {
    busy.value = false
  }
}

async function reset() {
  if (!window.confirm(tc('resetConfirm'))) return
  busy.value = true
  try {
    const state = await api.reset()
    api.apply(state)
    appStore.showSuccess(tc('resetDone'))
    emit('saved', state)
    emit('close')
  } catch (error) {
    appStore.showError(messageOf(error))
  } finally {
    busy.value = false
  }
}

watch(() => props.show, show => {
  if (!show) { request++; return }
  isZen.value = !isMiniMax && !!props.preferZen
  void load()
}, { immediate: true })
</script>
