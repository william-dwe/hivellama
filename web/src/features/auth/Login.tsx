import { useState, type FormEvent, type ReactNode } from 'react'
import { call } from '../../shared/api/api'
import { Icon } from '../../shared/ui/icons'

type Props = { passwordSet: boolean; themeButton: ReactNode; onSignedIn: () => void }

export function Login({ passwordSet, themeButton, onSignedIn }: Props) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function signIn(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      await call('POST', '/login', { password: password.trim() })
      onSignedIn()
    } catch (err) {
      setError((err as Error).message === 'invalid or missing key' ? 'That was not accepted.' : (err as Error).message)
      setBusy(false)
    }
  }

  return (
    <div className="signin">
      <div className="signin-theme">{themeButton}</div>
      <div className="signin-box stack">
        <div className="signin-title">
          <span className="logo"><Icon name="bee" /></span>
          <h1>Hivellama</h1>
          <p className="muted">
            {passwordSet ? 'Enter your password to access the dashboard' : 'Sign in with the admin key, then set a password'}
          </p>
        </div>
        <form className="card stack" onSubmit={signIn}>
          {error && <p className="alert" role="alert">{error}</p>}
          <label className="field">{passwordSet ? 'Password' : 'Admin key'}
            <input type="password" autoFocus required autoComplete="current-password"
              value={password} onChange={e => setPassword(e.target.value)} />
          </label>
          <button className="btn primary" disabled={busy}>Sign in</button>
          <p className="muted center">
            {passwordSet ? 'Forgotten? The admin key works here too: ' : 'On the hub: '}
            <code>./hive hub admin-key</code>
          </p>
        </form>
      </div>
    </div>
  )
}
