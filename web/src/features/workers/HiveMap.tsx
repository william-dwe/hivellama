import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import type { Worker } from '../../shared/api/api'
import { Icon, type IconName } from '../../shared/ui/icons'
import { clamp, fit, HUB, layout, link, NODE, type View } from './hiveLayout'

const STEP = 1.25 // one press of a zoom button
const MOVE = 40 // pixels, one press of an arrow key
const OLD = 12_000 // two missed refreshes, in ms

const requests = (n: number) => `${n} ${n === 1 ? 'request' : 'requests'} running`

type Props = {
  workers: Worker[]
  live: boolean // false: the last refresh failed
}

// The hub with a line to each worker. A line is lit only while the hub counts a
// request running on that worker, as of the last refresh. Older counts are not shown.
export function HiveMap({ workers, live }: Props) {
  const [old, setOld] = useState(false)
  useEffect(() => {
    setOld(false)
    const timer = setTimeout(() => setOld(true), OLD)
    return () => clearTimeout(timer)
  }, [workers]) // new with every refresh
  const known = live && !old
  const running = (w: Worker) => (known ? w.in_flight ?? 0 : 0)
  const total = workers.reduce((sum, w) => sum + running(w), 0)
  const online = workers.filter(w => w.state === 'online').length
  const summary = `${online} of ${workers.length} ${workers.length === 1 ? 'worker' : 'workers'} online`
  const state = (w: Worker) => w.state.replaceAll('_', ' ')

  const canvas = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  const [moved, setMoved] = useState<View | null>(null) // null: fitted
  const drag = useRef<{ id: number; x: number; y: number; before: View | null } | null>(null)
  useLayoutEffect(() => {
    const el = canvas.current!
    const measure = () => setWidth(el.clientWidth)
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [])

  const map = layout(workers.length, width)
  const fitted = fit(map, width)
  const view = moved ? clamp(moved, map) : fitted
  const change = (next: (v: View) => View) => setMoved(now => clamp(next(now ? clamp(now, map) : fitted), map))
  const zoom = (by: number) => change(v => {
    const { k } = clamp({ ...v, k: v.k * by }, map)
    return { k, x: (v.x * k) / v.k, y: (v.y * k) / v.k }
  })
  const move = (x: number, y: number) => change(v => ({ ...v, x: v.x + x, y: v.y + y }))

  function onKeyDown(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return // the browser's own shortcuts
    const act = {
      ArrowLeft: () => move(MOVE, 0), ArrowRight: () => move(-MOVE, 0),
      ArrowUp: () => move(0, MOVE), ArrowDown: () => move(0, -MOVE),
      '+': () => zoom(STEP), '=': () => zoom(STEP), '-': () => zoom(1 / STEP), '0': () => setMoved(null),
    }[e.key]
    if (!act) return
    e.preventDefault()
    act()
  }
  function onPointerDown(e: PointerEvent<HTMLDivElement>) {
    if (e.button !== 0 || drag.current) return
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, before: moved }
  }
  function onPointerMove(e: PointerEvent) {
    const from = drag.current
    if (from?.id !== e.pointerId) return
    drag.current = { ...from, x: e.clientX, y: e.clientY }
    move(e.clientX - from.x, e.clientY - from.y)
  }
  function onPointerEnd(e: PointerEvent) {
    if (drag.current?.id !== e.pointerId) return
    // Cancelled: the finger turned out to scroll the page, so the map stays as it was.
    if (e.type === 'pointercancel') setMoved(drag.current.before)
    drag.current = null
  }

  return (
    <section className="card">
      <div className="card-head">
        <h2 className="with-icon"><Icon name="link" />Hub and workers</h2>
        {workers.length > 0 && <span className="muted">{summary}</span>}
      </div>
      {/* The drawing goes around the hub; read aloud, it is one list. */}
      <div className="sr-only">
        <p>{workers.length ? `The hub, with ${summary}${total ? ` and ${requests(total)}` : ''}:` : 'The hub, with no workers yet.'}</p>
        <ul>
          {workers.map(w => <li key={w.name}>{w.name}: {state(w)}{running(w) ? `, ${requests(running(w))}` : ''}</li>)}
        </ul>
      </div>
      <div className={`hive-map ${map.kind}`}>
        <div ref={canvas} className="canvas" tabIndex={0} role="group" data-zoomed={view.k > fitted.k || undefined}
          aria-label="Map of the hub and its workers. The arrow keys move it, plus and minus zoom, zero fits it."
          style={{ height: map.height, backgroundSize: `${40 * view.k}px ${40 * view.k}px`,
            backgroundPosition: `calc(50% + ${view.x}px) calc(50% + ${view.y}px)` }}
          onKeyDown={onKeyDown} onPointerDown={onPointerDown} onPointerMove={onPointerMove}
          onPointerUp={onPointerEnd} onPointerCancel={onPointerEnd}>
          <div className="world" aria-hidden="true" style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.k})` }}>
            <svg>
              {workers.map((w, i) => <Line key={w.name} d={link(map.nodes[i], map.nodeWidth)} active={running(w) > 0} />)}
            </svg>
            <div className="hub" data-active={total > 0 || undefined}
              style={{ width: HUB.w, height: HUB.h, left: -HUB.w / 2, top: -HUB.h / 2 }}>
              <span className="tile-icon"><Icon name="bee" /></span>
              <strong>Hub</strong>
              {total > 0 && <span className="running" title={requests(total)}>{total}</span>}
            </div>
            {workers.map((w, i) => (
              <div key={w.name} className="node" data-state={w.state} data-active={running(w) > 0 || undefined}
                style={{ width: map.nodeWidth, height: NODE.h, left: map.nodes[i].x - map.nodeWidth / 2, top: map.nodes[i].y - NODE.h / 2 }}>
                <span className="tile-icon"><Icon name="device" /></span>
                <div>
                  <strong title={w.name}>{w.name}</strong>
                  <span className="state">{state(w)}{running(w) > 0 && ` · ${running(w)} running`}</span>
                </div>
              </div>
            ))}
            {!workers.length && <p className="muted">No workers yet</p>}
          </div>
        </div>
        <div className="zoom">
          <Control icon="plus" label="Zoom in" onClick={() => zoom(STEP)} />
          <Control icon="minus" label="Zoom out" onClick={() => zoom(1 / STEP)} />
          <Control icon="fit" label="Fit the map" onClick={() => setMoved(null)} />
        </div>
      </div>
      <p className="muted hint note">
        {known
          ? 'Requests running at the last refresh, every 5 seconds. Shorter ones may not show.'
          : 'The hub has not answered lately, so running requests are not shown.'}
      </p>
    </section>
  )
}

function Line({ d, active }: { d: string; active: boolean }) {
  if (!active) return <path d={d} />
  return (
    <g className="active">
      <path className="glow" d={d} />
      <path className="beam" d={d} />
      <path className="dashes" d={d} />
      {/* A dash of no length with round ends: a dot that moves along the line. */}
      <path className="dot" d={d} pathLength={100} />
    </g>
  )
}

function Control({ icon, label, onClick }: { icon: IconName; label: string; onClick: () => void }) {
  return <button type="button" aria-label={label} title={label} onClick={onClick}><Icon name={icon} /></button>
}
