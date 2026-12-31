import { useEffect, useState, type FormEvent } from 'react'
import type { Join } from '../../shared/api/api'
import { call } from '../../shared/api/api'
import { Icon } from '../../shared/ui/icons'

type Run = (action: () => Promise<unknown>) => Promise<boolean>

// Approving has two steps, each on its own card: name the request by its code,
// then decide. A link that carries the code starts at the second. Nothing is
// approved without the button: such a link may come from anyone.
export function Approve({ code, run }: { code: string; run: Run }) {
  const [join, setJoin] = useState<Join | null>(null)
  const [failed, setFailed] = useState(false)
  const [done, setDone] = useState<Outcome | null>(null)
  const [tries, setTries] = useState(0) // looks up the same code again
  const path = `/joins/${encodeURIComponent(code)}`

  useEffect(() => {
    let current = true
    setJoin(null)
    setFailed(false)
    setDone(null)
    if (code) {
      void run(async () => {
        const found = await call<Join>('GET', path)
        if (current) setJoin(found)
      }).then(ok => { if (current) setFailed(!ok) })
    }
    return () => { current = false }
  }, [code, path, run, tries])

  async function decide(approve: boolean) {
    if (!join) return
    const ok = await run(() => approve ? call('POST', `${path}/approve`) : call('DELETE', path))
    if (!ok) return
    setDone({ approved: approve, name: join.name })
  }

  if (done) return <Confirmation {...done} />
  if (!code || failed) {
    return <EnterCode code={code} onSubmit={next => {
      if (location.hash === `#/approve/${next}`) setTries(n => n + 1)
      else location.hash = `#/approve/${next}`
    }} />
  }
  if (!join || join.code !== code) return <p className="muted">Looking for the request…</p>
  return <Decide join={join} onDecide={decide} />
}

// Codes are XXXX-XXXX; typed without the dash or in lower case is fine.
function tidy(typed: string) {
  const bare = typed.toUpperCase().replace(/[^A-Z0-9]/g, '')
  return bare.length === 8 ? `${bare.slice(0, 4)}-${bare.slice(4)}` : bare
}

function EnterCode({ code, onSubmit }: { code: string; onSubmit: (code: string) => void }) {
  const [typed, setTyped] = useState(code)

  function check(event: FormEvent) {
    event.preventDefault()
    onSubmit(encodeURIComponent(tidy(typed)))
  }

  return (
    <section className="card stack">
      <p className="muted">Step 1 of 2</p>
      <h2 className="with-icon"><Icon name="key" />Enter the code</h2>
      <p>Type the code shown in your device's terminal.</p>
      <form className="inline-form" onSubmit={check}>
        <input value={typed} onChange={e => setTyped(e.target.value)} required autoFocus aria-label="Code from the device"
          placeholder="XXXX-XXXX" maxLength={11} autoCapitalize="characters" />
        <button className="btn primary">Check code</button>
      </form>
    </section>
  )
}

function Decide({ join, onDecide }: { join: Join; onDecide: (approve: boolean) => void }) {
  return (
    <section className="card stack">
      <p className="muted">Step 2 of 2</p>
      <h2 className="with-icon"><Icon name="bee" />Approve this device?</h2>
      <dl className="facts">
        <dt>Name</dt><dd><strong>{join.name}</strong></dd>
        <dt>Asked from</dt><dd>{join.address}</dd>
        <dt>Code</dt><dd>{join.code}</dd>
        <dt>Expires</dt><dd>{new Date(join.expires_at).toLocaleTimeString()}</dd>
      </dl>
      {join.replaces && (
        <p className="alert warn">
          <strong>{join.name} already exists.</strong> Approving ends its current key.
        </p>
      )}
      <p className="muted"><a href="#/approve">Not the code you expected? Enter another</a></p>
      {join.approved ? <p>Already approved; waiting for the device.</p> : (
        <>
          <p className="muted">
            Approve only if you just started this on your own device. A worker receives the prompts sent to its models.
          </p>
          <div className="buttons">
            <button type="button" className="btn primary" onClick={() => onDecide(true)}>Approve</button>
            <button type="button" className="btn danger" onClick={() => onDecide(false)}>Reject</button>
          </div>
        </>
      )}
    </section>
  )
}

type Outcome = { approved: boolean; name: string }

const CLOSE_AFTER = 10

// The tab was most likely opened just for this, so it closes itself. A browser
// may refuse to close a tab that a script did not open, so say what to do then.
function Confirmation({ approved, name }: Outcome) {
  const [left, setLeft] = useState(CLOSE_AFTER)
  const [kept, setKept] = useState(false)

  useEffect(() => {
    if (kept) return
    if (left > 0) {
      const timer = setTimeout(() => setLeft(left - 1), 1000)
      return () => clearTimeout(timer)
    }
    window.close()
  }, [left, kept])

  return (
    <section className="card stack">
      <h2 className="with-icon"><Icon name={approved ? 'bee' : 'ban'} />{approved ? 'Worker approved' : 'Request rejected'}</h2>
      <p role="status">
        {approved
          ? `${name} collects its key within a few seconds. Then assign it models.`
          : `${name} gets no key.`}
      </p>
      {!kept && (left > 0 ? (
        <>
          <p>This tab closes in <strong className="countdown">{left}</strong> {left === 1 ? 'second' : 'seconds'}.</p>
          <progress max={CLOSE_AFTER} value={left} aria-label="Time until this tab closes" />
        </>
      ) : <p>Your browser did not let this tab close itself. You can close it now.</p>)}
      <p className="muted"><a href="#/workers">Go to Hive Workers</a></p>
      {!kept && left > 0 && (
        <div className="buttons">
          <button type="button" className="btn secondary" onClick={() => setKept(true)}>Keep this tab open</button>
        </div>
      )}
    </section>
  )
}
