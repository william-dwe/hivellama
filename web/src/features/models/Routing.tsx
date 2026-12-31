import { useEffect, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import { ApiError, call, type Model, type Strategy, type Worker } from '../../shared/api/api'
import { Badge } from '../../shared/ui/Badge'
import { Icon } from '../../shared/ui/icons'

type Mode = 'default' | Strategy
type Draft = { mode: Mode; order: string[] }

const MODES: { mode: Mode; title: string; about: string }[] = [
  { mode: 'default', title: 'Default', about: 'Workers with the model loaded first, then the least busy. There is no order to set.' },
  { mode: 'fallback', title: 'Fallback', about: 'Every request goes to the first worker. The next one gets it only if that one fails.' },
  { mode: 'round_robin', title: 'Round robin', about: 'Workers take turns, in this order. If one fails, the next one gets the request.' },
]

type Props = {
  model: Model
  workers: Worker[]
  damaged: boolean // the hub cannot read any saved setting
  change: (action: () => Promise<unknown>) => Promise<boolean>
}

export function Routing({ model, workers, damaged, change }: Props) {
  // What was chosen but not saved. While there is none, the page follows the hub.
  const [draft, setDraft] = useState<Draft | null>(null)
  const [status, setStatus] = useState<'' | 'saving' | 'saved'>('')
  const [error, setError] = useState('')
  const [moved, setMoved] = useState('')
  const stored = useRef(false)

  // The draft of a saved setting is dropped once the hub's own copy has arrived.
  useEffect(() => {
    if (!stored.current) return
    stored.current = false
    setDraft(null)
  }, [model])

  // The model's workers in the given order, then any it does not name, by name
  // as the hub does. A revoked worker is in neither: saving it would be refused.
  const arrange = (order: string[]) => {
    const mine = model.workers.filter(name => workers.some(w => w.name === name)).sort()
    return [...order.filter(name => mine.includes(name)), ...mine.filter(name => !order.includes(name))]
  }
  const saved: Draft = { mode: model.routing?.mode ?? 'default', order: arrange(model.routing?.workers ?? []) }
  const { mode, order } = draft ? { mode: draft.mode, order: arrange(draft.order) } : saved
  const dirty = mode !== saved.mode || (mode !== 'default' && order.join() !== saved.order.join())
  const saving = status === 'saving'

  function edit(next: Draft) {
    stored.current = false
    setDraft(next)
    setStatus('')
    setError('')
  }

  function move(i: number, by: number, button: HTMLButtonElement) {
    const next = [...order]
    ;[next[i], next[i + by]] = [next[i + by], next[i]]
    flushSync(() => {
      edit({ mode, order: next })
      setMoved(`${order[i]} is now ${i + by + 1} of ${order.length}`)
    })
    // At either end the button used is disabled, which would lose the keyboard's place.
    if (button.disabled) button.parentElement?.querySelector<HTMLButtonElement>('button:enabled')?.focus()
  }

  async function save() {
    setStatus('saving')
    setError('')
    setMoved('')
    setDraft({ mode, order })
    let worked = false
    await change(async () => {
      try {
        if (mode === 'default') await call('DELETE', `/models/routing?name=${encodeURIComponent(model.name)}`)
        else await call('PUT', '/models/routing', { name: model.name, mode, workers: order })
        worked = stored.current = true
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) throw err // signs out
        setError((err as Error).message)
      }
    })
    setStatus(worked ? 'saved' : '')
  }

  return (
    <section className="card routing stack">
      <div>
        <h2 className="with-icon"><Icon name="adapters" />Routing</h2>
        <p className="muted">Which worker gets a request for this model</p>
      </div>
      {damaged && (
        <p className="alert warn" role="alert">
          <strong>The saved routing settings cannot be read.</strong> Every model uses Default until <code>routing.json</code> in
          the hub’s data directory is repaired or removed. Nothing can be saved here until then.
        </p>
      )}
      <fieldset className="mode-group" disabled={damaged || saving}>
        <legend className="sr-only">Mode</legend>
        <div className="modes">
          {MODES.map(o => (
            <label key={o.mode} className="mode">
              <input type="radio" name="routing-mode" value={o.mode} checked={mode === o.mode} onChange={() => edit({ mode: o.mode, order })} />
              <span><strong>{o.title}</strong>{o.about}</span>
            </label>
          ))}
        </div>
      </fieldset>
      {mode !== 'default' && (
        <fieldset disabled={damaged || saving}>
          <legend>Order of workers</legend>
          {order.length ? (
            <>
              <ol className="order">
                {order.map((name, i) => {
                  const state = workers.find(w => w.name === name)?.state
                  return (
                    <li key={name}>
                      <span className="place" aria-hidden="true">{i + 1}.</span>
                      <span className="who"><strong>{name}</strong>{state && state !== 'online' && <Badge state={state} />}</span>
                      <button type="button" className="btn ghost icon" aria-label={`Move ${name} up`} disabled={i === 0}
                        onClick={e => move(i, -1, e.currentTarget)}><Icon name="up" /></button>
                      <button type="button" className="btn ghost icon" aria-label={`Move ${name} down`} disabled={i === order.length - 1}
                        onClick={e => move(i, 1, e.currentTarget)}><Icon name="down" /></button>
                    </li>
                  )
                })}
              </ol>
              <p className="muted note">Workers that are away or do not have the model yet are skipped. New workers join at the end.</p>
            </>
          ) : (
            <p className="muted">No worker to put in order yet. Workers you assign later are used by name until you order them here.</p>
          )}
        </fieldset>
      )}
      {error && <p className="alert" role="alert">Not saved: {error}</p>}
      <div className="buttons">
        <button type="button" className="btn primary" disabled={!dirty || saving || damaged} onClick={() => void save()}>
          {saving ? 'Saving…' : 'Save'}
        </button>
        {dirty && !saving && (
          <button type="button" className="btn secondary" onClick={() => { edit(saved); setDraft(null) }}>Undo changes</button>
        )}
        <span className="muted" role="status">{saving ? '' : dirty ? 'Unsaved changes' : status === 'saved' ? 'Saved' : ''}</span>
      </div>
      <span className="sr-only" aria-live="polite">{moved}</span>
    </section>
  )
}
