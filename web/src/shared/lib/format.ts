export const gb = (bytes: number) => `${(bytes / 1e9).toFixed(1)} GB`

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const pad = (n: number) => String(n).padStart(2, '0')

// "2 Jan 2027, 06:00" in the reader's own time zone.
export const fullSeen = (iso: string) => {
  const d = new Date(iso)
  return `${d.getDate()} ${MONTHS[d.getMonth()]} ${d.getFullYear()}, ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// How long ago an ISO timestamp was, counting whole units only: under a minute is
// "just now" (so is a clock ahead of ours), minutes to 59, hours to 47, then days.
export function ago(iso: string, now = Date.now()): string {
  const mins = Math.floor((now - new Date(iso).getTime()) / 60_000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins} min ago`
  const hours = Math.floor(mins / 60)
  if (hours < 48) return `${hours} hour${hours === 1 ? '' : 's'} ago`
  return `${Math.floor(hours / 24)} days ago` // never 1: that is still in hours
}

export const count = (n: number) => n.toLocaleString('en-US', { notation: n >= 10_000 ? 'compact' : 'standard' })

// Speed over several requests: all their tokens by all their time.
export function speed(totals: { speed_tokens: number; speed_ms: number }[]) {
  const tokens = totals.reduce((sum, t) => sum + t.speed_tokens, 0)
  const ms = totals.reduce((sum, t) => sum + t.speed_ms, 0)
  return ms ? `${((tokens * 1000) / ms).toFixed(1)} tok/s` : '—'
}
