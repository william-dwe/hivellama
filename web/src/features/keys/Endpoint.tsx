import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, call, type Access, type Key, type NewKey } from '../../shared/api/api'
import { ask } from '../../shared/ui/confirm'
import { Dialog } from '../../shared/ui/Dialog'
import { copy } from '../../shared/lib/clipboard'
import { Icon } from '../../shared/ui/icons'

const ACCESS: Record<Access, string> = { inference: 'Use models', viewer: 'Read overview' }

export function Endpoint({ run }: { run: (action: () => Promise<void>) => Promise<boolean> }) {
  const [keys, setKeys] = useState<Key[]>([])
  const [adding, setAdding] = useState(false)
  const opener = useRef<HTMLButtonElement>(null)

  const load = useCallback(() => run(async () => setKeys((await call<{ keys: Key[] }>('GET', '/keys')).keys)), [run])
  useEffect(() => void load(), [load])
  // Runs once the popup is gone: until then the button cannot take the focus.
  useEffect(() => (adding ? () => opener.current?.focus() : undefined), [adding])

  async function change(action: () => Promise<unknown>) {
    const worked = await run(async () => void (await action()))
    await load()
    return worked
  }

  const path = (key: Key) => `/keys/${encodeURIComponent(key.name)}`

  // add resolves with what went wrong, for the popup to show; run only handles a lost session.
  async function add(name: string, access: Access) {
    let problem = ''
    const signedIn = await run(async () => {
      try {
        await call<NewKey>('POST', '/keys', { name, access })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) throw err
        problem = (err as Error).message
      }
    })
    if (signedIn) await load()
    return problem
  }

  async function replace(k: Key) {
    const yes = await ask({ title: `Replace the key "${k.name}"?`, action: 'Replace key', danger: true,
      text: 'Whatever uses it stops working until it gets the new one.' })
    if (yes) await change(() => call('POST', `${path(k)}/rotate`))
  }

  async function remove(k: Key) {
    const yes = await ask({ title: `Delete the key "${k.name}"?`, action: 'Delete key', danger: true,
      text: 'Whatever uses it stops working at once. This cannot be undone.' })
    if (yes) await change(() => call('DELETE', path(k)))
  }

  async function toggle(k: Key) {
    // Turning a key on breaks nothing, so only turning it off asks.
    if (k.enabled) {
      const yes = await ask({ title: `Turn off "${k.name}"?`, action: 'Turn off', danger: true,
        text: 'Whatever uses it stops working at once, until you turn it on again.' })
      if (!yes) return
    }
    await change(() => call('PATCH', path(k), { enabled: !k.enabled }))
  }

  async function permit(k: Key, next: Access) {
    const yes = await ask({ title: `Change what "${k.name}" may do?`, action: 'Change',
      text: `It will be allowed to ${ACCESS[next].toLowerCase()} instead. Whatever uses it now stops working.` })
    if (yes) await change(() => call('PATCH', path(k), { access: next }))
  }

  return (
    <>
      <section className="card">
        <div className="card-head"><h2 className="with-icon"><Icon name="link" />API endpoint</h2></div>
        <Secret value={`${location.origin}/v1`} visible />
        <p className="muted note">
          OpenAI compatible. Use it as the base URL in 9router or any client, with a key that may use models. A 9router on
          the hub's own Docker network uses <code>http://hivellama:11600/v1</code>.
        </p>
      </section>

      <section className="card">
        <div className="card-head">
          <div>
            <h2 className="with-icon"><Icon name="key" />API keys</h2>
            <p className="muted">"Read overview" is for another tool's page, such as Butler's.</p>
          </div>
          <button ref={opener} type="button" className="btn primary" onClick={() => setAdding(true)}>
            <Icon name="plus" />Create key
          </button>
        </div>
        {keys.map(k => (
          <div key={k.name} className={k.enabled ? 'key-row' : 'key-row off'}>
            <strong>{k.name}</strong>
            <Secret value={k.key} />
            <select aria-label={`Permission of ${k.name}`} value={k.access} disabled={k.built_in}
              title={k.built_in ? 'The built-in keys keep their permission' : undefined}
              onChange={e => void permit(k, e.target.value as Access)}>
              {Object.entries(ACCESS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </select>
            <label className="switch">
              <input type="checkbox" role="switch" aria-label={`Key ${k.name} enabled`} checked={k.enabled}
                onChange={() => void toggle(k)} />
              {k.enabled ? 'On' : 'Off'}
            </label>
            <div className="key-actions">
              <button type="button" className="btn secondary small" onClick={() => void replace(k)}><Icon name="key" />Replace</button>
              <button type="button" className="btn danger small" disabled={k.built_in}
                title={k.built_in ? 'A built-in key can only be turned off or replaced' : undefined}
                onClick={() => void remove(k)}><Icon name="trash" />Delete</button>
            </div>
          </div>
        ))}
      </section>

      {adding && (
        <Dialog label="Create key" onClose={() => setAdding(false)}>
          <KeyForm onSave={add} onClose={() => setAdding(false)}
            onLateError={text => void run(() => Promise.reject(new Error(text)))} />
        </Dialog>
      )}
    </>
  )
}

type KeyFormProps = {
  onSave: (name: string, access: Access) => Promise<string>
  onClose: () => void
  onLateError: (text: string) => void // the popup was closed before the answer came
}

function KeyForm({ onSave, onClose, onLateError }: KeyFormProps) {
  const [name, setName] = useState('')
  const [access, setAccess] = useState<Access>('inference')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const field = useRef<HTMLInputElement>(null)
  const open = useRef(false)
  useEffect(() => {
    open.current = true
    return () => { open.current = false }
  }, [])

  function refuse(text: string) {
    setError(text)
    field.current?.focus()
  }

  async function save(event: FormEvent) {
    event.preventDefault()
    if (busy) return
    setBusy(true)
    setError('')
    const problem = await onSave(name.trim(), access)
    if (!open.current) {
      if (problem) onLateError(`Create key "${name.trim()}": ${problem}`)
      return
    }
    if (!problem) return onClose()
    setBusy(false)
    refuse(problem)
  }

  return (
    <form className="stack" onSubmit={save}>
      <h3>Create key</h3>
      {error && <p className="alert" role="alert">{error}</p>}
      <label className="field">Name
        {/* The browser's own message goes away by itself, so the popup shows it instead. */}
        <input ref={field} autoFocus value={name} onChange={e => setName(e.target.value)} required maxLength={63}
          placeholder="new-key-name" pattern="[a-z0-9][a-z0-9\-]*" title="lowercase letters, digits and dashes"
          autoComplete="off" autoCapitalize="none" spellCheck={false}
          onInvalid={e => {
            e.preventDefault()
            refuse(name ? 'Use only lowercase letters, digits and dashes, and do not start with a dash.' : 'Enter a name.')
          }} />
      </label>
      <label className="field">Permission
        <select value={access} onChange={e => setAccess(e.target.value as Access)}>
          {Object.entries(ACCESS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>
      </label>
      <div className="buttons">
        <button type="button" className="btn secondary" onClick={onClose}>Cancel</button>
        <button className="btn primary" disabled={busy}>Create key</button>
      </div>
    </form>
  )
}

export function Secret({ value, visible = false, copyLabel = 'Copy' }: { value: string; visible?: boolean; copyLabel?: string }) {
  const [shown, setShown] = useState(visible)
  const [note, setNote] = useState('')
  return (
    <div className="secret">
      <code>{shown ? value : `${value.slice(0, 9)}${'•'.repeat(12)}${value.slice(-4)}`}</code>
      {!visible && (
        <button type="button" className="btn ghost icon" aria-label={shown ? 'Hide' : 'Show'} title={shown ? 'Hide' : 'Show'}
          onClick={() => setShown(!shown)}><Icon name="eye" /></button>
      )}
      <button type="button" className="btn ghost icon" aria-label={copyLabel} title={copyLabel}
        onClick={async () => {
          const done = await copy(value)
          if (!done) setShown(true)
          setNote(done ? 'copied' : 'select and copy it by hand')
          setTimeout(() => setNote(''), 2500)
        }}>
        <Icon name="copy" />
      </button>
      {note && <span className="muted">{note}</span>}
    </div>
  )
}
