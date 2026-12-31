import { useEffect, useState } from 'react'
import { Dialog } from './Dialog'

type Question = { title: string; text: string; action: string; danger?: boolean }

let show: ((q: Question & { answer: (yes: boolean) => void }) => void) | null = null

// ask opens a popup and resolves with whether the action was confirmed.
export const ask = (q: Question) => new Promise<boolean>(answer => (show ? show({ ...q, answer }) : answer(false)))

export function ConfirmHost() {
  const [q, setQ] = useState<(Question & { answer: (yes: boolean) => void }) | null>(null)
  useEffect(() => {
    show = setQ
    return () => { show = null }
  }, [])
  if (!q) return null
  const answer = (yes: boolean) => { setQ(null); q.answer(yes) }
  return (
    <Dialog label={q.title} onClose={() => answer(false)}>
      <div className="stack">
        <h3>{q.title}</h3>
        <p>{q.text}</p>
        <div className="buttons">
          <button type="button" autoFocus className="btn secondary" onClick={() => answer(false)}>Cancel</button>
          <button type="button" className={`btn ${q.danger ? 'danger' : 'primary'}`} onClick={() => answer(true)}>{q.action}</button>
        </div>
      </div>
    </Dialog>
  )
}
