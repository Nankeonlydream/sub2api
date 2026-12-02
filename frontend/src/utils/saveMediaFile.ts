export interface MediaFile {
  blob: Blob
  filename: string
}

// Phones without a mouse. Desktop Safari also implements navigator.share with
// files, but a desktop download should stay a plain download.
function isTouchOnlyDevice() {
  return typeof window !== 'undefined' && Boolean(window.matchMedia?.('(hover: none) and (pointer: coarse)').matches)
}

function toFiles(items: MediaFile[]) {
  if (typeof File !== 'function') return null
  return items.map(({ blob, filename }) => new File([blob], filename, { type: blob.type || 'application/octet-stream' }))
}

/** True when the system share sheet can take these files (and "Save Image" with them). */
export function canShareMediaFiles(items: MediaFile[]) {
  if (!items.length || !isTouchOnlyDevice() || typeof navigator === 'undefined' || typeof navigator.share !== 'function') return false
  const files = toFiles(items)
  return Boolean(files && navigator.canShare?.({ files }))
}

// iOS Safari keeps the blob URL until the user confirms its download prompt,
// which can take far longer than a second. Revoking early fails the download.
const OBJECT_URL_LIFETIME_MS = 60_000

function downloadViaAnchor({ blob, filename }: MediaFile) {
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  anchor.rel = 'noopener'
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), OBJECT_URL_LIFETIME_MS)
}

/**
 * Saves media to the device. On phones the share sheet lets the user store an
 * image in Photos; an <a download> there only lands in the Files app, which
 * looks like nothing happened. Returns 'cancelled' when the user closed the
 * share sheet. Any other share failure (for example the tap's user activation
 * expired during a slow download) falls back to a regular download.
 */
export async function saveMediaFiles(items: MediaFile[]): Promise<'shared' | 'downloaded' | 'cancelled'> {
  if (canShareMediaFiles(items)) {
    try {
      await navigator.share({ files: toFiles(items)! })
      return 'shared'
    } catch (error) {
      if ((error as { name?: string } | null)?.name === 'AbortError') return 'cancelled'
    }
  }
  for (const [index, item] of items.entries()) {
    // Browsers may drop anchor clicks fired back-to-back.
    if (index) await new Promise(resolve => window.setTimeout(resolve, 300))
    downloadViaAnchor(item)
  }
  return 'downloaded'
}
