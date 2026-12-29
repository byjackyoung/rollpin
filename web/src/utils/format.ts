export function formatDuration(ms: number): string {
  if (!ms || ms < 0) return '0ms'
  if (ms < 1000) return `${ms}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
  const mins = Math.floor(ms / 60_000)
  const secs = Math.round((ms % 60_000) / 1000)
  return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`
}

export function formatInterval(raw?: string): string {
  if (!raw) return '6h'
  return raw.replace(/0m0s$/, '').replace(/0s$/, '') || raw
}

export function formatRelativeTime(iso?: string): string {
  if (!iso) return 'never'
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000))
  if (diffSec < 15) return 'just now'
  if (diffSec < 60) return `${diffSec}s ago`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`
  return `${Math.floor(diffSec / 86400)}d ago`
}

export function formatTimestamp(iso?: string): string {
  if (!iso) return ''
  return new Date(iso).toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function shortDigest(digest?: string): string {
  if (!digest) return ''
  const clean = digest.replace(/^sha256:/, '')
  return `sha256:${clean.slice(0, 12)}`
}

export function extractTag(imageRef: string): string {
  if (!imageRef) return ''
  const atIdx = imageRef.indexOf('@')
  const withoutDigest = atIdx >= 0 ? imageRef.slice(0, atIdx) : imageRef
  const slashIdx = withoutDigest.lastIndexOf('/')
  const colonIdx = withoutDigest.lastIndexOf(':')
  if (colonIdx > slashIdx) {
    return withoutDigest.slice(colonIdx + 1)
  }
  if (atIdx >= 0) {
    return shortDigest(imageRef.slice(atIdx + 1))
  }
  return imageRef
}
