import type { Model } from './api'
import { Badge } from './format'

type Props = { models: Model[]; onEdit: (m: Model) => void; onRemove: (m: Model) => void }

export function Models({ models, onEdit, onRemove }: Props) {
  return (
    <div className="scroll">
      <table>
        <thead>
          <tr><th>Model</th><th>Type</th><th>Keep loaded</th><th>Size</th><th>Available</th><th>Workers</th><th>Actions</th></tr>
        </thead>
        <tbody>
          {models.map(m => (
            <tr key={m.name}>
              <td><strong>{m.name}</strong></td>
              <td>{m.type}</td>
              <td>{m.keep_loaded ? 'yes' : 'no'}</td>
              <td>{m.size_gb ? `${m.size_gb} GB` : '—'}</td>
              <td><span className={`state ${m.available ? 'good' : 'bad'}`}>{m.available ? 'yes' : 'no'}</span></td>
              <td>
                {m.assignments.map(a => (
                  <div key={a.worker}>
                    <span>{a.worker}: </span><Badge state={a.state} />
                    {a.detail && <span className="muted"> — {a.detail}</span>}
                  </div>
                ))}
                {!m.assignments.length && <span className="muted">not assigned</span>}
              </td>
              <td>
                <button type="button" onClick={() => onEdit(m)}>Edit</button>
                <button type="button" onClick={() => onRemove(m)}>Remove</button>
              </td>
            </tr>
          ))}
          {!models.length && <tr><td colSpan={7}>No models yet.</td></tr>}
        </tbody>
      </table>
    </div>
  )
}
