import { useCallback, useEffect, useRef, useState } from 'react'
import { Adapters } from '../features/adapters/Adapters'
import { ApiError, call, type Model, type ModelSpec, type ModelType, type NewKey, type Overview, type Session, type Usage as UsageData } from '../shared/api/api'
import { ask, ConfirmHost } from '../shared/ui/confirm'
import { Dialog } from '../shared/ui/Dialog'
import { Secret } from '../shared/ui/Secret'
import { Approve } from '../features/workers/Approve'
import { Endpoint } from '../features/keys/Endpoint'
import { deletes, sameModel, TYPES } from '../features/models/types'
import { Icon, type IconName } from '../shared/ui/icons'
import { Logo } from '../shared/ui/Logo'
import { Login } from '../features/auth/Login'
import { ModelForm } from '../features/models/ModelForm'
import { ModelNotFound, ModelPage } from '../features/models/ModelPage'
import { Models } from '../features/models/Models'
import { Settings } from '../features/settings/Settings'
import { isDark, toggleTheme } from '../shared/lib/theme'
import { Usage } from '../features/usage/Usage'
import { AddWorker } from '../features/workers/AddWorker'
import { Workers } from '../features/workers/Workers'

// The revision is the one the form was filled from, so a change made meanwhile
// by someone else is refused instead of overwritten.
type Editing = { model: Model | null; type: ModelType; revision: string }

const PAGES = {
  endpoint: { title: 'Endpoint & Keys', about: 'Where to send requests, and who may', icon: 'link' },
  workers: { title: 'Hive Workers', about: 'Devices that run models for this hub', icon: 'bee' },
  approve: { title: 'Approve a worker', about: 'Let a waiting device join', icon: 'key' },
  models: { title: 'Models', about: 'What to serve, and on which workers', icon: 'models' },
  model: { title: 'Model', about: 'Its details, workers and routing', icon: 'models' },
  adapters: { title: 'Adapters', about: 'Combos and the vision adapter', icon: 'adapters' },
  usage: { title: 'Usage', about: 'Requests, tokens and speed', icon: 'usage' },
  settings: { title: 'Settings', about: 'Appearance, sign-in and usage history', icon: 'gear' },
} satisfies Record<string, { title: string; about: string; icon: IconName }>

type Page = keyof typeof PAGES

// Pages without a place of their own in the sidebar, and the one they belong to.
const PARENTS: Partial<Record<Page, Page>> = { approve: 'workers', model: 'models' }

// The model named in the address, or "" when it cannot be read.
function modelInAddress() {
  try {
    return decodeURIComponent(location.hash.slice('#/model/'.length))
  } catch {
    return ''
  }
}

// The page is kept in the address, so that a reload stays on it.
function currentPage(): { page: Page; sub: string } {
  const [, page = '', sub = ''] = location.hash.split('/')
  if (page === 'model') return { page, sub: modelInAddress() }
  return { page: Object.hasOwn(PAGES, page) ? (page as Page) : 'workers', sub }
}

