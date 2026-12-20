import { buildGatewayUrl } from './client'
import { readBlobBytes } from '@/utils/readBlobBytes'
import {
  MINIMAX_H3_ASPECT_RATIOS,
  MINIMAX_H3_MAX_REFERENCE_IMAGES,
  miniMaxH3Tier,
  isZenH3,
  type MiniMaxCatalogState,
  type MiniMaxH3Tier,
} from '@/utils/miniMaxH3'
import { isGrokRelayVideoModel, isMuseVideoModel, seedanceVideoTier, type SeedanceCatalogState, type SeedanceVideoTier } from '@/utils/seedanceVideo'

export interface CreatorImagePricing {
  currency: 'USD'
  billing_mode: string
  prices: Record<string, number>
}

export async function getCreatorImagePricing(apiKey: string, model: string, signal?: AbortSignal): Promise<CreatorImagePricing> {
  return fetchJSON<CreatorImagePricing>(buildGatewayUrl(`/v1/sub2api/image-pricing?model=${encodeURIComponent(model)}`), {
    headers: authHeaders(apiKey),
    signal,
  })
}

export interface CreatorVideoPricing {
  currency: 'USD'
  // Each resolution lists costs for durations 1–15 seconds; null marks a
  // duration the model cannot produce.
  prices: Record<string, Array<number | null>>
}

export async function getCreatorVideoPricing(apiKey: string, model: string, signal?: AbortSignal): Promise<CreatorVideoPricing> {
  return fetchJSON<CreatorVideoPricing>(buildGatewayUrl(`/v1/sub2api/video-pricing?model=${encodeURIComponent(model)}`), {
    headers: authHeaders(apiKey),
    signal,
  })
}

// The MiniMax-H3 models an administrator currently sells and how to describe them.
export async function getCreatorMiniMaxCatalog(apiKey: string, signal?: AbortSignal): Promise<MiniMaxCatalogState> {
  return fetchJSON<MiniMaxCatalogState>(buildGatewayUrl('/v1/sub2api/minimax-catalog'), {
    headers: authHeaders(apiKey),
    signal,
  })
}

// The Seedance models an administrator currently sells and how to describe them.
export async function getCreatorSeedanceCatalog(apiKey: string, signal?: AbortSignal): Promise<SeedanceCatalogState> {
  return fetchJSON<SeedanceCatalogState>(buildGatewayUrl('/v1/sub2api/seedance-catalog'), {
    headers: authHeaders(apiKey),
    signal,
  })
}

export interface CreatorModel {
  id: string
  object?: string
  created?: number
  owned_by?: string
  name?: string
  displayName?: string
  [key: string]: unknown
}

export type CreatorImageProtocol = 'openai' | 'gemini'

export interface ImageGenerationInput {
  protocol?: CreatorImageProtocol
  model: string
  prompt: string
  referenceImages?: File[]
  /** @deprecated Use referenceImages. */
  references?: File[]
  n?: number
  size?: string
  quality?: 'auto' | 'low' | 'medium' | 'high' | string
  background?: 'auto' | 'opaque' | 'transparent' | string
  outputFormat?: 'png' | 'jpeg' | 'webp' | 'gif' | 'svg' | string
  outputCompression?: number
  /** GIF only (GPT Image 2.6): number of frames and milliseconds per frame. */
  frameCount?: number
  frameDurationMs?: number
  responseFormat?: 'url' | 'b64_json' | string
  aspectRatio?: string
  imageSize?: '1K' | '2K' | '4K' | string
  moderation?: 'auto' | 'low' | string
  user?: string
  extra?: Record<string, unknown>
}

export interface CreatorGeneratedImage {
  url: string
  b64_json?: string
  revised_prompt?: string
  mime_type?: string
  [key: string]: unknown
}

export interface ImageGenerationResult {
  created?: number
  data: CreatorGeneratedImage[]
  /** Usage-record ID of the request that produced the images, for cost lookup. */
  billingId?: string
}

export interface VideoGenerationInput {
  model: string
  prompt: string
  imageDataUrl?: string
  referenceImageDataUrls?: string[]
  referenceVideoDataUrls?: string[]
  referenceAudioDataUrls?: string[]
  duration?: number
  aspectRatio?: string
  resolution?: string
  extra?: Record<string, unknown>
}

export interface VideoGenerationResult {
  id: string
  request_id?: string
  task_id?: string
  status?: string
  [key: string]: unknown
}

export interface VideoStatusResult {
  id: string
  status: string
  progress?: number
  url?: string
  video_url?: string
  download_url?: string
  error?: unknown
  [key: string]: unknown
}

