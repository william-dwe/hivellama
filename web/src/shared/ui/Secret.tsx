import { useState } from 'react'
import { copy } from '../lib/clipboard'
import { Icon } from './icons'

export function Secret({ value, visible = false, copyLabel = 'Copy' }: { value: string; visible?: boolean; copyLabel?: string }) {
  const [shown, setShown] = useState(visible)
  const [note, setNote] = useState('')
  return (
    <div className="secret">
      <code>{shown ? value : `${value.slice(0, 9)}${'•'.repeat(12)}${value.slice(-4)}`}</code>
      {!visible && (
        <button type="button" className="btn ghost icon" aria-label={shown ? 'Hide' : 'Show'} title={shown ? 'Hide' : 'Show'}
          onClick={() => setShown(!shown)}><Icon name="eye" /></button>
      )}
      <button type="button" className="btn ghost icon" aria-label={copyLabel} title={copyLabel}
        onClick={async () => {
          const done = await copy(value)
          if (!done) setShown(true)
          setNote(done ? 'copied' : 'select and copy it by hand')
          setTimeout(() => setNote(''), 2500)
        }}>
        <Icon name="copy" />
      </button>
      {note && <span className="muted">{note}</span>}
    </div>
  )
}
