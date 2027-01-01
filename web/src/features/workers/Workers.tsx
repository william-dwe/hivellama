import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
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
      <List hub={hub} workers={workers} live={live} onAdd={onAdd} onRotate={onRotate} onRevoke={onRevoke} />
      <StartOnDevice />
    </>
  )
}

function List({ hub, workers, live, onAdd, onRotate, onRevoke }: Props) {
  // Each refresh renders the rows again, which keeps "seen ... ago" right. While
  // refreshes fail nothing else does, so render on a timer then.
  const [, setTick] = useState(0)
  useEffect(() => {
    if (live) return
    const timer = setInterval(() => setTick(n => n + 1), 5000)
    return () => clearInterval(timer)
  }, [live])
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

// How long ago the worker was seen, with the date and time in a popover on hover,
// tap or keyboard focus. A popover is drawn above everything, so .table-wrap cannot
// clip it; the browser closes it on Escape and on a tap elsewhere.
function Seen({ lastSeen }: { lastSeen: string }) {
  const id = useId()
  const button = useRef<HTMLButtonElement>(null)
  const popover = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)
  const isOpen = () => popover.current!.matches(':popover-open')
  const hide = () => { if (isOpen()) popover.current!.hidePopover() }

  // Under the button, or over it at the bottom of the screen, and closed once the
  // button is scrolled out of sight. CSS anchors are still too new for this.
  const place = () => {
    if (!isOpen()) return
    const b = button.current!.getBoundingClientRect()
    const hidden = ['.table-wrap', '.scroll-region'].some(area => {
      const a = button.current!.closest(area)!.getBoundingClientRect()
      return b.right <= a.left || b.left >= a.right || b.bottom <= a.top || b.top >= a.bottom
    })
    if (hidden || b.bottom <= 0 || b.top >= innerHeight) return hide()
    const p = popover.current!
    const below = b.bottom + 6
    p.style.left = `${Math.max(8, Math.min(b.left, document.documentElement.clientWidth - p.offsetWidth - 8))}px`
    p.style.top = `${below + p.offsetHeight > innerHeight - 8 ? b.top - 6 - p.offsetHeight : below}px`
  }
  const show = () => {
    if (!isOpen()) popover.current!.showPopover()
    place()
  }

  useLayoutEffect(place) // a refresh may move the row
  useEffect(() => {
    if (!open) return
    addEventListener('scroll', place, true) // true: the table and the page scroll, not the window
    addEventListener('resize', place)
    return () => {
      removeEventListener('scroll', place, true)
      removeEventListener('resize', place)
    }
  })

  return (
    <>
      {/* popoverTarget tells the browser a tap on the button is not a tap elsewhere. */}
      <button ref={button} type="button" className="seen-btn" popoverTarget={id} popoverTargetAction="show"
        aria-describedby={id} onClick={show}
        onPointerEnter={e => { if (e.pointerType === 'mouse') show() }}
        onPointerLeave={e => { if (e.pointerType === 'mouse' && !e.currentTarget.matches(':focus-visible')) hide() }}
        onFocus={e => { if (e.currentTarget.matches(':focus-visible')) show() }}
        onBlur={hide}>
        seen {ago(lastSeen)}
      </button>
      <div ref={popover} id={id} popover="auto" className="seen-pop muted" onToggle={e => setOpen(e.newState === 'open')}>
        {fullSeen(lastSeen)}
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
        {seen && <div className="muted"><Seen lastSeen={w.last_seen} /></div>}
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