const VIDEO_COMPLETE_STATUSES = new Set(['completed', 'succeeded', 'success', 'done'])

interface GeminiInlineData {
  mimeType?: string
  mime_type?: string
  data?: string
}

interface OpenAIImageResponseItem {
  url?: string
  b64_json?: string
  revised_prompt?: string
  mime_type?: string
  [key: string]: unknown
}

interface CreatorError extends Error {
  status?: number
  code?: string | number
  requestId?: string
}

function authHeaders(apiKey: string, extra?: HeadersInit): HeadersInit {
  return {
    Authorization: `Bearer ${apiKey}`,
    ...extra,
  }
}

async function parseCreatorError(response: Response): Promise<CreatorError> {
  let body: any
  try {
    body = await response.json()
  } catch {
    body = null
  }

  return creatorErrorFromBody(response, body)
}

function creatorErrorFromBody(response: Response, body: any): CreatorError {
  const nestedMessage = body?.error?.message
  const message =
    (typeof nestedMessage === 'string' && nestedMessage.trim()) ||
    (typeof body?.message === 'string' && body.message.trim()) ||
    (typeof body?.error === 'string' && body.error.trim()) ||
    response.statusText ||
    `HTTP ${response.status}`
  const error = new Error(message) as CreatorError
  error.status = response.status
  error.code = body?.error?.code ?? body?.code ?? response.status
  error.requestId = response.headers.get('X-Request-Id') || ''
  return error
}

// Usage records key a gateway request as "client:" + its X-Client-Request-ID.
function usageBillingId(response: Response): string | undefined {
  const id = response.headers.get('X-Client-Request-ID')?.trim()
  return id ? `client:${id}` : undefined
}

// Task status lookups pass keepErrorPayload: a finished-but-failed task answers
// 200 with an `error` describing the task, which is a result, not a failed request.
async function fetchJSON<T>(url: string, init: RequestInit, meta?: { billingId?: string }, options: { keepErrorPayload?: boolean } = {}): Promise<T> {
  const response = await fetch(url, init)
  if (meta) meta.billingId = usageBillingId(response)
  if (!response.ok) throw await parseCreatorError(response)
  let body: any
  try {
    body = await response.json()
  } catch {
    // Safari reports a non-JSON body (proxy timeout page, truncated payload)
    // as "The string did not match the expected pattern."
    const error = new Error('上游返回了无法解析的响应，可能是网关超时或连接中断') as CreatorError
    error.status = response.status
    error.code = response.status
    error.requestId = response.headers.get('X-Request-Id') || ''
    throw error
  }
  // A non-streaming image heartbeat commits HTTP 200 before a late upstream
  // error is known. Treat the final OpenAI error envelope as a failed request.
  if (!options.keepErrorPayload && hasCreatorErrorPayload(body?.error)) throw creatorErrorFromBody(response, body)
  return body
}

// Video relays report placeholders such as `"error": {}` or
// `{"code": "", "message": ""}` while a task is still rendering; only an
// error carrying a message or code is a real failure.
function hasCreatorErrorPayload(error: unknown): boolean {
  if (typeof error === 'string') return error.trim() !== ''
  if (!error || typeof error !== 'object') return false
  const { message, code } = error as { message?: unknown; code?: unknown }
  return (typeof message === 'string' && message.trim() !== '')
    || (typeof code === 'string' && code.trim() !== '')
    || (typeof code === 'number' && code !== 0)
}

