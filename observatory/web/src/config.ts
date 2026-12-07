// Timing constants for the live connection, in one place.
export const POLL_MS = 2000
export const RETRY_SOCKET_MS = 60_000
export const BACKOFF_MIN = 1000
export const BACKOFF_MAX = 30_000
// The server sends a frame every second. An open socket silent this long is
// taken for dead (a half-open connection, or a laptop waking from sleep).
export const STALE_MS = 10_000
export const WATCH_MS = 5000
// A socket still CONNECTING after this long is abandoned and retried.
export const CONNECT_TIMEOUT_MS = 8000
// A tab hidden this long closes its socket and stops polling.
export const HIDDEN_CLOSE_MS = 60_000
// Consecutive failed polls / socket attempts before the HUD says "offline".
export const OFFLINE_AFTER = 3
// Fetch timeout for the REST API.
export const API_TIMEOUT_MS = 15_000
// Reconnect waits vary by ±30% so a restart does not bring every viewer
// back in the same second.
export const JITTER = 0.3

// jitter spreads ms by ±JITTER. random returns [0, 1); injectable for tests.
export function jitter(ms: number, random: () => number = Math.random): number {
  return Math.max(0, Math.round(ms * (1 + (random() * 2 - 1) * JITTER)))
}
