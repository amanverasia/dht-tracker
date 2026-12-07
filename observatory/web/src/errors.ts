import { parseHash } from './lenses/route'

// Tells the operator when a visitor's page breaks. The report is a kind, the
// view name and a short message, posted to this site only (see
// internal/api/clienterror.go, which strips and logs it). Nothing else leaves
// the page: no URL, no stack, no identifiers. It stays off until
// installClientErrorReporting() runs, so tests and embeds never post.
type Kind = 'error' | 'rejection' | 'ws' | 'lens'

const ENDPOINT = '/api/client-error'
const MAX_PER_PAGE = 5
const MAX_MESSAGE = 300
// Noise that is not about this site's code.
const IGNORED = /ResizeObserver loop|^Script error\.?$/i

let enabled = false
const sent = new Set<string>()

export function reportClientError(kind: Kind, message: string): void {
  if (!enabled || sent.size >= MAX_PER_PAGE || IGNORED.test(message)) return
  const msg = message.slice(0, MAX_MESSAGE)
  const key = `${kind}:${msg}`
  if (sent.has(key)) return
  sent.add(key)
  const body = JSON.stringify({ kind, route: parseHash(location.hash).lens ?? 'other', msg })
  try {
    if (navigator.sendBeacon?.(ENDPOINT, new Blob([body], { type: 'text/plain' }))) return
  } catch { /* fall through to fetch */ }
  try { void fetch(ENDPOINT, { method: 'POST', body, keepalive: true }).catch(() => {}) } catch { /* reporting must never throw */ }
}

export function installClientErrorReporting(): void {
  if (enabled) return
  enabled = true
  window.addEventListener('error', e => {
    // An error thrown by another origin's script (an extension, say) is not ours.
    if (e.filename && !e.filename.startsWith(location.origin)) return
    reportClientError('error', e.message || 'error')
  })
  window.addEventListener('unhandledrejection', e => {
    const r = e.reason
    reportClientError('rejection', r instanceof Error ? r.message : String(r))
  })
}

// resetClientErrorReporting is for tests.
export function resetClientErrorReporting(): void {
  enabled = false
  sent.clear()
}
