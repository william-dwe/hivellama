import type { Worker } from '../../shared/api/api'
import { Icon } from '../../shared/ui/icons'
import { Badge } from '../../shared/ui/Badge'

// In pixels, and the same as .hive-map in style.css: the links are drawn 1:1.
const ROW = 44
const LINK = 88

// The hub with a link to each worker, half of them on each side. The link's
// line says the state too: whole, dashed (draining) or broken (not connected).
// Narrow cards show one list below the hub instead, with links drawn in CSS.
export function HiveMap({ workers }: { workers: Worker[] }) {
  const half = Math.floor(workers.length / 2)
  const left = workers.slice(0, half)
  const right = workers.slice(half)
  const online = workers.filter(w => w.state === 'online').length
  const summary = `${online} of ${workers.length} ${workers.length === 1 ? 'worker' : 'workers'} online`

  return (
    <section className="card">
      <div className="card-head">
        <h2 className="with-icon"><Icon name="link" />Hub and workers</h2>
        {workers.length > 0 && <span className="muted">{summary}</span>}
      </div>
      <div className="hive-map">
        {/* The drawing splits the workers in two; read aloud, they are one list. */}
        <div className="sr-only">
          <p>{workers.length ? `The hub, with ${summary}:` : 'The hub, with no workers yet.'}</p>
          <ul>
            {workers.map(w => <li key={w.name}>{w.name}: {w.state.replaceAll('_', ' ')}</li>)}
          </ul>
        </div>
        <div className="map" aria-hidden="true">
          {left.length > 0 && <><Nodes workers={left} /><Links workers={left} rows={right.length} mirrored /></>}
          <div className="hub"><Icon name="bee" /><strong>Hub</strong></div>
          {right.length > 0
            ? <><Links workers={right} rows={right.length} /><Nodes workers={right} /></>
            : <p className="muted">No workers yet</p>}
        </div>
      </div>
    </section>
  )
}

function Nodes({ workers }: { workers: Worker[] }) {
  return (
    <div className="nodes">
      {workers.map(w => (
        <div key={w.name} className="branch" data-state={w.state}>
          <div className="node"><span title={w.name}>{w.name}</span><Badge state={w.state} /></div>
        </div>
      ))}
    </div>
  )
}

// Drawn from the hub on the left to workers on the right, or mirrored. The
// shorter side is centred, as its workers are.
function Links({ workers, rows, mirrored = false }: { workers: Worker[]; rows: number; mirrored?: boolean }) {
  const middle = (rows * ROW) / 2
  const top = ((rows - workers.length) * ROW) / 2
  const x = (at: number) => (mirrored ? LINK - at : at)
  return (
    <svg className="links" viewBox={`0 0 ${LINK} ${rows * ROW}`}>
      {workers.map((w, i) => {
        const y = top + (i + 0.5) * ROW
        return <path key={w.name} data-state={w.state} pathLength={100}
          d={`M${x(0)} ${middle}C${x(LINK / 2)} ${middle} ${x(LINK / 2)} ${y} ${x(LINK)} ${y}`} />
      })}
    </svg>
  )
}
