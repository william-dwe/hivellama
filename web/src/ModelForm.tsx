import { useState, type FormEvent } from 'react'
import type { Model, ModelSpec, ModelType } from './api'

type Props = {
  model: Model | null // null adds a new one
  workers: string[]
  onSave: (spec: ModelSpec) => void
  onCancel: () => void
}

export function ModelForm({ model, workers, onSave, onCancel }: Props) {
  const [name, setName] = useState(model?.name ?? '')
  const [type, setType] = useState<ModelType>(model?.type ?? 'chat')
  const [chosen, setChosen] = useState<string[]>(model?.workers ?? [])
  const [keep, setKeep] = useState(model?.keep_loaded ?? false)
  const [size, setSize] = useState(model?.size_gb ? String(model.size_gb) : '')

  function save(event: FormEvent) {
    event.preventDefault()
    // Workers that no longer exist are dropped.
    onSave({ name: name.trim(), type, workers: workers.filter(w => chosen.includes(w)), keep_loaded: keep, size_gb: Number(size) || 0 })
  }

  return (
    <form className="panel model" onSubmit={save}>
      <h3>{model ? `Edit ${model.name}` : 'Add model'}</h3>
      <label>
        Name{' '}
        <input autoFocus value={name} onChange={e => setName(e.target.value)} readOnly={!!model}
          required maxLength={200} placeholder="qwen3:0.6b" />
      </label>
      <label>
        Type{' '}
        <select value={type} onChange={e => setType(e.target.value as ModelType)}>
          <option value="chat">chat</option>
          <option value="embedding">embedding</option>
          <option value="systemone">systemone (decision model)</option>
        </select>
      </label>
      <fieldset>
        <legend>Workers</legend>
        {workers.map(w => (
          <label key={w}>
            <input type="checkbox" checked={chosen.includes(w)}
              onChange={e => setChosen(e.target.checked ? [...chosen, w] : chosen.filter(c => c !== w))} /> {w}
          </label>
        ))}
        {!workers.length && <p className="muted">Add a worker first.</p>}
      </fieldset>
      <label><input type="checkbox" checked={keep} onChange={e => setKeep(e.target.checked)} /> Keep loaded</label>
      <label>Size in GB <input type="number" min="0" step="any" value={size} onChange={e => setSize(e.target.value)} /></label>
      <p className="muted">A size lets the hub skip workers that are too small before downloading.</p>
      <button>Save</button> <button type="button" onClick={onCancel}>Cancel</button>
    </form>
  )
}
