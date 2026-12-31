import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { call, type Adapters as Config, type Combo, type Model } from '../../shared/api/api'
import { ask } from '../../shared/ui/confirm'
import { Dialog } from '../../shared/ui/Dialog'
import { Icon } from '../../shared/ui/icons'

type Props = { models: Model[]; error: string; run: (action: () => Promise<void>) => Promise<boolean> }

export function Adapters({ models, error, run }: Props) {
  const [config, setConfig] = useState<Config | null>(null)
  const [editing, setEditing] = useState<{ old: string; combo: Combo } | null>(null)
  const chat = models.filter(m => m.type === 'chat')

  const load = useCallback(() => run(async () => setConfig(await call<Config>('GET', '/adapters'))), [run])
  useEffect(() => void load(), [load])

  async function save(next: Config) {
    // Models removed since are dropped, or the whole save would be refused.
    const known = (list: string[]) => list.filter(name => chat.some(m => m.name === name))
    const clean = {
      combos: next.combos.map(c => ({ ...c, models: known(c.models) })).filter(c => c.models.length),
      vision: { ...next.vision, models: known(next.vision.models) },
    }
    // Shown at once; read back afterwards, which also undoes a refused change.
    const before = config
    setConfig(clean)
    const worked = await run(() => call('PUT', '/adapters', clean))
    if (worked) await load()
    else setConfig(before)
    return worked
  }

  if (!config) return null
  const { combos, vision } = config
  const sees = (name: string) => chat.find(m => m.name === name)?.details?.capabilities?.includes('vision')

  async function saveCombo(event: FormEvent) {
    event.preventDefault()
    if (!editing || !config) return
    const { old, combo } = editing
    const others = combos.filter(c => c.name !== old)
    if (await save({ vision, combos: [...others, { ...combo, name: combo.name.trim() }] })) setEditing(null)
  }

  return (
    <>
      <section className="card">
        <div className="card-head">
          <div>
            <h2 className="with-icon"><Icon name="adapters" />Combos</h2>
            <p className="muted">One model name that stands for several. Use the name like any model.</p>
          </div>
          <button type="button" className="btn primary" disabled={!chat.length}
            onClick={() => setEditing({ old: '', combo: { name: '', models: [], strategy: 'fallback' } })}>
            <Icon name="plus" />Create combo
          </button>
        </div>
        {combos.map(c => (
          <div key={c.name} className="key-row">
            <div>
              <strong>{c.name}</strong>
              <div className="muted">{c.strategy === 'fallback' ? 'falls back in order' : 'takes turns'}</div>
            </div>
            <div className="chips grow">
              {c.models.map((m, i) => <span key={m} className="chip">{i + 1}. {m}</span>)}
            </div>
            <div className="buttons">
              <button type="button" className="btn secondary small" onClick={() => setEditing({ old: c.name, combo: c })}>
                <Icon name="edit" />Edit
              </button>
              <button type="button" className="btn danger small"
                onClick={async () => {
                  const yes = await ask({ title: `Delete ${c.name}?`, text: 'Apps that use this combo name stop working.', action: 'Delete', danger: true })
                  if (yes) await save({ vision, combos: combos.filter(o => o.name !== c.name) })
                }}>
                <Icon name="trash" />Delete
              </button>
            </div>
          </div>
        ))}
        {!combos.length && <p className="empty">No combos yet.</p>}
      </section>

      <section className="card">
        <div className="card-head">
          <div>
            <h2 className="with-icon"><Icon name="eye" />Vision adapter</h2>
            <p className="muted">A request with images goes to these models when the one asked for cannot read them.</p>
          </div>
          <label className="switch">
            <input type="checkbox" role="switch" checked={vision.enabled}
              onChange={e => void save({ combos, vision: { ...vision, enabled: e.target.checked } })} />
            {vision.enabled ? 'On' : 'Off'}
          </label>
        </div>
        <Ordered options={chat.map(m => m.name)} chosen={vision.models} label={name => (sees(name) ? '· reads images' : '')}
          onChange={list => void save({ combos, vision: { ...vision, models: list } })} />
        {vision.enabled && !vision.models.length && <p className="alert warn">Choose a model, or the adapter does nothing.</p>}
      </section>

      {editing && (
        <Dialog label={editing.old ? `Edit ${editing.old}` : 'Create combo'} onClose={() => setEditing(null)}>
          <form className="stack" onSubmit={saveCombo}>
            <h3>{editing.old ? `Edit ${editing.old}` : 'Create combo'}</h3>
            {error && <p className="alert" role="alert">{error}</p>}
            <label className="field">Name
              <input autoFocus required maxLength={200} placeholder="my-combo" value={editing.combo.name}
                onChange={e => setEditing({ ...editing, combo: { ...editing.combo, name: e.target.value } })} />
            </label>
            <label className="field">Strategy
              <select value={editing.combo.strategy}
                onChange={e => setEditing({ ...editing, combo: { ...editing.combo, strategy: e.target.value as Combo['strategy'] } })}>
                <option value="fallback">Fallback: try in order</option>
                <option value="round_robin">Round robin: take turns</option>
              </select>
            </label>
            <fieldset>
              <legend>Models</legend>
              <Ordered options={chat.map(m => m.name)} chosen={editing.combo.models}
                onChange={list => setEditing({ ...editing, combo: { ...editing.combo, models: list } })} />
            </fieldset>
            <div className="buttons">
              <button type="button" className="btn secondary" onClick={() => setEditing(null)}>Cancel</button>
              <button className="btn primary" disabled={!editing.combo.models.length}>Save</button>
            </div>
          </form>
        </Dialog>
      )}
    </>
  )
}

// Ordered picks models and says which comes first.
function Ordered({ options, chosen, onChange, label }: {
  options: string[]
  chosen: string[]
  onChange: (list: string[]) => void
  label?: (name: string) => string
}) {
  const move = (i: number, by: number) => {
    const list = [...chosen]
    ;[list[i], list[i + by]] = [list[i + by], list[i]]
    onChange(list)
  }
  const rest = options.filter(o => !chosen.includes(o))
  return (
    <div className="ordered">
      {chosen.map((name, i) => (
        <div key={name} className="line">
          <label className="check grow">
            <input type="checkbox" checked onChange={() => onChange(chosen.filter(c => c !== name))} />
            {i + 1}. {name} <span className="muted">{label?.(name)}</span>
          </label>
          <button type="button" className="btn ghost icon" aria-label={`Move ${name} up`} disabled={i === 0} onClick={() => move(i, -1)}>
            <Icon name="up" />
          </button>
          <button type="button" className="btn ghost icon" aria-label={`Move ${name} down`} disabled={i === chosen.length - 1} onClick={() => move(i, 1)}>
            <Icon name="down" />
          </button>
        </div>
      ))}
      {rest.map(name => (
        <label key={name} className="check">
          <input type="checkbox" checked={false} onChange={() => onChange([...chosen, name])} />
          {name} <span className="muted">{label?.(name)}</span>
        </label>
      ))}
      {!options.length && <p className="muted">Add a chat model first.</p>}
    </div>
  )
}
