export const gb = (bytes: number) => `${(bytes / 1e9).toFixed(1)} GB`

export const count = (n: number) => n.toLocaleString('en-US', { notation: n >= 10_000 ? 'compact' : 'standard' })

// Speed over several requests: all their tokens by all their time.
export function speed(totals: { speed_tokens: number; speed_ms: number }[]) {
  const tokens = totals.reduce((sum, t) => sum + t.speed_tokens, 0)
  const ms = totals.reduce((sum, t) => sum + t.speed_ms, 0)
  return ms ? `${((tokens * 1000) / ms).toFixed(1)} tok/s` : '—'
}