export async function listCreatorModels(apiKey: string): Promise<CreatorModel[]> {
  const body = await fetchJSON<{ data?: CreatorModel[] } | CreatorModel[]>(
    buildGatewayUrl('/v1/models'),
    { headers: authHeaders(apiKey) },
  )
  const models = Array.isArray(body) ? body : body?.data
  if (!Array.isArray(models)) return []

  return models
    .map((model) => {
      const id = String(model?.id || model?.name || '').replace(/^models\//, '').trim()
      return id ? { ...model, id } : null
    })
    .filter((model): model is CreatorModel => model !== null)
}

function imageMimeType(input: ImageGenerationInput): string {
  switch (input.outputFormat?.toLowerCase()) {
    case 'jpg':
    case 'jpeg':
      return 'image/jpeg'
    case 'webp':
      return 'image/webp'
    case 'gif':
      return 'image/gif'
    case 'svg':
      return 'image/svg+xml'
    default:
      return 'image/png'
  }
}

// Trust the bytes over the declared type: an upstream may ignore output_format, and a PNG
// labelled image/svg+xml (or a GIF labelled PNG) would not render or would lose its frames.
function sniffBase64ImageMime(b64: string): string {
  let head = ''
  try { head = atob(b64.slice(0, 64)) } catch { return '' }
  if (head.startsWith('\x89PNG\r\n\x1a\n')) return 'image/png'
  if (head.startsWith('\xff\xd8\xff')) return 'image/jpeg'
  if (head.startsWith('GIF87a') || head.startsWith('GIF89a')) return 'image/gif'
  if (head.startsWith('RIFF') && head.slice(8, 12) === 'WEBP') return 'image/webp'
  const text = head.replace(/^\xef\xbb\xbf/, '').trimStart().toLowerCase()
  if (text.startsWith('<svg') || text.startsWith('<?xml') || text.startsWith('<!doctype svg')) return 'image/svg+xml'
  return ''
}

function normalizeOpenAIImages(body: any, fallbackMimeType: string): ImageGenerationResult {
  const items: OpenAIImageResponseItem[] = Array.isArray(body?.data) ? body.data : []
  const data = items.flatMap((item): CreatorGeneratedImage[] => {
    const b64 = typeof item?.b64_json === 'string' ? item.b64_json.trim() : ''
    const directURL = typeof item?.url === 'string' ? item.url.trim() : ''
    const declaredMimeType =
      typeof item?.mime_type === 'string' && item.mime_type.trim()
        ? item.mime_type.trim()
        : fallbackMimeType
    const mimeType = (b64 && sniffBase64ImageMime(b64)) || declaredMimeType
    // Compatible relays can return both fields. Their URL may require upstream
    // authentication, use HTTP or expire; the included bytes are self-contained.
    const url = b64 ? `data:${mimeType};base64,${b64}` : directURL
    return url ? [{ ...item, url, mime_type: mimeType }] : []
  })

  return {
    ...(typeof body?.created === 'number' ? { created: body.created } : {}),
    data,
  }
}

export class ReferenceReadError extends Error {
  constructor() {
    super('参考图读取失败，请删除后重新上传参考图再试')
    this.name = 'ReferenceReadError'
  }
}

function multipartHeaderValue(value: string) {
  return value.replace(/"/g, '%22').replace(/\r/g, '%0D').replace(/\n/g, '%0A')
}

// The multipart body is encoded into one in-memory byte array instead of being
// sent as FormData. iOS Safari streams FormData files from disk while sending:
// a photo-picker file that has since been cleaned up, or a connection retry
// that cannot rewind the stream, ends in "Load failed" or reaches the gateway
// with an empty body. A byte array has a fixed length and can be resent as is.
async function encodeMultipart(fields: Record<string, unknown>, references: File[]) {
  const boundary = `----CreatorBoundary${Math.random().toString(16).slice(2)}${Date.now().toString(16)}`
  const encoder = new TextEncoder()
  const parts: Uint8Array[] = []
  for (const [name, value] of Object.entries(fields)) {
    if (value === undefined || value === null || value === '') continue
    const text = typeof value === 'object' ? JSON.stringify(value) : String(value)
    parts.push(encoder.encode(`--${boundary}\r\nContent-Disposition: form-data; name="${multipartHeaderValue(name)}"\r\n\r\n${text}\r\n`))
  }
  for (const reference of references) {
    let bytes: ArrayBuffer
    try {
      bytes = await readBlobBytes(reference)
    } catch {
      throw new ReferenceReadError()
    }
    if (!bytes.byteLength && reference.size) throw new ReferenceReadError()
    const filename = multipartHeaderValue(reference.name || 'image')
    const type = reference.type || 'application/octet-stream'
    parts.push(encoder.encode(`--${boundary}\r\nContent-Disposition: form-data; name="image"; filename="${filename}"\r\nContent-Type: ${type}\r\n\r\n`))
    parts.push(new Uint8Array(bytes))
    parts.push(encoder.encode('\r\n'))
  }
  parts.push(encoder.encode(`--${boundary}--\r\n`))
  const body = new Uint8Array(parts.reduce((sum, part) => sum + part.byteLength, 0))
  let offset = 0
  for (const part of parts) {
    body.set(part, offset)
    offset += part.byteLength
  }
  return { body, contentType: `multipart/form-data; boundary=${boundary}` }
}

function buildOpenAIJSONPayload(input: ImageGenerationInput): Record<string, unknown> {
  const isGrokImagine = /^grok-imagine(?:-|$)/i.test(input.model.trim())
  const isGPTImageModel = /^gpt-image-/i.test(input.model.trim())
  if (isGrokImagine) {
    return {
      ...input.extra,
      model: input.model,
      prompt: input.prompt,
      ...(input.n !== undefined ? { n: input.n } : {}),
      ...(input.size ? { size: input.size } : {}),
      ...(input.aspectRatio ? { aspect_ratio: input.aspectRatio } : {}),
      ...(input.imageSize ? { resolution: input.imageSize.toLowerCase() } : {}),
      ...(input.responseFormat ? { response_format: input.responseFormat } : {}),
    }
  }

  // GPT Image 2.6 GIF: frame_count / frame_duration_ms are only valid with GIF output,
  // and GIF output rejects a custom output_compression.
  const wantsGif = input.outputFormat?.toLowerCase() === 'gif'
  // GPT Image 2.6 SVG: generations only, n must be 1, no custom output_compression.
  const wantsSvg = input.outputFormat?.toLowerCase() === 'svg'

  return {
    ...input.extra,
    model: input.model,
    prompt: input.prompt,
    ...(wantsSvg ? { n: 1 } : input.n !== undefined ? { n: input.n } : {}),
    ...(input.size ? { size: input.size } : {}),
    ...(input.quality ? { quality: input.quality } : {}),
    ...(input.background ? { background: input.background } : {}),
    ...(input.outputFormat ? { output_format: input.outputFormat } : {}),
    ...(wantsGif && input.frameCount !== undefined ? { frame_count: input.frameCount } : {}),
    ...(wantsGif && input.frameDurationMs !== undefined ? { frame_duration_ms: input.frameDurationMs } : {}),
    ...(input.outputCompression !== undefined && !wantsGif && !wantsSvg
      ? { output_compression: input.outputCompression }
      : {}),
    // GPT Image models always return b64_json and reject the legacy
    // response_format parameter. Keep it for DALL-E/compatible providers.
    ...(input.responseFormat && !isGPTImageModel
      ? { response_format: input.responseFormat }
      : {}),
    ...(input.aspectRatio ? { aspect_ratio: input.aspectRatio } : {}),
    ...(input.imageSize ? { image_size: input.imageSize } : {}),
    ...(input.moderation ? { moderation: input.moderation } : {}),
    ...(input.user ? { user: input.user } : {}),
  }
}

function assertSvgWithoutReferences(input: ImageGenerationInput, references: unknown[]) {
  if (references.length && input.outputFormat?.toLowerCase() === 'svg') {
    throw new Error('SVG 输出只支持文生图，请移除参考图或改用其他格式')
  }
}

async function generateOpenAIImage(
  apiKey: string,
  input: ImageGenerationInput,
): Promise<ImageGenerationResult> {
  const references = input.referenceImages || input.references || []
  assertSvgWithoutReferences(input, references)
  let body: unknown
  const meta: { billingId?: string } = {}

  if (references.length === 0) {
    body = await fetchJSON<any>(buildGatewayUrl('/v1/images/generations'), {
      method: 'POST',
      headers: authHeaders(apiKey, { 'Content-Type': 'application/json', 'X-Sub2API-Creator': 'image' }),
      body: JSON.stringify(buildOpenAIJSONPayload(input)),
    }, meta)
  } else {
    const multipart = await encodeMultipart(buildOpenAIJSONPayload(input), references)
    body = await fetchJSON<any>(buildGatewayUrl('/v1/images/edits'), {
      method: 'POST',
      headers: authHeaders(apiKey, { 'Content-Type': multipart.contentType, 'X-Sub2API-Creator': 'image' }),
      body: multipart.body,
    }, meta)
  }

  return { ...normalizeOpenAIImages(body, imageMimeType(input)), billingId: meta.billingId }
}

function readFileAsDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onerror = () => reject(reader.error || new Error(`Failed to read ${file.name}`))
    reader.onload = () => resolve(String(reader.result || ''))
    reader.readAsDataURL(file)
  })
}

