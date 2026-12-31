import type { ReactNode } from 'react'
import type { Model, UsageTotal, Worker } from '../../shared/api/api'
import { gb, speed } from '../../shared/lib/format'
import { Badge } from '../../shared/ui/Badge'
import { Icon } from '../../shared/ui/icons'
import { Routing } from './Routing'
import { benchmarks, context, copyOn, sameModel, TYPES } from './types'

type Props = {
  model: Model
  workers: Worker[]
  totals: UsageTotal[] // of the last 30 days
  routingDamaged: boolean
  change: (action: () => Promise<unknown>) => Promise<boolean>
}

const NOT_ASSIGNED = 'not_assigned'

export function ModelPage({ model: m, workers, totals, routingDamaged, change }: Props) {
  const served = totals.filter(t => sameModel(t.model, m.name))
  const copy = (w?: Worker) => copyOn(w, m.name)
  const assigned = new Set(m.assignments.map(a => a.worker))
  // Assigned workers first, in their order; then any other that still has a copy.
  const rows = [
    ...m.assignments.map(a => ({ ...a, w: workers.find(w => w.name === a.worker) })),
    ...workers.filter(w => !assigned.has(w.name) && copy(w))
      .map(w => ({ worker: w.name, state: NOT_ASSIGNED, detail: 'has a copy, but gets no requests', w })),
  ]
  const onDisk = rows.map(r => copy(r.w)?.size).find(Boolean)
  return (
    <>
      <a className="back" href={`#/models/${m.type}`}>← Back to Models</a>
      <Details m={m} onDisk={onDisk} onWorker={workers.some(copy)} speed={speed(served)} />
      <section className="card">
        <div className="card-head">
          <h2 className="with-icon"><Icon name="bee" />Workers <span className="count">{rows.length}</span></h2>
        </div>
        {rows.length ? (
          <div className="table-wrap">
            <table className="model-workers">
              <thead><tr><th>Worker</th><th>Model</th><th>Speed</th></tr></thead>
              <tbody>
                {rows.map(({ worker, state, detail, w }) => {
                  const size = copy(w)?.size
                  // For a worker that is away, the hub knows only what it last reported.
                  const away = state === 'worker_offline'
                  return (
                    <tr key={worker}>
                      <td><strong>{worker}</strong><div>{w ? <Badge state={w.state} /> : <span className="muted">no such worker yet</span>}</div></td>
                      <td>
                        {!away && <Badge state={state} />}
                        {away && <div className="muted">{size ? 'had it when last seen' : 'not seen with it yet'}</div>}
                        {detail && <div className="muted">{detail}</div>}
                        {!!size && <div className="muted">{gb(size)} on disk</div>}
                      </td>
                      <td>{speed(served.filter(t => t.worker === worker))}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="empty">No worker has this model yet. To assign one, choose Edit next to it on the <a href={`#/models/${m.type}`}>Models page</a>.</p>
        )}
      </section>
      <Routing model={m} workers={workers} damaged={routingDamaged} change={change} />
    </>
  )
}

function Details({ m, onDisk, onWorker, speed }: { m: Model; onDisk?: number; onWorker: boolean; speed: string }) {
  const d = m.details
  const library = benchmarks(m.name)
  const facts: [string, ReactNode][] = [
    ['Available', <span className={`badge ${m.available ? 'good' : 'bad'}`}>{m.available ? 'yes' : 'no'}</span>],
    ['Speed, last 30 days', speed === '—' ? 'not measured yet' : speed],
    ['Keep loaded', m.keep_loaded ? 'yes' : 'no'],
    ['Type', TYPES.find(t => t.type === m.type)?.title ?? m.type],
    ['Size', m.size_gb ? `${m.size_gb} GB` : onDisk ? gb(onDisk) : ''],
    ['Parameters', d?.parameter_size],
    ['Quantization', d?.quantization],
    ['Context', d?.context_length ? `${context(d.context_length)} tokens` : ''],
    ['Family', d?.family],
  ]
  return (
    <section className="card">
      <div className="card-head"><h2>Details</h2></div>
      <dl className="specs">
        {facts.filter(([, value]) => value).map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
      </dl>
      {!d && <p className="muted note">{onWorker ? 'The hub has not read the other details yet.' : 'More details appear once a worker has it.'}</p>}
      {(!!d?.capabilities?.length || library) && (
        <div className="chips">
          {d?.capabilities?.map(c => <span key={c} className="chip">{c}</span>)}
          {library && <a className="chip link" href={library} target="_blank" rel="noreferrer">Benchmarks on Ollama ↗</a>}
        </div>
      )}
    </section>
  )
}

export function ModelNotFound({ name }: { name: string }) {
  return (
    <section className="card stack">
      <p className="any-length">{name ? <>This hub has no model called <strong>{name}</strong>. It may have been removed.</> : 'This address does not name a model.'}</p>
      <p><a href="#/models">Back to Models</a></p>
    </section>
  )
}
