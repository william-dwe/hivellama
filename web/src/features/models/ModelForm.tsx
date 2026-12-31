import { useState, type FormEvent } from 'react'
import type { Model, ModelSpec, ModelType } from '../../shared/api/api'

type Props = {
  model: Model | null // null adds a new one
  workers: string[]
  initialType: ModelType
  onSave: (spec: ModelSpec) => void
  onCancel: () => void
  error: string
}

export function ModelForm({ model, workers, initialType, onSave, onCancel, error }: Props) {
  const [name, setName] = useState(model?.name ?? '')
  const [type, setType] = useState<ModelType>(model?.type ?? initialType)
  const [chosen, setChosen] = useState<string[]>(model?.workers ?? [])
  const [keep, setKeep] = useState(model?.keep_loaded ?? false)
  const [size, setSize] = useState(model?.size_gb ? String(model.size_gb) : '')

  function save(event: FormEvent) {
    event.preventDefault()
    // Workers that no longer exist are dropped.
    onSave({ name: name.trim(), type, workers: workers.filter(w => chosen.includes(w)), keep_loaded: keep, size_gb: Number(size) || 0 })
  }

  return (
    <form className="stack" onSubmit={save}>
      <h3>{model ? `Edit ${model.name}` : 'Add model'}</h3>
      {error && <p className="alert" role="alert">{error}</p>}
      <label className="field">Name
        <input autoFocus value={name} onChange={e => setName(e.target.value)} readOnly={!!model}
          required maxLength={200} placeholder="qwen3:0.6b" />
      </label>
      <label className="field">Type
        <select value={type} onChange={e => setType(e.target.value as ModelType)}>
          <option value="chat">chat</option>
          <option value="embedding">embedding</option>
          <option value="systemone">systemone (decision model)</option>
        </select>
      </label>
      <fieldset>
        <legend>Workers</legend>
        {workers.map(w => (
          <label key={w} className="check">
            <input type="checkbox" checked={chosen.includes(w)}
              onChange={e => setChosen(e.target.checked ? [...chosen, w] : chosen.filter(c => c !== w))} /> {w}
          </label>
        ))}
        {!workers.length && <p className="muted">Add a worker first.</p>}
      </fieldset>
      <label className="check"><input type="checkbox" checked={keep} onChange={e => setKeep(e.target.checked)} /> Keep loaded</label>
      <label className="field">Size in GB
        <input type="number" min="0" step="any" value={size} onChange={e => setSize(e.target.value)} />
      </label>
      <p className="muted">A size lets the hub skip workers that are too small before downloading.</p>
      <div className="buttons">
        <button type="button" className="btn secondary" onClick={onCancel}>Cancel</button>
        <button className="btn primary">Save</button>
      </div>
    </form>
  )
}
