import { useRef, useState, type FormEvent } from 'react'

type Props = {
  onAdd: (name: string) => Promise<unknown>
  onCancel: () => void
  error: string
}

const VALID = /^[a-z0-9][a-z0-9-]{0,62}$/ // as in internal/entity/worker.go

// The checks are ours rather than the browser's, so that a refused name gets
// the same kind of message whether the page or the hub refused it.
export function AddWorker({ onAdd, onCancel, error }: Props) {
  const [name, setName] = useState('')
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const message = problem || error

  async function add(event: FormEvent) {
    event.preventDefault()
    if (busy) return
    const wanted = name.trim()
    if (!VALID.test(wanted)) {
      setProblem(wanted ? 'That name is not valid. Check it against the rule above.' : 'Type a name first.')
      input.current?.focus()
      return
    }
    setBusy(true)
    await onAdd(wanted)
    setBusy(false)
  }

  return (
    <form className="stack" onSubmit={add} noValidate>
      <h3>Add worker</h3>
      <p>Name the device that will run models. Next you get its key and the commands to run on it.</p>
      <div className="field">
        <label htmlFor="worker-name">Worker name</label>
        <input id="worker-name" ref={input} autoFocus value={name} placeholder="office-mac" required
          onChange={e => { setName(e.target.value); setProblem('') }}
          autoComplete="off" autoCapitalize="none" spellCheck={false}
          aria-invalid={!!message} aria-describedby="worker-name-hint worker-name-error" />
        <p id="worker-name-hint" className="muted hint">
          Lowercase letters, digits and dashes, starting with a letter or digit. Up to 63 characters.
        </p>
      </div>
      {message && <p id="worker-name-error" className="alert" role="alert">{message}</p>}
      <div className="buttons">
        <button type="button" className="btn secondary" onClick={onCancel}>Cancel</button>
        <button className="btn primary" disabled={busy}>Add worker</button>
      </div>
    </form>
  )
}
