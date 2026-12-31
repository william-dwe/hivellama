import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, call, type Model, type ModelSpec, type NewKey, type Overview } from './api'
import { deletes } from './format'
import { ModelForm } from './ModelForm'
import { Models } from './Models'
import { Workers } from './Workers'

// Kept only until the tab closes.
const STORE = 'hive-key'
const REFUSED = 'That key was not accepted.'

// The revision is the one the form was filled from, so a change made meanwhile
// by someone else is refused instead of overwritten.
type Editing = { model: Model | null; revision: string }

const canonical = (name: string) => (name.slice(name.lastIndexOf('/') + 1).includes(':') ? name : `${name}:latest`)

export function App() {
  const [key, setKey] = useState(() => sessionStorage.getItem(STORE) ?? '')
  const [typed, setTyped] = useState('')
  const [data, setData] = useState<Overview | null>(null)
  const [error, setError] = useState('')
  const [lost, setLost] = useState('') // why the last refresh failed
  const [newKey, setNewKey] = useState<NewKey | null>(null)
  const [editing, setEditing] = useState<Editing | null>(null)
  const latest = useRef(0) // drops replies that a newer refresh has overtaken

  const signOut = useCallback((message: string) => {
    latest.current++
    sessionStorage.removeItem(STORE)
    setKey('')
    setData(null)
    setNewKey(null)
    setEditing(null)
    setLost('')
    setError(message)
  }, [])

  const refresh = useCallback(async () => {
    if (!key) return
    const mine = ++latest.current
    try {
      const overview = await call<Overview>(key, 'GET', '/overview')
      if (mine !== latest.current) return
      sessionStorage.setItem(STORE, key)
      setData(overview)
      setLost('')
    } catch (err) {
      if (mine !== latest.current) return
      if (err instanceof ApiError && err.status === 401) return signOut(REFUSED)
      setLost(`Cannot read the hub: ${(err as Error).message}`)
    }
  }, [key, signOut])

  useEffect(() => {
    void refresh()
    const timer = setInterval(() => void refresh(), 5000)
    return () => clearInterval(timer)
  }, [refresh])

  // change runs one action, then shows the new state whether or not it worked.
  async function change(action: () => Promise<void>): Promise<boolean> {
    setError('')
    let worked = false
    try {
      await action()
      worked = true
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        signOut(REFUSED)
        return false
      }
      const stale = err instanceof ApiError && err.status === 412
      setError((err as Error).message + (stale ? '. Close the form and open it again.' : ''))
    }
    await refresh()
    return worked
  }

  const workerPath = (name: string) => `/workers/${encodeURIComponent(name)}`

  const addWorker = (name: string) =>
    change(async () => setNewKey(await call<NewKey>(key, 'POST', '/workers', { name })))

  function rotate(name: string) {
    if (!confirm(`Give ${name} a new key? The old one stops working at once, and the device needs the new one.`)) return
    void change(async () => setNewKey(await call<NewKey>(key, 'POST', `${workerPath(name)}/key`)))
  }

  function revoke(name: string) {
    const text = `Revoke ${name}? It can no longer check in, so it keeps the models it has downloaded. ` +
      'To free its disk, first unassign its models and wait until it has deleted them.'
    if (!confirm(text)) return
    void change(() => call(key, 'DELETE', workerPath(name)))
  }

  function saveModel(spec: ModelSpec) {
    if (!data || !editing) return
    const { model, revision } = editing
    if (!model && data.models.some(m => canonical(m.name) === canonical(spec.name))) {
      return setError(`${spec.name} is already listed: use its Edit button.`)
    }
    const exists = new Set(data.workers.map(w => w.name))
    const dropped = (model?.workers ?? []).filter(w => exists.has(w) && !spec.workers.includes(w))
    if (dropped.length && !confirm(`Unassign ${spec.name}? ${deletes(dropped)}`)) return
    void change(async () => {
      await call(key, 'PUT', '/models', spec, revision)
      setEditing(null)
    })
  }

  function removeModel(m: Model) {
    if (!data) return
    const revision = data.revision
    if (!confirm(`Remove ${m.name}?${m.workers.length ? ` ${deletes(m.workers)}` : ''}`)) return
    void change(async () => {
      await call(key, 'DELETE', `/models?name=${encodeURIComponent(m.name)}`, undefined, revision)
      setEditing(null)
    })
  }

  function signIn(event: FormEvent) {
    event.preventDefault()
    setError('')
    setKey(typed.trim())
    setTyped('')
  }

  return (
    <>
      <header>
        <h1>Hivellama</h1>
        {data && <span className="muted">hub {data.version}</span>}
        {data && <button type="button" onClick={() => signOut('')}>Forget key</button>}
      </header>
      {(error || lost) && <p className="error" role="alert">{error || lost}</p>}

      {!data ? (
        <form onSubmit={signIn}>
          <label>Admin key <input type="password" autoComplete="off" required value={typed} onChange={e => setTyped(e.target.value)} /></label>{' '}
          <button>Open</button>
          <p className="muted">On the hub: <code>./hive hub admin-key</code></p>
        </form>
      ) : (
        <main>
          {newKey && (
            <section className="panel">
              <p><strong>Key for {newKey.name}.</strong> It is shown only this once.</p>
              <p><code>{newKey.key}</code></p>
              <p className="muted">On that device, clone the repository, run <code>./hive</code> and choose “Worker”.</p>
              <button type="button" onClick={() => setNewKey(null)}>I have copied it</button>
            </section>
          )}

          <Workers workers={data.workers} onAdd={addWorker} onRotate={rotate} onRevoke={revoke} />

          <h2>Models</h2>
          {data.differs_from_file && (
            <p className="notice">
              <span className="state warn">Not in hive.yaml:</span> these models differ from <code>hive.yaml</code> and
              will be replaced the next time it changes. Workers delete downloads that are no longer assigned after
              their <code>--keep-unused</code> time.
            </p>
          )}
          <Models models={data.models} onRemove={removeModel}
            onEdit={model => setEditing({ model, revision: data.revision })} />
          <button type="button" onClick={() => setEditing({ model: null, revision: data.revision })}>Add model</button>
          {editing && (
            <ModelForm key={editing.model?.name ?? ''} model={editing.model} workers={data.workers.map(w => w.name)}
              onSave={saveModel} onCancel={() => setEditing(null)} />
          )}
        </main>
      )}
    </>
  )
}
