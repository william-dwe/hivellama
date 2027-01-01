import { useEffect, useRef, useState } from 'react'
import type { Worker } from '../../shared/api/api'
import { Icon } from '../../shared/ui/icons'
import { Badge } from '../../shared/ui/Badge'
import { ago, fullSeen, gb } from '../../shared/lib/format'
import { HiveMap } from './HiveMap'
import { Disk, Memory } from './Share'
import { StartOnDevice } from './StartOnDevice'
import { hasReported, UpdateWorkers } from './UpdateWorkers'

type Props = {
  hub: string // its version
  workers: Worker[]
  live: boolean // false: the last refresh failed
  onAdd: () => void
  onRotate: (name: string) => void
  onRevoke: (name: string) => void
}

export function Workers({ hub, workers, live, onAdd, onRotate, onRevoke }: Props) {
  return (
    <>
      <HiveMap workers={workers} live={live} />
      <List hub={hub} workers={workers} onAdd={onAdd} onRotate={onRotate} onRevoke={onRevoke} />
      <StartOnDevice />
    </>
  )
}

function List({ hub, workers, onAdd, onRotate, onRevoke }: Omit<Props, 'live'>) {
  return (
    <section className="card">
      <div className="card-head">
        <h2 className="with-icon"><Icon name="bee" />List of Workers</h2>
        <button type="button" className="btn primary" onClick={onAdd}><Icon name="plus" />Add worker</button>
      </div>
      <div className="table-wrap">
        <table className="workers">
          <thead>
            <tr><th>Name</th><th>State</th><th>Memory</th><th>Disk</th><th>Installed</th><th aria-label="Actions" /></tr>
          </thead>
          <tbody>
            {workers.map(w => <Row key={w.name} hub={hub} w={w} onRotate={onRotate} onRevoke={onRevoke} />)}
            {!workers.length && <tr><td colSpan={6} className="empty">No workers yet.</td></tr>}
          </tbody>
        </table>
      </div>
      <UpdateWorkers hub={hub} workers={workers} />
    </section>
  )
}

function Seen({ id, last_seen }: { id: string; last_seen: string }) {
  // Recomputed on every refresh so the text stays right while the page stays open.
  const [now, setNow] = useState(() => Date.now())
  const btn = useRef<HTMLButtonElement>(null)
  const pop = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 5000)
    return () => clearInterval(timer)
  }, [])
  // Anchor the popover under its button: this Chromium has no element anchors yet.
  const show = () => {
    pop.current?.showPopover()
    const b = btn.current?.getBoundingClientRect()
    const p = pop.current
    if (b && p) {
      p.style.left = `${Math.max(8, b.left)}px`
      p.style.top = `${b.bottom + 6}px`
    }
  }
  const hide = () => pop.current?.hidePopover()
  const popId = `seen-pop-${id}`
  return (
    <>
      {/* popoverTarget* is not in @types/react 19.3 yet; the DOM does the rest. */}
      <button ref={btn} type="button" className="seen-btn muted" onFocus={show} onBlur={hide} {...({ popoverTargetAttribute: popId, popoverTargetAction: 'toggle' } as Record<string, string>)} aria-haspopup="dialog">
        seen {ago(last_seen, now)}
      </button>
      <div ref={pop} id={popId} popover="auto" className="seen-pop muted">
        {fullSeen(last_seen)}
      </div>
    </>
  )
}

function Row({ hub, w, onRotate, onRevoke }: { hub: string; w: Worker } & Pick<Props, 'onRotate' | 'onRevoke'>) {
  const seen = w.state !== 'never_seen'
  const reported = hasReported(w)
  const loaded = new Set(w.loaded ?? [])
  const parallel = w.limits?.max_parallel
  return (
    <tr>
      <td>
        <strong>{w.name}</strong>
        {seen && (
          <>
            <div className="muted">{w.address}</div>
            {reported && <div className="muted">Hivellama {w.version ?? 'unknown'}</div>}
            {reported && w.version && w.version !== hub && <div className="differs">differs from the hub, {hub}</div>}
            {w.ollama_version && <div className="muted">Ollama {w.ollama_version}</div>}
            {reported && parallel !== undefined && (
              <div className="muted">
                {parallel ? `${parallel} ${parallel === 1 ? 'request' : 'requests'} at once` : 'no request limit'}
              </div>
            )}
          </>
        )}
      </td>
      <td>
        <Badge state={w.state} />
        {seen && <div className="muted"><Seen id={w.name} last_seen={w.last_seen} /></div>}
        {reported && w.state !== 'online' && <div className="muted">values as last reported</div>}
      </td>
      {reported ? (
        <>
          <td><Memory w={w} /></td>
          <td><Disk w={w} /></td>
        </>
      ) : (
        <>
          <td>{seen ? <span className="muted">not reported</span> : '—'}</td>
          <td>{seen ? <span className="muted">not reported</span> : '—'}</td>
        </>
      )}
      <td>
        {w.installed?.map(m => (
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
