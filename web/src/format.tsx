export const gb = (bytes: number) => `${(bytes / 1e9).toFixed(1)} GB`

const STATES: Record<string, string> = {
  online: 'good', draining: 'warn', offline: 'bad', never_seen: '',
  loaded: 'good', ready: 'good', downloading: 'busy', pending: '',
  failed: 'bad', too_big_memory: 'warn', too_big_disk: 'warn', worker_offline: 'bad',
}

export function Badge({ state }: { state: string }) {
  return <span className={`state ${STATES[state] ?? ''}`}>{state.replaceAll('_', ' ')}</span>
}

export const deletes = (workers: string[]) =>
  'These workers delete their downloaded copy of this model after their ' +
  `--keep-unused time (10 minutes unless changed): ${workers.join(', ')}.`
