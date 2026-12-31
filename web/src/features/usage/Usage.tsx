import { useState } from 'react'
import type { Usage as Data, UsageTotal } from '../../shared/api/api'
import { count, speed } from '../../shared/lib/format'

type Props = { usage: Data; days: number; onDays: (days: number) => void }

const sum = (totals: UsageTotal[], pick: (t: UsageTotal) => number) => totals.reduce((n, t) => n + pick(t), 0)
const tokens = (totals: UsageTotal[]) => sum(totals, t => t.prompt_tokens + t.completion_tokens)

// The hub counts by UTC day.
const lastDays = (n: number) =>
  Array.from({ length: n }, (_, i) => new Date(Date.now() - (n - 1 - i) * 86_400_000).toISOString().slice(0, 10))

export function Usage({ usage, days, onDays }: Props) {
  const { totals, recent } = usage
  const tiles = [
    ['Requests', count(sum(totals, t => t.requests))],
    ['Errors', count(sum(totals, t => t.errors))],
    ['Input tokens', count(sum(totals, t => t.prompt_tokens))],
    ['Output tokens', count(sum(totals, t => t.completion_tokens))],
    ['Speed', speed(totals)],
  ]
  return (
    <>
      <div className="segmented" role="group" aria-label="Period">
        {[1, 7, 30].map(n => (
          <button key={n} type="button" aria-pressed={n === days} onClick={() => onDays(n)}>
            {n === 1 ? 'Today' : `${n} days`}
          </button>
        ))}
      </div>
      <div className="tiles">
        {tiles.map(([label, value]) => (
          <div key={label} className="card tile"><span className="muted">{label}</span><strong>{value}</strong></div>
        ))}
      </div>
      {days > 1 && <Daily totals={totals} days={lastDays(days)} />}
      <Breakdown title="By model" field="model" totals={totals} />
      <Breakdown title="By worker" field="worker" totals={totals} />
      <Breakdown title="By key" field="key" totals={totals} />
      <section className="card">
        <div className="card-head"><h2>Recent requests</h2></div>
        <div className="table-wrap">
          <table>
            <thead><tr><th>Time</th><th>Model</th><th>Worker</th><th>Key</th><th>Status</th><th>Took</th><th>Tokens in / out</th></tr></thead>
            <tbody>
              {recent.map((r, i) => (
                <tr key={`${r.time}-${i}`}>
                  <td>{new Date(r.time).toLocaleString()}</td>
                  <td>{r.model}</td>
                  <td>{r.worker || '—'}</td>
                  <td>{r.key}</td>
                  <td><span className={`badge ${r.status < 400 ? 'good' : 'bad'}`}>{r.status}</span></td>
                  <td>{(r.duration_ms / 1000).toFixed(1)} s</td>
                  <td>{r.prompt_tokens || r.completion_tokens ? `${count(r.prompt_tokens)} / ${count(r.completion_tokens)}` : '—'}</td>
                </tr>
              ))}
              {!recent.length && <tr><td colSpan={7} className="empty">No requests yet.</td></tr>}
            </tbody>
          </table>
        </div>
      </section>
    </>
  )
}

const W = 720
const H = 180
const BASE = H - 20

function Daily({ totals, days }: { totals: UsageTotal[]; days: string[] }) {
  const [over, setOver] = useState<number | null>(null)
  const values = days.map(d => sum(totals.filter(t => t.day === d), t => t.requests))
  const max = Math.max(1, ...values)
  const step = W / days.length
  const width = Math.min(step - 2, 40)
  const shown = over ?? days.length - 1
  return (
    <section className="card">
      <div className="card-head">
        <h2>Requests per day</h2>
        <span className="muted">{days[shown]}: <strong>{count(values[shown])}</strong></span>
      </div>
      <svg className="chart" viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Requests per day, highest ${max}`}
        onMouseLeave={() => setOver(null)}>
        <line x1="0" x2={W} y1={BASE} y2={BASE} className="axis" />
        {values.map((v, i) => {
          const h = v ? Math.max(3, (v / max) * (BASE - 8)) : 0
          const x = i * step + (step - width) / 2
          const r = Math.min(4, h, width / 2)
          return (
            <g key={days[i]} onMouseEnter={() => setOver(i)} onClick={() => setOver(i)}>
              <rect x={i * step} y="0" width={step} height={BASE} fill="transparent" />
              <path className={i === shown ? 'bar on' : 'bar'}
                d={`M${x} ${BASE}v${-(h - r)}q0 ${-r} ${r} ${-r}h${width - 2 * r}q${r} 0 ${r} ${r}v${h - r}z`} />
              <title>{`${days[i]}: ${v} requests`}</title>
            </g>
          )
        })}
        <text x="0" y={H - 4}>{days[0]}</text>
        <text x={W} y={H - 4} textAnchor="end">{days[days.length - 1]}</text>
      </svg>
    </section>
  )
}

function Breakdown({ title, field, totals }: { title: string; field: 'model' | 'worker' | 'key'; totals: UsageTotal[] }) {
  const groups = [...new Set(totals.map(t => t[field]))]
    .map(name => ({ name, rows: totals.filter(t => t[field] === name) }))
    .sort((a, b) => sum(b.rows, t => t.requests) - sum(a.rows, t => t.requests))
  return (
    <section className="card">
      <div className="card-head"><h2>{title}</h2></div>
      <div className="table-wrap">
        <table>
          <thead><tr><th>Name</th><th>Requests</th><th>Errors</th><th>Tokens</th><th>Speed</th></tr></thead>
          <tbody>
            {groups.map(g => (
              <tr key={g.name}>
                <td><strong>{g.name || 'none answered'}</strong></td>
                <td>{count(sum(g.rows, t => t.requests))}</td>
                <td>{count(sum(g.rows, t => t.errors))}</td>
                <td>{count(tokens(g.rows))}</td>
                <td>{speed(g.rows)}</td>
              </tr>
            ))}
            {!groups.length && <tr><td colSpan={5} className="empty">Nothing in this period.</td></tr>}
          </tbody>
        </table>
      </div>
    </section>
  )
}