async function toGeminiInlineData(file: File): Promise<{ inlineData: GeminiInlineData }> {
  const dataURL = await readFileAsDataURL(file)
  const commaIndex = dataURL.indexOf(',')
  if (commaIndex < 0) throw new Error(`Failed to encode ${file.name}`)
  const mimeMatch = /^data:([^;,]+)(?:;[^,]*)?,/i.exec(dataURL)
  return {
    inlineData: {
      mimeType: file.type || mimeMatch?.[1] || 'application/octet-stream',
      data: dataURL.slice(commaIndex + 1),
    },
  }
}

function normalizeGeminiImages(body: any): ImageGenerationResult {
  const candidates = Array.isArray(body?.candidates) ? body.candidates : []
  const data: CreatorGeneratedImage[] = []

  for (const candidate of candidates) {
    const parts = Array.isArray(candidate?.content?.parts) ? candidate.content.parts : []
    for (const part of parts) {
      const inline: GeminiInlineData | undefined = part?.inlineData || part?.inline_data
      const encoded = typeof inline?.data === 'string' ? inline.data.trim() : ''
      if (!encoded) continue
      const mimeType = String(inline?.mimeType || inline?.mime_type || 'image/png').trim()
      if (!mimeType.toLowerCase().startsWith('image/')) continue
      data.push({ url: `data:${mimeType};base64,${encoded}`, mime_type: mimeType })
    }
  }

  return { data }
}

