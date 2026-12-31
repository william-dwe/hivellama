import { useCallback, useEffect, useState, type FormEvent } from 'react'
import type { Join } from '../../shared/api/api'
import { call } from '../../shared/api/api'
import { Icon } from '../../shared/ui/icons'

type Props = { code: string; run: (action: () => Promise<unknown>) => Promise<boolean> }

// Approve lets in one waiting device, named by the code it shows. Nothing is
// approved without the button: a link to this page may come from anyone.
export function Approve({ code, run }: Props) {
  const [typed, setTyped] = useState(code)
  const [join, setJoin] = useState<Join | null>(null)
  const [done, setDone] = useState('')
  const path = `/joins/${encodeURIComponent(code)}`

  const load = useCallback(async () => {
    setJoin(null)
    setDone('')
    if (code) await run(async () => setJoin(await call<Join>('GET', path)))
  }, [code, path, run])
  useEffect(() => {
    setTyped(code)
    void load()
  }, [code, load])

  function check(event: FormEvent) {
    event.preventDefault()
    const next = `#/approve/${encodeURIComponent(typed.trim().toUpperCase())}`
    if (location.hash === next) void load()
    else location.hash = next
  }

  async function decide(approve: boolean) {
    const done = await run(() => approve ? call('POST', `${path}/approve`) : call('DELETE', path))
    if (!done || !join) return
    setJoin(null)
    setDone(approve
      ? `Approved. ${join.name} collects its key within a few seconds; then assign it models.`
      : `Rejected ${join.name}.`)
  }

  return (
    <section className="card stack">
      <h2 className="with-icon"><Icon name="key" />Approve a worker</h2>
      <form className="inline-form" onSubmit={check}>
        <input value={typed} onChange={e => setTyped(e.target.value)} required aria-label="Code from the device"
          placeholder="XXXX-XXXX" maxLength={9} autoCapitalize="characters" />
        <button className="btn secondary">Check code</button>
      </form>
      {done && <p role="status">{done} <a href="#/workers">Hive Workers</a></p>}
      {join && (
        <div className="stack">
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
          {join.approved ? <p>Already approved; waiting for the device.</p> : (
            <>
              <p className="muted">
                Approve only if you just started this on your own device. A worker receives the prompts sent to its models.
              </p>
              <div className="buttons">
                <button type="button" className="btn primary" onClick={() => void decide(true)}>Approve</button>
                <button type="button" className="btn danger" onClick={() => void decide(false)}>Reject</button>
              </div>
            </>
          )}
        </div>
      )}
    </section>
  )
}
