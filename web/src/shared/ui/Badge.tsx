const STATES: Record<string, string> = {
  online: 'good', draining: 'warn', offline: 'bad', never_seen: '',
  loaded: 'good', ready: 'good', downloading: 'busy', pending: '',
  failed: 'bad', too_big_memory: 'warn', too_big_disk: 'warn', worker_offline: 'bad',
}

export function Badge({ state }: { state: string }) {
  return <span className={`badge ${STATES[state] ?? ''}`}>{state.replaceAll('_', ' ')}</span>
}
