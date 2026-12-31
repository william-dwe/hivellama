export const gb = (bytes: number) => `${(bytes / 1e9).toFixed(1)} GB`

const STATES: Record<string, string> = {
  online: 'good', draining: 'warn', offline: 'bad', never_seen: '',
  loaded: 'good', ready: 'good', downloading: 'busy', pending: '',
  failed: 'bad', too_big_memory: 'warn', too_big_disk: 'warn', worker_offline: 'bad',
}

export function Badge({ state }: { state: string }) {
  return <span className={`badge ${STATES[state] ?? ''}`}>{state.replaceAll('_', ' ')}</span>
}

export const deletes = (workers: string[]) =>
  'These workers delete their downloaded copy of this model after their ' +
  `--keep-unused time (10 minutes unless changed): ${workers.join(', ')}.`

export const count = (n: number) => n.toLocaleString('en-US', { notation: n >= 10_000 ? 'compact' : 'standard' })

// Speed over several requests: all their tokens by all their time.
export function speed(totals: { speed_tokens: number; speed_ms: number }[]) {
  const tokens = totals.reduce((sum, t) => sum + t.speed_tokens, 0)
  const ms = totals.reduce((sum, t) => sum + t.speed_ms, 0)
  return ms ? `${((tokens * 1000) / ms).toFixed(1)} tok/s` : '—'
}

// The clipboard API only exists on https; the hub is plain http in the tailnet.
export async function copy(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    const box = document.createElement('textarea')
    box.value = text
    document.body.append(box)
    box.select()
    const done = document.execCommand('copy')
    box.remove()
    return done
  }
}
