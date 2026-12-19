import type { SeedanceVideoTier } from '@/utils/seedanceVideo'

export const ZEN_REFERENCE_TOTAL_MB = 48
export const ZEN_REFERENCE_TOTAL_BYTES = ZEN_REFERENCE_TOTAL_MB * 1024 * 1024
export const referenceFormats = {
  image: ['image/png', 'image/jpeg', 'image/webp', 'image/gif'],
  video: ['video/mp4', 'video/webm'],
  audio: ['audio/mpeg', 'audio/mp4', 'audio/aac', 'audio/flac', 'audio/ogg', 'audio/wav'],
}
export type ReferenceKind = keyof typeof referenceFormats
export const kindNames = { image: '图片', video: '视频', audio: '音频' }
export const referenceKinds = Object.keys(kindNames) as ReferenceKind[]
const extensions: Record<string, string> = {
  mp4: 'video/mp4', webm: 'video/webm', mp3: 'audio/mpeg', m4a: 'audio/mp4',
  aac: 'audio/aac', flac: 'audio/flac', ogg: 'audio/ogg', wav: 'audio/wav',
}
const aliases: Record<string, string> = {
  'audio/mp3': 'audio/mpeg', 'audio/x-m4a': 'audio/mp4', 'audio/m4a': 'audio/mp4',
  'audio/x-wav': 'audio/wav', 'audio/wave': 'audio/wav', 'audio/x-flac': 'audio/flac',
  'audio/x-aac': 'audio/aac', 'application/ogg': 'audio/ogg',
}

export function normalizedReferenceFile(file: File) {
  const extension = file.name.split('.').pop()?.toLowerCase() || ''
  const mime = !file.type || file.type === 'application/octet-stream'
    ? extensions[extension] : aliases[file.type]
  return mime ? new File([file], file.name, { type: mime, lastModified: file.lastModified }) : file
}

export function referenceKind(file: Blob): ReferenceKind {
  if (file.type.startsWith('video/')) return 'video'
  if (file.type.startsWith('audio/')) return 'audio'
  return 'image'
}

export function zenLimits(tier: Pick<SeedanceVideoTier, 'maxReferenceImages' | 'maxReferenceVideos' | 'maxReferenceAudios'>) {
  return { image: tier.maxReferenceImages, video: tier.maxReferenceVideos || 0, audio: tier.maxReferenceAudios || 0 }
}

export function zenAccept(limits: ReturnType<typeof zenLimits>) {
  return [
    ...referenceKinds.flatMap(kind => limits[kind] ? referenceFormats[kind] : []),
    ...Object.entries(extensions).filter(([, type]) => limits[type.startsWith('video/') ? 'video' : 'audio']).map(([ext]) => '.' + ext),
  ].join(',')
}
