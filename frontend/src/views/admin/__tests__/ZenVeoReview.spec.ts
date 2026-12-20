import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { afterEach, describe, expect, it, vi } from 'vitest'
import SeedanceCatalogEditor from '../SeedanceCatalogEditor.vue'
import { checkZenVeo, saveZenVeoCatalog, type ZenReview, type ZenVeoEntry } from '@/api/admin/seedanceCatalog'

vi.mock('@/api/admin/seedanceCatalog', () => ({
  getZenVeoCatalog: vi.fn(async () => ({ revision: 'v1', entries: [] })),
  saveZenVeoCatalog: vi.fn(async ({ entries }) => ({ customized: false, entries: [], zenveo_entries: entries })),
  checkZenVeo: vi.fn(),
}))

const draft: ZenVeoEntry = {
  model: 'zenveo-sd2.5-480', upstream_model: 'SD2.5-480', name: 'SD2.5', note: '', resolution: '480p',
  min_seconds: 5, max_seconds: 30, per_request: false, max_reference_images: 30, max_reference_videos: 10, max_reference_audios: 10,
}
function report(): ZenReview {
  const row = { id: draft.upstream_model, status: 'new' as const, description: '', prices: { base: 0.02 }, unit: 'video_seconds', linked: false, changes: [] }
  return { account_id: 42, accounts: [{ id: 42, name: 'Seedance' }], digest: 'review1', rows: [
    { ...row, draft },
    { ...row, id: 'Flash', changes: ['extra'] },
    { ...row, id: 'Retired', status: 'missing', prices: null },
    { ...row, id: 'Dola', status: 'listed', changes: ['price'], previous: { base: 0.01 } },
    { ...row, id: 'Existing', status: 'listed', model: 'zenveo-existing' },
  ] }
}
function render() {
  const i18n = createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false })
  return mount(SeedanceCatalogEditor, {
    props: { show: true, preferZen: true, groupId: 7, tariff: { 'zenveo-existing': 1.6 } },
    global: { plugins: [i18n, createPinia()], stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } },
  })
}
afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks() })
describe('ZenVeo review', () => {
  it('scans on open, separates warnings and only stages confirmed drafts', async () => {
    vi.mocked(checkZenVeo).mockResolvedValue(report())
    const w = render()
    await flushPromises()
    expect(checkZenVeo).toHaveBeenCalledWith(7, 'v1', 0, '', '')
    expect(w.findAll('[data-action="stage"]')).toHaveLength(1)
    expect(w.findAll('[data-testid="seedance-catalog-row"]')).toHaveLength(0)
    await w.get('[data-filter="removed"]').trigger('click')
    expect(w.text()).toContain('Retired')
    await w.get('[data-filter="price"]').trigger('click')
    expect(w.get('del').text()).toContain('0.01')
    await w.get('[data-filter="warnings"]').trigger('click')
    expect(w.text()).toContain('Flash')
    expect(w.find('[data-action="stage"]').exists()).toBe(false)
    await w.get('[data-filter="new"]').trigger('click')
    await w.get('[data-action="stage"]').trigger('click')
    expect(w.find('[data-action="stage"]').exists()).toBe(false)
    expect(w.get('[data-action="accept"]').attributes('disabled')).toBeDefined()
    expect(saveZenVeoCatalog).not.toHaveBeenCalled()
    await w.get('[data-action="save"]').trigger('click')
    expect(saveZenVeoCatalog).toHaveBeenCalledWith({ revision: 'v1', entries: [expect.objectContaining(draft)] })
  })
  it('requires confirmation and the displayed digest to link one priced entry', async () => {
    vi.mocked(checkZenVeo).mockResolvedValue(report())
    const w = render()
    await flushPromises()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    await w.get('[data-filter="pending"]').trigger('click')
    await w.get('[data-action="link"]').trigger('click')
    expect(checkZenVeo).toHaveBeenCalledTimes(1)
    confirm.mockReturnValue(true)
    await w.get('[data-action="link"]').trigger('click')
    await flushPromises()
    expect(checkZenVeo).toHaveBeenCalledWith(7, 'v1', 42, 'review1', 'zenveo-existing')
    expect(saveZenVeoCatalog).not.toHaveBeenCalled()
  })
  it('keeps the editor usable after an unavailable upstream', async () => {
    vi.mocked(checkZenVeo).mockRejectedValueOnce(new Error('unavailable'))
    const w = render()
    await flushPromises()
    expect(w.get('[role="alert"]').text()).toBe('unavailable')
    expect(w.get('[data-action="add"]').attributes('disabled')).toBeUndefined()
  })
})