async function generateGeminiImage(
  apiKey: string,
  input: ImageGenerationInput,
): Promise<ImageGenerationResult> {
  const references = input.referenceImages || input.references || []
  const referenceParts = await Promise.all(references.map(toGeminiInlineData))
  const imageConfig: Record<string, string> = {}
  if (input.aspectRatio) imageConfig.aspectRatio = input.aspectRatio
  if (input.imageSize) imageConfig.imageSize = input.imageSize

  const payload = {
    ...input.extra,
    contents: [
      {
        role: 'user',
        parts: [{ text: input.prompt }, ...referenceParts],
      },
    ],
    generationConfig: {
      responseModalities: ['TEXT', 'IMAGE'],
      ...(Object.keys(imageConfig).length > 0 ? { imageConfig } : {}),
    },
  }
  const model = input.model.trim().replace(/^models\//, '')
  const meta: { billingId?: string } = {}
  const body = await fetchJSON<any>(
    buildGatewayUrl(`/v1beta/models/${encodeURIComponent(model)}:generateContent`),
    {
      method: 'POST',
      headers: authHeaders(apiKey, { 'Content-Type': 'application/json', 'X-Sub2API-Creator': 'image' }),
      body: JSON.stringify(payload),
    },
    meta,
  )
  return { ...normalizeGeminiImages(body), billingId: meta.billingId }
}

export function generateCreatorImage(
  apiKey: string,
  input: ImageGenerationInput,
): Promise<ImageGenerationResult> {
  return input.protocol === 'gemini'
    ? generateGeminiImage(apiKey, input)
    : generateOpenAIImage(apiKey, input)
}

export interface CreatorImageTaskStatus {
  status: 'processing' | 'completed' | 'failed'
  result?: ImageGenerationResult
  error?: CreatorError
}

/**
 * Submits an OpenAI-protocol image as a server-side task so the result survives
 * a page refresh. Resolves to null when the gateway has no async image tasks
 * (no object storage, or a platform without them); callers then generate
 * synchronously. billingId names the task's usage record.
 */
export async function submitCreatorImageTask(apiKey: string, input: ImageGenerationInput): Promise<{ id: string; billingId?: string } | null> {
  if (input.protocol === 'gemini') return null
  const references = input.referenceImages || input.references || []
  assertSvgWithoutReferences(input, references)
  let init: RequestInit
  if (references.length === 0) {
    init = {
      method: 'POST',
      headers: authHeaders(apiKey, { 'Content-Type': 'application/json', 'X-Sub2API-Creator': 'image' }),
      body: JSON.stringify(buildOpenAIJSONPayload(input)),
    }
  } else {
    const multipart = await encodeMultipart(buildOpenAIJSONPayload(input), references)
    init = {
      method: 'POST',
      headers: authHeaders(apiKey, { 'Content-Type': multipart.contentType, 'X-Sub2API-Creator': 'image' }),
      body: multipart.body,
    }
  }
  const path = references.length ? '/v1/images/edits/async' : '/v1/images/generations/async'
  const response = await fetch(buildGatewayUrl(path), init)
  if (response.status === 404) return null
  if (!response.ok) throw await parseCreatorError(response)
  const body = await response.json().catch(() => null)
  const id = String(body?.task_id || body?.id || '')
  if (!id) throw new Error('图片任务接口没有返回任务 ID')
  // The finished task is billed under the submit request's ID, not a poll's.
  return { id, billingId: usageBillingId(response) }
}

export async function getCreatorImageTask(apiKey: string, taskId: string, input: Pick<ImageGenerationInput, 'outputFormat'>): Promise<CreatorImageTaskStatus> {
  const response = await fetch(buildGatewayUrl(`/v1/images/tasks/${encodeURIComponent(taskId)}`), {
    headers: authHeaders(apiKey, { 'X-Sub2API-Creator': 'image' }),
    cache: 'no-store',
  })
  if (!response.ok) throw await parseCreatorError(response)
  const body = await response.json()
  if (body?.status === 'completed') {
    return { status: 'completed', result: normalizeOpenAIImages(body.result, imageMimeType(input as ImageGenerationInput)) }
  }
  if (body?.status === 'failed') {
    const status = Number(body.http_status) || 502
    return { status: 'failed', error: creatorErrorFromBody({ status, statusText: '', headers: response.headers } as Response, { error: body.error }) }
  }
  return { status: 'processing' }
}

// Relay tiers (MiniMax H3, Seedance) share one request shape: the model fixes
// resolution and the allowed lengths; the gateway adapts it per relay.
function createRelayVideoPayload(input: VideoGenerationInput, tier: MiniMaxH3Tier | SeedanceVideoTier, images: string[], provider: string) {
  const seedance = 'supportsUploadedReferences' in tier ? tier : null
  const ratios = tier.aspectRatios || MINIMAX_H3_ASPECT_RATIOS
  // Seedance text-only lines (0) are refused below; Muse's one image is a first frame.
  const maxImages = seedance && !isMuseVideoModel(input.model) ? seedance.maxReferenceImages : tier.maxReferenceImages || MINIMAX_H3_MAX_REFERENCE_IMAGES
  // Resolution comes from the model; fixed tiers take no duration field.
  const seconds = Math.round(Number(input.duration ?? tier.minSeconds))
  if (seconds < tier.minSeconds || seconds > tier.maxSeconds) {
    throw new Error(tier.minSeconds === tier.maxSeconds
      ? `该 ${provider} 模型固定生成 ${tier.minSeconds} 秒视频`
      : `该 ${provider} 模型时长需为 ${tier.minSeconds}–${tier.maxSeconds} 秒`)
  }
  if (tier.allowedSeconds && !tier.allowedSeconds.includes(seconds)) {
    throw new Error(`该 ${provider} 模型时长只能是 ${tier.allowedSeconds.join(' 或 ')} 秒`)
  }
  if (images.length && seedance && !seedance.supportsUploadedReferences && !isMuseVideoModel(input.model)) {
    throw new Error('该 Seedance 模型只支持文生视频，不能使用参考图')
  }
  if (images.length && !seedance && !tier.maxReferenceImages) {
    throw new Error(`该 ${provider} 模型只支持文生视频，不能使用参考图`)
  }
  if (!images.length && 'requiresReference' in tier && tier.requiresReference) {
    throw new Error(`该 ${provider} 模型需要至少 1 张参考图，请改用参考图生视频`)
  }
  if (images.length > maxImages) {
    throw new Error(`${provider} 最多支持 ${maxImages} 张参考图`)
  }
  return {
    ...input.extra,
    model: input.model,
    prompt: input.prompt,
    ...(tier.minSeconds !== tier.maxSeconds ? { seconds } : {}),
    ...(input.aspectRatio && input.aspectRatio !== 'auto' && ratios.includes(input.aspectRatio) ? { aspect_ratio: input.aspectRatio } : {}),
    ...(images.length ? { images } : {}),
    ...(input.referenceVideoDataUrls?.length ? { videos: input.referenceVideoDataUrls } : {}),
    ...(input.referenceAudioDataUrls?.length ? { audios: input.referenceAudioDataUrls } : {}),
  }
}

export async function createCreatorVideo(
  apiKey: string,
  input: VideoGenerationInput,
): Promise<VideoGenerationResult> {
  const referenceImageDataUrls = (input.referenceImageDataUrls || []).filter(Boolean)
  if (input.imageDataUrl && referenceImageDataUrls.length) {
    throw new Error('首帧图与参考图不能同时用于同一个视频请求')
  }
  const h3Tier = miniMaxH3Tier(input.model)
  const seedanceTier = seedanceVideoTier(input.model)
  const videos = input.referenceVideoDataUrls?.length || 0
  const audios = input.referenceAudioDataUrls?.length || 0
  if (videos || audios) {
    const mediaTier = isZenH3(input.model) ? h3Tier : input.model.toLowerCase().startsWith('zenveo-') ? seedanceTier : null
    if (!mediaTier || input.imageDataUrl) {
      throw new Error('当前生成方式不支持参考视频或音频')
    }
    if (videos > (mediaTier.maxReferenceVideos || 0)) throw new Error('参考视频数量超出当前模型上限')
    if (audios > (mediaTier.maxReferenceAudios || 0)) throw new Error('参考音频数量超出当前模型上限')
  }
  const relayTier = h3Tier || seedanceTier
  const relayProvider = h3Tier ? 'MiniMax H3' : isMuseVideoModel(input.model) ? 'Muse' : isGrokRelayVideoModel(input.model) ? 'Grok' : 'Seedance'
  if (relayTier && input.imageDataUrl && !isMuseVideoModel(input.model)) {
    throw new Error(`${relayProvider} 不支持首帧图生视频，请改用参考图生视频`)
  }
  if (isMuseVideoModel(input.model) && referenceImageDataUrls.length > 1) {
    throw new Error('Muse 只支持 1 张首帧图，不支持多张参考图')
  }
  // Muse has no reference-image mode: its single image is the first frame, which
  // the relay payload carries in the same `images` field.
  const relayImages = isMuseVideoModel(input.model) && input.imageDataUrl
    ? [input.imageDataUrl, ...referenceImageDataUrls]
    : referenceImageDataUrls
  if (!relayTier && referenceImageDataUrls.length > 7) {
    throw new Error('参考图生视频最多支持 7 张参考图')
  }
  const normalizedModel = input.model.trim().replace(/^models\//i, '')
  if (!relayTier && referenceImageDataUrls.length && !/^grok-imagine-video-1\.5(?:$|-)/i.test(normalizedModel)) {
    throw new Error('参考图生视频仅支持 Grok Imagine Video 1.5 或 MiniMax H3 模型')
  }
  const payload = relayTier ? createRelayVideoPayload(input, relayTier, relayImages, relayProvider) : {
    ...input.extra,
    model: input.model,
    prompt: input.prompt,
    ...(input.duration !== undefined ? { duration: input.duration } : {}),
    ...(input.aspectRatio ? { aspect_ratio: input.aspectRatio } : {}),
    ...(input.resolution ? { resolution: input.resolution } : {}),
    ...(input.imageDataUrl ? { image: { url: input.imageDataUrl } } : {}),
    ...(referenceImageDataUrls.length
      ? { reference_images: referenceImageDataUrls.map(url => ({ url })) }
      : {}),
  }
  const body = await fetchJSON<any>(buildGatewayUrl('/v1/videos/generations'), {
    method: 'POST',
    headers: authHeaders(apiKey, { 'Content-Type': 'application/json', 'X-Sub2API-Creator': 'video' }),
    body: JSON.stringify(payload),
  })
  const id = String(
    body?.request_id ||
      body?.id ||
      body?.task_id ||
      body?.data?.request_id ||
      body?.data?.id ||
      body?.data?.task_id ||
      '',
  )
  return { ...body, id }
}

export async function getCreatorVideoStatus(
  apiKey: string,
  requestId: string,
): Promise<VideoStatusResult> {
  const body = await fetchJSON<any>(
    buildGatewayUrl(`/v1/videos/${encodeURIComponent(requestId)}`),
    { headers: authHeaders(apiKey, { 'X-Sub2API-Creator': 'video' }) },
    undefined,
    // A failed task is reported below as status "failed" with its reason.
    { keepErrorPayload: true },
  )
  const nested = body?.video || body?.data || {}
  const nestedVideo = nested?.video || {}
  // Relays (MiniMax H3, Seedance) report the video in metadata.url / result_url.
  // A relay may report a relative /v1/videos/{id}/content path; content download
  // already covers it with the key, so never fetch it as a playback URL.
  const metadataUrl = /^https?:\/\//i.test(String(body?.metadata?.url || '')) ? body.metadata.url : undefined
  const url =
    metadataUrl ||
    body?.result_url ||
    body?.url ||
    body?.video_url ||
    body?.download_url ||
    nested?.url ||
    nested?.video_url ||
    nested?.download_url ||
    nestedVideo?.url ||
    nestedVideo?.video_url ||
    nestedVideo?.download_url
  const rawProgress = body?.progress ?? nested?.progress ?? nestedVideo?.progress
  const progressIsPercentage = typeof rawProgress === 'string' && rawProgress.includes('%')
  const parsedProgress = typeof rawProgress === 'string'
    ? Number.parseFloat(rawProgress.replace('%', ''))
    : Number(rawProgress)
  const progress = Number.isFinite(parsedProgress)
    ? Math.max(0, Math.min(100, !progressIsPercentage && parsedProgress > 0 && parsedProgress < 1 ? parsedProgress * 100 : parsedProgress))
    : undefined
  const moderationRejected = nested?.respect_moderation === false || nestedVideo?.respect_moderation === false
  const error = [body?.error, nested?.error, nestedVideo?.error].find(hasCreatorErrorPayload)
    || (moderationRejected ? { message: '视频未通过上游内容审核，生成失败' } : undefined)
  return {
    ...body,
    id: String(
      body?.id ||
        body?.request_id ||
        body?.task_id ||
        nested?.id ||
        nested?.request_id ||
        nested?.task_id ||
        requestId,
    ),
    status: error ? 'failed' : String(body?.status || nested?.status || nestedVideo?.status || ''),
    ...(progress !== undefined ? { progress } : {}),
    ...(url ? { url: String(url) } : {}),
    // Overwrite the spread raw field so an empty placeholder never reads as a failure.
    error: error || undefined,
  }
}

export async function getCreatorVideoContent(apiKey: string, requestId: string): Promise<Blob> {
  const response = await fetch(
    buildGatewayUrl(`/v1/videos/${encodeURIComponent(requestId)}/content`),
    { headers: authHeaders(apiKey, { 'X-Sub2API-Creator': 'video' }) },
  )
  if (!response.ok) throw await parseCreatorError(response)
  if (response.status === 206) throw new Error('视频内容不完整，请稍后重试')
  const blob = await response.blob()
  if (!blob.size) throw new Error('视频内容为空，请稍后重试')
  if (blob.type.includes('json') || blob.type.startsWith('text/')) {
    throw new Error('视频内容接口返回了无效格式，请稍后重试')
  }
  // Some upstream relays return MP4 bytes as application/octet-stream. Chrome
  // does not reliably initialize a media element from that generic Blob type.
  return blob.type.startsWith('video/') ? blob : blob.slice(0, blob.size, 'video/mp4')
}

function validVideoDownload(blob: Blob): boolean {
  return blob.size > 0 && (blob.type.startsWith('video/') || blob.type === 'application/octet-stream')
}

export async function downloadCreatorVideo(url: string, apiKey?: string, requestId?: string): Promise<Blob> {
  // Local object URLs and the browser HTTP cache contain the original bytes.
  // Never send the gateway key to a media host. A partial playback response
  // cannot serve as a complete download; use the content endpoint instead.
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 1500)
  try {
    if (url) {
      const response = await fetch(url, {
        mode: 'cors',
        credentials: 'omit',
        cache: 'force-cache',
        signal: controller.signal,
      })
      if (response.ok && response.status !== 206) {
        const blob = await response.blob()
        if (validVideoDownload(blob)) return blob
      }
    }
  } catch {
    // A revoked object URL, CORS denial or expired URL must not block recovery.
  } finally {
    clearTimeout(timeout)
    controller.abort()
  }

  if (apiKey && requestId) return getCreatorVideoContent(apiKey, requestId)
  if (!url || /^(blob:|data:)/i.test(url)) throw new Error('本地视频缓存已失效，未找到可用的视频下载来源')

  const response = await fetch(url, { mode: 'cors', credentials: 'omit', cache: 'reload' })
  if (!response.ok) throw await parseCreatorError(response)
  const blob = await response.blob()
  if (response.status === 206 || !validVideoDownload(blob)) throw new Error('视频下载返回了无效或不完整的内容，请稍后重试')
  return blob
}

export async function downloadCreatorImage(apiKey: string, url: string): Promise<Blob> {
  // Reuse the original bytes the browser fetched for the preview/thumbnail.
  // Never send gateway credentials to the image CDN. Bound the whole read so
  // a cache miss or a stalled body cannot delay the server fallback indefinitely.
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 1500)
  try {
    const response = await fetch(url, {
      mode: 'cors',
      credentials: 'omit',
      cache: 'force-cache',
      signal: controller.signal,
    })
    if (response.ok) {
      const blob = await response.blob()
      if (blob.size && blob.type.startsWith('image/')) return blob
    }
  } catch {
    // Some image hosts do not allow CORS, or their cached URL has expired.
    // The authenticated gateway remains the compatibility fallback.
  } finally {
    clearTimeout(timeout)
    controller.abort()
  }

  const response = await fetch(buildGatewayUrl('/v1/images/download'), {
    method: 'POST',
    headers: authHeaders(apiKey, { 'Content-Type': 'application/json' }),
    body: JSON.stringify({ url }),
  })
  if (!response.ok) throw await parseCreatorError(response)
  const blob = await response.blob()
  if (!blob.size || !blob.type.startsWith('image/')) {
    throw new Error('图片下载接口返回了无效内容，请稍后重试')
  }
  return blob
}

export function isCreatorVideoComplete(status: string): boolean {
  return VIDEO_COMPLETE_STATUSES.has(status.trim().toLowerCase())
}

export async function getCreatorPlayableVideo(
  apiKey: string,
  requestId: string,
  status?: VideoStatusResult,
): Promise<Blob> {
  const current = status || await getCreatorVideoStatus(apiKey, requestId)
  if (current.status === 'failed') {
    const message = (current.error as { message?: unknown } | undefined)?.message
    throw new Error(typeof message === 'string' && message ? message : '视频生成失败')
  }
  if (!isCreatorVideoComplete(current.status) && !current.url) {
    throw new Error('视频仍在处理中')
  }

  // The content endpoint requires the API key, so media elements cannot use it directly.
  return getCreatorVideoContent(apiKey, requestId)
}
