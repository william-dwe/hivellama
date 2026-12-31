import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { call, type Settings as Values } from '../../shared/api/api'
import { ask } from '../../shared/ui/confirm'
import { Icon } from '../../shared/ui/icons'
import { savedTheme, setTheme, type Theme } from '../../shared/lib/theme'

type Props = {
  version: string
  passwordSet: boolean
  run: (action: () => Promise<void>) => Promise<boolean>
  onPasswordSet: () => void
  onTheme: () => void
}

export function Settings({ version, passwordSet, run, onPasswordSet, onTheme }: Props) {
  const [values, setValues] = useState<Values | null>(null)
  const [theme, setChosen] = useState<Theme>(savedTheme)
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const [saved, setSaved] = useState('') // which form was last saved

  const load = useCallback(() => run(async () => setValues(await call<Values>('GET', '/settings'))), [run])
  useEffect(() => void load(), [load])

  function choose(next: Theme) {
    setTheme(next)
    setChosen(next)
    onTheme()
  }

  async function saveHub(event: FormEvent) {
    event.preventDefault()
    setSaved('')
    if (await run(() => call('PUT', '/settings', values))) setSaved('hub')
  }

  async function savePassword(event: FormEvent) {
    event.preventDefault()
    setSaved('')
    const worked = await run(async () => {
      if (password !== again) throw new Error('The two passwords differ.')
      await call('PUT', '/password', { password })
    })
    if (!worked) return
    setPassword('')
    setAgain('')
    setSaved('password')
    onPasswordSet()
  }

  async function clearUsage() {
    const yes = await ask({ title: 'Clear the usage history?', action: 'Clear history', danger: true,
      text: 'All request counts, token counts and speeds are removed. This cannot be undone.' })
    if (yes && await run(() => call('DELETE', '/usage'))) setSaved('cleared')
  }

  return (
    <>
      <section className="card">
        <div className="card-head"><h2 className="with-icon"><Icon name="sun" />Appearance</h2></div>
        <div className="segmented" role="group" aria-label="Theme">
          {(['system', 'light', 'dark'] as Theme[]).map(t => (
            <button key={t} type="button" aria-pressed={t === theme} onClick={() => choose(t)}>
              {t[0].toUpperCase() + t.slice(1)}
            </button>
          ))}
        </div>
        <p className="muted note">Remembered in this browser.</p>
      </section>

      <section className="card">
        <div className="card-head"><h2 className="with-icon"><Icon name="key" />{passwordSet ? 'Change password' : 'Set a password'}</h2></div>
        <form className="stack narrow" onSubmit={savePassword}>
          <label className="field">New password
            <input type="password" autoComplete="new-password" required minLength={8}
              value={password} onChange={e => setPassword(e.target.value)} />
          </label>
          <label className="field">Again
            <input type="password" autoComplete="new-password" required minLength={8}
              value={again} onChange={e => setAgain(e.target.value)} />
          </label>
          <div className="line">
            <button className="btn primary">Save password</button>
            {saved === 'password' && <span className="badge good">saved</span>}
          </div>
        </form>
      </section>

      {values && (
        <section className="card">
          <div className="card-head"><h2 className="with-icon"><Icon name="gear" />Hub</h2></div>
          <form className="stack narrow" onSubmit={saveHub}>
            <label className="field">Stay signed in for (hours)
              <input type="number" required min={1} max={720} value={values.session_hours || ''}
                onChange={e => setValues({ ...values, session_hours: Number(e.target.value) })} />
              <span className="muted">Applies from the next sign-in.</span>
            </label>
            <label className="field">Keep usage history for (days)
              <input type="number" required min={1} max={90} value={values.usage_days || ''}
                onChange={e => setValues({ ...values, usage_days: Number(e.target.value) })} />
            </label>
            <label className="check">
              <input type="checkbox" checked={values.count_stream_tokens}
                onChange={e => setValues({ ...values, count_stream_tokens: e.target.checked })} />
              Count tokens of streamed replies
            </label>
            <p className="muted">
              Off leaves streaming requests exactly as the app sent them, and their tokens and speed are not recorded.
            </p>
            <div className="line">
              <button className="btn primary">Save settings</button>
              {saved === 'hub' && <span className="badge good">saved</span>}
            </div>
          </form>
        </section>
      )}

      <section className="card">
        <div className="card-head"><h2 className="with-icon"><Icon name="usage" />Usage history</h2></div>
        <div className="line">
          <button type="button" className="btn danger" onClick={() => void clearUsage()}><Icon name="trash" />Clear history</button>
          {saved === 'cleared' && <span className="badge good">cleared</span>}
        </div>
        <p className="muted note">Hub version {version}.</p>
      </section>
    </>
  )
}
