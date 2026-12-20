import { apiClient } from '../client'
import type { SeedanceCatalogEntry, SeedanceCatalogState } from '@/utils/seedanceVideo'

export async function getSeedanceCatalog(): Promise<SeedanceCatalogState> {
  const { data } = await apiClient.get<SeedanceCatalogState>('/admin/settings/seedance-catalog')
  return data
}

export async function saveSeedanceCatalog(entries: SeedanceCatalogEntry[]): Promise<SeedanceCatalogState> {
  const { data } = await apiClient.put<SeedanceCatalogState>('/admin/settings/seedance-catalog', { entries })
  return data
}

export async function resetSeedanceCatalog(): Promise<SeedanceCatalogState> {
  const { data } = await apiClient.delete<SeedanceCatalogState>('/admin/settings/seedance-catalog')
  return data
}

export interface ZenVeoEntry extends SeedanceCatalogEntry {
  upstream_model: string
  max_reference_videos: number
  max_reference_audios: number
}

interface ZenVeoCatalog {
  revision: string
  entries: ZenVeoEntry[]
}

const zenVeoPath = '/admin/settings/seedance-catalog/zenveo'

export async function getZenVeoCatalog(): Promise<ZenVeoCatalog> {
  return (await apiClient.get<ZenVeoCatalog>(zenVeoPath)).data
}

export async function saveZenVeoCatalog(catalog: ZenVeoCatalog): Promise<SeedanceCatalogState> {
  return (await apiClient.put<SeedanceCatalogState>(zenVeoPath, catalog)).data
}

export interface ZenReviewRow {
  resolution?: string
  id: string
  status: 'new' | 'listed' | 'missing' | 'noPrice' | 'noAccess'
  model?: string
  linked: boolean
  description: string
  prices: Record<string, number> | null
  previous?: Record<string, number>
  previous_unit?: string
  unit: string
  changes: string[]
  draft?: ZenVeoEntry
}
export interface ZenReview {
  accounts: { id: number; name: string }[]
  account_id: number
  digest: string
  rows: ZenReviewRow[]
}

export async function checkZenVeo(group: number, revision: string, account: number, accept = '', model = ''): Promise<ZenReview> {
  return (await apiClient.post<ZenReview>(zenVeoPath + (model ? '/link' : '/check'), {
    group_id: group, revision, account_id: account, accept, model,
  })).data
}