export function App() {
  const [{ page, sub }, setPlace] = useState(currentPage)
  const [dark, setDark] = useState(isDark)
  const [session, setSession] = useState<Session | null>(null)
  const [data, setData] = useState<Overview | null>(null)
  const [usage, setUsage] = useState<UsageData>({ totals: [], recent: [] })
  const [days, setDays] = useState(7)
  const [error, setError] = useState('')
  const [lost, setLost] = useState('') // why the last refresh failed
  const [newKey, setNewKey] = useState<NewKey | null>(null)
  const [editing, setEditing] = useState<Editing | null>(null)
  const [adding, setAdding] = useState(false) // a worker
  const latest = useRef(0) // drops replies that a newer refresh has overtaken

  const loadSession = useCallback(async () => {
    try {
      setSession(await call<Session>('GET', '/session'))
      setLost('')
    } catch (err) {
      setLost(`Cannot read the hub: ${(err as Error).message}`)
    }
  }, [])
  useEffect(() => void loadSession(), [loadSession])

  const signedOut = useCallback(() => {
    latest.current++
    setSession(s => s && { ...s, signed_in: false })
    setData(null)
    setNewKey(null)
    setEditing(null)
    setAdding(false)
    setError('')
    void loadSession()
  }, [loadSession])

  const signedIn = session?.signed_in ?? false
  // The period only matters on the usage page; a model shows the longest one.
  const period = page === 'usage' ? days : 30

  const refresh = useCallback(async () => {
    if (!signedIn) return
    const mine = ++latest.current
    try {
      const [overview, counted] = await Promise.all([
        call<Overview>('GET', '/overview'),
        call<UsageData>('GET', `/usage?days=${period}`),
      ])
      if (mine !== latest.current) return
      setData(overview)
      setUsage(counted)
      setLost('')
    } catch (err) {
      if (mine !== latest.current) return
      if (err instanceof ApiError && err.status === 401) return signedOut()
      setLost(`Cannot read the hub: ${(err as Error).message}`)
    }
  }, [signedIn, period, signedOut])

  useEffect(() => {
    void refresh()
    const timer = setInterval(() => void refresh(), 5000)
    return () => clearInterval(timer)
  }, [refresh])

  useEffect(() => {
    const show = () => {
      setPlace(currentPage())
      setEditing(null)
      setAdding(false)
      setError('')
    }
    addEventListener('hashchange', show)
    return () => removeEventListener('hashchange', show)
  }, [])

  // run does one action and reports how it went.
  const run = useCallback(async (action: () => Promise<unknown>): Promise<boolean> => {
    setError('')
    try {
      await action()
      return true
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) signedOut()
      else {
        const stale = err instanceof ApiError && err.status === 412
        setError((err as Error).message + (stale ? '. Close the form and open it again.' : ''))
      }
      return false
    }
  }, [signedOut])

  // change also shows the new state, whether or not the action worked.
  async function change(action: () => Promise<unknown>) {
    const worked = await run(action)
    await refresh()
    return worked
  }

  const workerPath = (name: string) => `/workers/${encodeURIComponent(name)}`

  const addWorker = (name: string) => change(async () => {
    setNewKey(await call<NewKey>('POST', '/workers', { name }))
    setAdding(false)
  })

  async function rotate(name: string) {
    const yes = await ask({ title: `Give ${name} a new key?`, action: 'Replace key', danger: true,
      text: 'The old one stops working at once, and the device needs the new one.' })
    if (!yes) return
    void change(async () => setNewKey(await call<NewKey>('POST', `${workerPath(name)}/key`)))
  }

  async function revoke(name: string) {
    const text = 'It can no longer check in, so it keeps the models it has downloaded. ' +
      'To free its disk, first unassign its models and wait until it has deleted them.'
    if (!(await ask({ title: `Revoke ${name}?`, text, action: 'Revoke', danger: true }))) return
    void change(() => call('DELETE', workerPath(name)))
  }

  async function saveModel(spec: ModelSpec) {
    if (!data || !editing) return
    const { model, revision } = editing
    if (!model && data.models.some(m => sameModel(m.name, spec.name))) {
      return setError(`${spec.name} is already listed: use its Edit button.`)
    }
    const exists = new Set(data.workers.map(w => w.name))
    const dropped = (model?.workers ?? []).filter(w => exists.has(w) && !spec.workers.includes(w))
    if (dropped.length && !(await ask({ title: `Unassign ${spec.name}?`, text: deletes(dropped), action: 'Unassign', danger: true }))) return
    void change(async () => {
      await call('PUT', '/models', spec, revision)
      setEditing(null)
    })
  }

  async function removeModel(m: Model) {
    if (!data) return
    const revision = data.revision
    const text = m.workers.length ? deletes(m.workers) : 'No worker has it assigned.'
    if (!(await ask({ title: `Remove ${m.name}?`, text, action: 'Remove', danger: true }))) return
    void change(async () => {
      await call('DELETE', `/models?name=${encodeURIComponent(m.name)}`, undefined, revision)
      setEditing(null)
    })
  }

  async function signOut() {
    await run(() => call('POST', '/logout'))
    signedOut()
  }

  const changeTheme = () => setDark(isDark())
  const themeButton = (
    <button type="button" className="btn icon ghost" aria-label={`Switch to ${dark ? 'light' : 'dark'} mode`}
      title={`Switch to ${dark ? 'light' : 'dark'} mode`} onClick={() => { toggleTheme(); changeTheme() }}>
      <Icon name={dark ? 'sun' : 'moon'} />
    </button>
  )
  const alert = (error || lost) && <p className="alert" role="alert">{error || lost}</p>

  if (!session) return <div className="signin">{alert}</div>
  if (!session.signed_in) {
    return <Login passwordSet={session.password_set} themeButton={themeButton} onSignedIn={() => void loadSession()} />
  }
  if (!data) return <div className="signin">{alert}</div>

  const { about, icon } = PAGES[page]
  const section = PARENTS[page] ?? page
  const model = page === 'model' ? data.models.find(m => sameModel(m.name, sub)) : undefined
  const title = page === 'model' ? model?.name ?? 'Model not found' : PAGES[page].title
  const closeForm = () => { setEditing(null); setAdding(false); setError('') }
  return (
    <div className="shell">
      <aside className="sidebar pane">
        <div className="lights" aria-hidden="true"><i /><i /><i /></div>
        <div className="brand">
          <Logo />
          <div>
            <strong>Hivellama</strong>
            <span className="muted">hub {data.version}</span>
          </div>
        </div>
        <nav aria-label="Main">
          {(Object.keys(PAGES) as Page[]).filter(p => !PARENTS[p]).map(p => (
            <div key={p} className="nav-group">
              <a className="nav" href={`#/${p}`} aria-current={p === section ? 'page' : undefined}>
                <Icon name={PAGES[p].icon} />{PAGES[p].title}
                {p === 'models' && <span className="chevron"><Icon name="chevron" /></span>}
              </a>
              {p === 'models' && section === 'models' && (
                <div className="subnav">
                  {TYPES.map(t => (
                    <a key={t.type} className="nav" href={`#/models/${t.type}`}
                      aria-current={page === 'models' && sub === t.type ? 'location' : undefined}>
                      <Icon name={t.icon} />{t.title}
                    </a>
                  ))}
                </div>
              )}
            </div>
          ))}
        </nav>
        <div className="sidebar-foot">
          <button type="button" className="btn ghost small" onClick={() => void signOut()}>
            <Icon name="out" />Sign out
          </button>
        </div>
      </aside>

      <main>
        <header className="top">
          <div className="grow">
            <h1><Icon name={icon} />{title}</h1>
            <p className="muted">{about}</p>
          </div>
          {themeButton}
        </header>
        <div key={page} className="scroll-region">
          <div className="content">
            {!editing && !adding && alert}
            {!session.password_set && (
              <p className="alert warn">
                No password set yet. <a href="#/settings">Set one in Settings</a>.
              </p>
            )}
            {page === 'endpoint' && <Endpoint run={run} />}
            {page === 'settings' && (
              <Settings version={data.version} passwordSet={session.password_set} run={run}
                onPasswordSet={() => void loadSession()} onTheme={changeTheme} />
            )}
            {page === 'approve' && <Approve code={sub} run={run} />}
            {page === 'workers' && <Workers hub={data.version} workers={data.workers} live={!lost} onAdd={() => { setError(''); setAdding(true) }} onRotate={rotate} onRevoke={revoke} />}
            {page === 'models' && (
              <>
                {data.differs_from_file && (
                  <p className="alert warn">
                    <strong>Not in hive.yaml.</strong> These models differ from <code>hive.yaml</code> and will be
                    replaced the next time it changes. Workers delete downloads that are no longer assigned after
                    their <code>--keep-unused</code> time.
                  </p>
                )}
                <Models models={data.models} workers={data.workers} focus={sub} onRemove={removeModel}
                  onAdd={type => setEditing({ model: null, type, revision: data.revision })}
                  onEdit={model => setEditing({ model, type: model.type, revision: data.revision })} />
              </>
            )}
            {page === 'model' && (model
              ? <ModelPage key={model.name} model={model} workers={data.workers} totals={usage.totals}
                  routingDamaged={data.routing_damaged} change={change} />
              : <ModelNotFound name={sub} />)}
            {page === 'adapters' && <Adapters models={data.models} error={error} run={run} />}
            {page === 'usage' && <Usage usage={usage} days={days} onDays={setDays} />}
          </div>
        </div>
      </main>

      {editing && (
        <Dialog label={editing.model ? `Edit ${editing.model.name}` : 'Add model'} onClose={closeForm}>
          <ModelForm key={editing.model?.name ?? ''} model={editing.model} initialType={editing.type}
            workers={data.workers.map(w => w.name)} error={error} onSave={saveModel} onCancel={closeForm} />
        </Dialog>
      )}
      {adding && (
        <Dialog label="Add worker" onClose={closeForm}>
          <AddWorker error={error} onAdd={addWorker} onCancel={closeForm} />
        </Dialog>
      )}
      {newKey && (
        <Dialog label={`Key for ${newKey.name}`}>
          <div className="stack">
            <h3>Key for {newKey.name}</h3>
            <p>The key is shown only this once.</p>
            <p className="muted">1. First time on that device, clone the repository there:</p>
            <code className="key">git clone https://github.com/william-dwe/hivellama && cd hivellama</code>
            <p className="muted">2. Inside the clone, run this and choose Worker:</p>
            <code className="key">./hive</code>
            <p className="muted">It asks for these and how much to share. The key comes last and stays hidden as you paste it.</p>
            <dl className="facts">
              <dt>Hub URL</dt><dd><code>{location.origin}</code></dd>
              <dt>Worker name</dt><dd><code>{newKey.name}</code></dd>
            </dl>
            <div className="field">Key<Secret value={newKey.key} visible copyLabel="Copy key" /></div>
            <p className="muted">Or skip the questions: run this in step 2 instead, then paste the key.</p>
            <code className="key">./hive worker up --hub {location.origin} --name {newKey.name}</code>
            <div className="buttons">
              <button type="button" className="btn primary" onClick={() => setNewKey(null)}>I have copied it</button>
            </div>
          </div>
        </Dialog>
      )}
      <ConfirmHost />
    </div>
  )
}
