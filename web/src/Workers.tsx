import { useState, type FormEvent } from 'react'
import type { Worker } from './api'
import { Badge, gb } from './format'

type Props = {
  workers: Worker[]
  onAdd: (name: string) => Promise<boolean>
  onRotate: (name: string) => void
  onRevoke: (name: string) => void
}

export function Workers({ workers, onAdd, onRotate, onRevoke }: Props) {
  const [name, setName] = useState('')

  async function add(event: FormEvent) {
    event.preventDefault()
    if (await onAdd(name.trim())) setName('')
  }

  return (
    <>
      <h2>Workers</h2>
      <div className="scroll">
        <table>
          <thead>
            <tr><th>Name</th><th>State</th><th>Memory</th><th>Free disk</th><th>Limits</th><th>Installed</th><th>Actions</th></tr>
          </thead>
          <tbody>
            {workers.map(w => <Row key={w.name} w={w} onRotate={onRotate} onRevoke={onRevoke} />)}
            {!workers.length && <tr><td colSpan={7}>No workers yet.</td></tr>}
          </tbody>
        </table>
      </div>
      <form onSubmit={add}>
        <label>
          New worker{' '}
          <input value={name} onChange={e => setName(e.target.value)} required maxLength={63}
            pattern="[a-z0-9][a-z0-9\-]*" title="lowercase letters, digits and dashes" />
        </label>{' '}
        <button>Add worker</button>
      </form>
    </>
  )
}

function Row({ w, onRotate, onRevoke }: { w: Worker } & Pick<Props, 'onRotate' | 'onRevoke'>) {
  const seen = w.state !== 'never_seen'
  const loaded = new Set(seen ? w.loaded : [])
  return (
    <tr>
      <td>
        <strong>{w.name}</strong>
        {seen && <div className="muted">{w.address} · Ollama {w.ollama_version}</div>}
      </td>
      <td>
        <Badge state={w.state} />
        {seen && <div className="muted">seen {new Date(w.last_seen).toLocaleTimeString()}</div>}
      </td>
      <td>{seen ? gb(w.ram_bytes) : '—'}</td>
      <td>{seen ? gb(w.free_disk_bytes) : '—'}</td>
      <td>
        {seen && (
          <>
            <div>model ≤ {w.limits.max_memory_bytes ? gb(w.limits.max_memory_bytes) : 'no limit'}</div>
            <div>disk ≤ {w.limits.max_disk_bytes ? gb(w.limits.max_disk_bytes) : 'no limit'}</div>
            <div>at once ≤ {w.limits.max_parallel || 'no limit'}</div>
          </>
        )}
      </td>
      <td>
        {seen && w.installed.map(m => (
          <div key={m.name}>{m.name} ({gb(m.size)}{loaded.has(m.name) ? ', loaded' : ''})</div>
        ))}
      </td>
      <td>
        <button type="button" onClick={() => onRotate(w.name)}>New key</button>
        <button type="button" onClick={() => onRevoke(w.name)}>Revoke</button>
      </td>
    </tr>
  )
}
