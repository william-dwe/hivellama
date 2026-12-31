import { useEffect } from 'react'
import type { Model, ModelType, Worker } from '../../shared/api/api'
import { Badge } from '../../shared/ui/Badge'
import { Icon } from '../../shared/ui/icons'
import { benchmarks, context, copyOn, modelAddress, TYPES } from './types'

type Props = {
  models: Model[]
  workers: Worker[]
  focus: string // the type to scroll to
  onAdd: (type: ModelType) => void
  onEdit: (m: Model) => void
  onRemove: (m: Model) => void
}

export function Models({ models, workers, focus, onAdd, onEdit, onRemove }: Props) {
  useEffect(() => {
    document.getElementById(`type-${focus}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }, [focus])

  return (
    <>
      {TYPES.map(({ type, title, icon, about }) => {
        const group = models.filter(m => m.type === type)
        return (
          <section key={type} id={`type-${type}`} className="card">
            <div className="card-head">
              <div>
                <h2 className="with-icon"><Icon name={icon} />{title} <span className="count">{group.length}</span></h2>
                <p className="muted">{about}</p>
              </div>
              <button type="button" className="btn primary" aria-label={`Add model: ${title}`} onClick={() => onAdd(type)}>
                <Icon name="plus" />Add model
              </button>
            </div>
            {group.length ? (
              <div className="table-wrap">
                <table className="models">
                  <thead>
                    <tr><th>Model</th><th>Keep loaded</th><th>Available</th><th>Workers</th><th aria-label="Actions" /></tr>
                  </thead>
                  <tbody>
                    {group.map(m => (
                      <tr key={m.name}>
                        <td><strong><a href={modelAddress(m.name)}>{m.name}</a></strong><Details m={m} onWorker={workers.some(w => copyOn(w, m.name))} /></td>
                        <td>{m.keep_loaded ? 'yes' : 'no'}</td>
                        <td><span className={`badge ${m.available ? 'good' : 'bad'}`}>{m.available ? 'yes' : 'no'}</span></td>
                        <td>
                          {m.assignments.map(a => (
                            <div key={a.worker} className="line">
                              <span>{a.worker}: </span><Badge state={a.state} />
                              {a.detail && <span className="muted"> — {a.detail}</span>}
                            </div>
                          ))}
                          {!m.assignments.length && <span className="muted">not assigned</span>}
                        </td>
                        <td>
                          <div className="row-actions">
                            <button type="button" className="btn secondary small" onClick={() => onEdit(m)}><Icon name="edit" />Edit</button>
                            <button type="button" className="btn danger small" onClick={() => onRemove(m)}><Icon name="trash" />Remove</button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <p className="empty">No model configured yet</p>
            )}
          </section>
        )
      })}
    </>
  )
}

function Details({ m, onWorker }: { m: Model; onWorker: boolean }) {
  const d = m.details
  const size = m.size_gb ? `${m.size_gb} GB` : ''
  const facts = [
    d?.parameter_size && `${d.parameter_size} parameters`,
    d?.quantization,
    d?.context_length ? `${context(d.context_length)} context` : '',
    size,
  ].filter(Boolean)
  const library = benchmarks(m.name)
  const none = onWorker ? 'the hub has not read the details yet' : 'details appear once a worker has it'
  return (
    <>
      <div className="muted">{facts.join(' · ') || none}</div>
      <div className="chips">
        {d?.capabilities?.map(c => <span key={c} className="chip">{c}</span>)}
        {library && (
          <a className="chip link" href={library} target="_blank" rel="noreferrer">
            Benchmarks on Ollama ↗
          </a>
        )}
      </div>
    </>
  )
}
