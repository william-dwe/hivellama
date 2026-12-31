import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { call, type Access, type Key, type NewKey } from '../../shared/api/api'
import { ask } from '../../shared/ui/confirm'
import { copy } from '../../shared/lib/clipboard'
import { Icon } from '../../shared/ui/icons'

const ACCESS: Record<Access, string> = { inference: 'Use models', viewer: 'Read overview' }

export function Endpoint({ run }: { run: (action: () => Promise<void>) => Promise<boolean> }) {
  const [keys, setKeys] = useState<Key[]>([])
  const [name, setName] = useState('')
  const [access, setAccess] = useState<Access>('inference')

  const load = useCallback(() => run(async () => setKeys((await call<{ keys: Key[] }>('GET', '/keys')).keys)), [run])
  useEffect(() => void load(), [load])

  async function change(action: () => Promise<unknown>) {
    const worked = await run(async () => void (await action()))
    await load()
    return worked
  }

  const path = (key: Key) => `/keys/${encodeURIComponent(key.name)}`

  async function add(event: FormEvent) {
    event.preventDefault()
    if (await change(() => call<NewKey>('POST', '/keys', { name: name.trim(), access }))) setName('')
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
          <form className="inline-form" onSubmit={add}>
            <input value={name} onChange={e => setName(e.target.value)} required maxLength={63} aria-label="New key name"
              placeholder="new-key-name" pattern="[a-z0-9][a-z0-9\-]*" title="lowercase letters, digits and dashes" />
            <select aria-label="Permission of the new key" value={access} onChange={e => setAccess(e.target.value as Access)}>
              {Object.entries(ACCESS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </select>
            <button className="btn primary"><Icon name="plus" />Create key</button>
          </form>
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
    </>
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
