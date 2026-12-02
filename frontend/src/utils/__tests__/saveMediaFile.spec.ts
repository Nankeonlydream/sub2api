import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { saveMediaFiles } from '@/utils/saveMediaFile'

const image = () => ({ blob: new Blob(['png'], { type: 'image/png' }), filename: 'creator-1-1.png' })

function setTouchDevice(touch: boolean) {
  vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: touch && query.includes('pointer: coarse') })))
}

describe('saveMediaFiles', () => {
  let clicked: { href: string; download: string }[]

  beforeEach(() => {
    clicked = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push({ href: this.href, download: this.download })
    })
    vi.stubGlobal('URL', { ...URL, createObjectURL: vi.fn(() => 'blob:saved'), revokeObjectURL: vi.fn() })
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    vi.useRealTimers()
    Reflect.deleteProperty(navigator, 'share')
    Reflect.deleteProperty(navigator, 'canShare')
  })

  function stubShare(share: (data: ShareData) => Promise<void>) {
    const shareMock = vi.fn(share)
    Object.defineProperty(navigator, 'share', { value: shareMock, configurable: true })
    Object.defineProperty(navigator, 'canShare', { value: () => true, configurable: true })
    return shareMock
  }

  it('opens the share sheet with the files on phones so images can go to Photos', async () => {
    setTouchDevice(true)
    const share = stubShare(async () => {})

    await expect(saveMediaFiles([image(), image()])).resolves.toBe('shared')

    const files = share.mock.calls[0][0].files!
    expect(files).toHaveLength(2)
    expect(files[0]).toBeInstanceOf(File)
    expect(files[0].name).toBe('creator-1-1.png')
    expect(files[0].type).toBe('image/png')
    expect(clicked).toEqual([])
  })

  it('does nothing more when the user closes the share sheet', async () => {
    setTouchDevice(true)
    stubShare(async () => { throw new DOMException('cancelled', 'AbortError') })

    await expect(saveMediaFiles([image()])).resolves.toBe('cancelled')
    expect(clicked).toEqual([])
  })

  it('falls back to a download when sharing is refused', async () => {
    setTouchDevice(true)
    stubShare(async () => { throw new DOMException('no user activation', 'NotAllowedError') })

    await expect(saveMediaFiles([image()])).resolves.toBe('downloaded')
    expect(clicked).toEqual([{ href: 'blob:saved', download: 'creator-1-1.png' }])
  })

  it('keeps a plain download on desktop even where share is available', async () => {
    setTouchDevice(false)
    const share = stubShare(async () => {})

    await saveMediaFiles([image()])

    expect(share).not.toHaveBeenCalled()
    expect(clicked).toHaveLength(1)
  })

  it('keeps the blob URL alive long enough for the iOS download prompt', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout'] })
    setTouchDevice(false)

    await saveMediaFiles([image()])
    vi.advanceTimersByTime(5_000)
    expect(URL.revokeObjectURL).not.toHaveBeenCalled()
    vi.advanceTimersByTime(60_000)
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:saved')
  })
})
