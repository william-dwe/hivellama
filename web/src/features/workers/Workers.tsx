import { useState, type FormEvent } from 'react'
import type { Worker } from '../../shared/api/api'
import { Icon } from '../../shared/ui/icons'
import { Badge } from '../../shared/ui/Badge'
import { gb } from '../../shared/lib/format'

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
    <section className="card">
      <div className="card-head">
        <h2 className="with-icon"><Icon name="bee" />Hive Workers</h2>
        <form className="inline-form" onSubmit={add}>
          <input value={name} onChange={e => setName(e.target.value)} required maxLength={63} aria-label="New worker name"
            placeholder="new-worker-name" pattern="[a-z0-9][a-z0-9\-]*" title="lowercase letters, digits and dashes" />
          <button className="btn primary"><Icon name="plus" />Add worker</button>
        </form>
      </div>
      <p className="muted">
        Or start on the device. The first time, run <code>git clone https://github.com/william-dwe/hivellama && cd hivellama</code>.
        Then, inside the clone, run <code>./hive</code>, choose Worker and enter the hub URL <code>{location.origin}</code>.
        At the key prompt, press Enter and <a href="#/approve">approve its code</a>.
      </p>
      <div className="table-wrap">
        <table>
          <thead>
            <tr><th>Name</th><th>State</th><th>Memory</th><th>Disk</th><th>Installed</th><th aria-label="Actions" /></tr>
          </thead>
          <tbody>
            {workers.map(w => <Row key={w.name} w={w} onRotate={onRotate} onRevoke={onRevoke} />)}
            {!workers.length && <tr><td colSpan={6} className="empty">No workers yet.</td></tr>}
          </tbody>
        </table>
      </div>
    </section>
  )
}

function Row({ w, onRotate, onRevoke }: { w: Worker } & Pick<Props, 'onRotate' | 'onRevoke'>) {
  const seen = w.state !== 'never_seen'
  const loaded = new Set(seen ? w.loaded : [])
  return (
    <tr>
      <td>
        <strong>{w.name}</strong>
        {seen && (
          <>
            <div className="muted">{w.address}</div>
            <div className="muted">Ollama {w.ollama_version}</div>
          </>
        )}
      </td>
      <td>
        <Badge state={w.state} />
        {seen && <div className="muted">seen {new Date(w.last_seen).toLocaleTimeString()}</div>}
      </td>
      <td>
        {seen ? (
          <>
            {gb(w.ram_bytes)}
            <div className="muted">
              {w.limits.max_memory_bytes ? `models up to ${gb(w.limits.max_memory_bytes)}` : 'any model that fits'}
            </div>
            <div className="muted">
              {w.limits.max_parallel ? `${w.limits.max_parallel} requests at once` : 'no request limit'}
            </div>
          </>
        ) : '—'}
      </td>
      <td>{seen ? <Disk w={w} /> : '—'}</td>
      <td>
        {seen && w.installed.map(m => (
          <div key={m.name} className="installed">
            {m.name}
            <div className="muted">{gb(m.size)}{loaded.has(m.name) ? ', loaded' : ''}</div>
          </div>
        ))}
      </td>
      <td>
        <div className="row-actions">
          <button type="button" className="btn secondary small" onClick={() => onRotate(w.name)}><Icon name="key" />New key</button>
          <button type="button" className="btn danger small" onClick={() => onRevoke(w.name)}><Icon name="ban" />Revoke</button>
        </div>
      </td>
    </tr>
  )
}

// With a limit, the bar is how much of the shared space the models already take.
function Disk({ w }: { w: Worker }) {
  const used = (w.installed ?? []).reduce((sum, m) => sum + m.size, 0)
  const limit = w.limits?.max_disk_bytes
  return (
    <>
      {limit ? (
        <>
          {gb(used)} of {gb(limit)}
          <progress className={used > limit * 0.9 ? 'full' : ''} max={limit} value={used} aria-label="Shared disk used" />
        </>
      ) : <>{gb(used)} used</>}
      <div className="muted">{gb(w.free_disk_bytes ?? 0)} free on device</div>
    </>
  )
}
