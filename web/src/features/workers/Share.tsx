import type { ReactNode } from 'react'
import type { Worker } from '../../shared/api/api'
import { gb } from '../../shared/lib/format'

// Memory and disk read the same way: the headline, its bar, and what the bar's
// parts amount to. about says all of it in words, on hover and to a screen reader.
type Props = { className?: string; head: ReactNode; bar?: ReactNode; about: string; children: ReactNode }

function Share({ className = '', head, bar, about, children }: Props) {
  return (
    <div className={`share ${className}`} title={about}>
      <div className="share-head">{head}</div>
      {bar && <div className="bar-box" aria-hidden="true">{bar}</div>}
      <div className="muted">{children}</div>
      <span className="sr-only">{about}</span>
    </div>
  )
}

// "24 GB" rather than "24.0 GB".
const size = (bytes: number) => gb(bytes).replace('.0 GB', ' GB')

const percent = (part: number) => `${Math.min(100, Math.max(0, part))}%`

const Part = ({ kind, of }: { kind: string; of: number }) => of > 0 ? <i className={`${kind}-part`} style={{ width: percent(of) }} /> : null

// One key for both columns.
export function Legend() {
  return (
    <div className="legend muted">
      <span><i className="models-part" />models</span>
      <span><i className="other-part" />other apps</span>
      <span><i className="free-part" />free</span>
      <span><i className="no-room-part" />no room on the device</span>
      <span><i className="mark inline" />largest model it accepts</span>
    </div>
  )
}

export function Memory({ w }: { w: Worker }) {
  const limit = w.limits?.max_memory_bytes
  const total = w.ram_bytes
  const use = w.memory_use
  const online = w.state === 'online'
  const accepts = limit ? `models up to ${size(limit)}` : limit === 0 ? 'no model size limit' : 'model limit not reported'

  const used = use ? Math.min(100, use.average_percent) : 0
  const models = use?.models_percent === undefined ? undefined : Math.min(used, Math.max(0, use.models_percent))
  const shown = `${Math.max(1, Math.round(used))}%`
  // The two amounts add up to the one in use, also once rounded.
  const inUse = Math.round((used / 100) * total / 1e8)
  const inModels = models === undefined ? 0 : Math.min(inUse, Math.round((models / 100) * total / 1e8))
  const parts = !use ? `memory use not reported${online ? ' yet' : ''}`
    : !total ? 'total not reported'
    : models === undefined ? `${size(inUse * 1e8)}, models and other apps together`
    : `${size(inModels * 1e8)} models · ${size((inUse - inModels) * 1e8)} other apps`

  const minutes = Math.floor((use?.seconds ?? 0) / 60)
  const window = minutes >= 5 ? '5 min' : minutes ? `${minutes} min so far` : 'under 1 min so far'
  const about = [
    use ? `${shown} ${total ? `of ${size(total)} ` : ''}in use, ${parts}, average of ${window}` : parts,
    limit ? `largest model it accepts: ${size(limit)}` : accepts,
    online ? '' : 'as last reported',
  ].filter(Boolean).join('. ')

  return (
    <Share className="memory" about={about}
      head={
        <>
          <span>
            {use
              ? <><b>{shown}</b> <span className="muted">{total ? `of ${size(total)} in use` : 'in use'}</span></>
              : <span className="muted">{total ? `${size(total)} memory` : 'total not reported'}</span>}
          </span>
          <span className="muted">{!!limit && <><i className="mark inline" aria-hidden="true" /> </>}{accepts}</span>
        </>
      }
      bar={total ? (
        <>
          {/* Not split, it is neither of the legend's colours; not reported, it must not read as free. */}
          <div className={use ? 'sbar' : 'sbar unknown'}>
            <Part kind={models === undefined ? 'unsplit' : 'models'} of={models ?? used} />
            {models !== undefined && <Part kind="other" of={used - models} />}
          </div>
          {!!limit && <i className="mark" style={{ left: percent((limit / total) * 100) }} />}
        </>
      ) : undefined}>
      {parts}
    </Share>
  )
}

// How much of what is left of the disk limit the device has no room for. Amounts
// that read the same are the same: "27 of 27 GB fits" would only confuse.
function shortfall(left: number, free: number) {
  return free >= left || size(free) === size(left) ? 0 : left - free
}

// What the headline cannot hold: why the room is smaller than the limit leaves,
// or why it cannot be told.
function diskAbout(w: Worker, left: number | undefined, free: number | undefined) {
  const online = w.state === 'online'
  // A partial download has already lowered the free space, but how much of it is
  // on disk is not reported.
  if (w.downloading) {
    return `Cannot tell how much more fits${online ? ' while a model is downloading' : ': a model was downloading when last reported'}`
  }
  if (free === undefined) return 'Free space not reported'
  const onDevice = `${size(free)} free on device`
  if (left === undefined || !shortfall(left, free)) return online ? onDevice : `${onDevice} when last reported`
  const room = !free ? 'None' : free < 0.05e9 ? 'Less than 0.1 GB' : `Only ${size(free)}`
  return `${room} of the remaining ${size(left)} ${online ? 'fits on this device now' : 'fit when last reported'}`
}

export function Disk({ w }: { w: Worker }) {
  const limit = w.limits?.max_disk_bytes
  const used = w.installed?.reduce((sum, m) => sum + m.size, 0)
  if (used === undefined) return <span className="muted">not reported</span>
  const free = w.free_disk_unknown ? undefined : w.free_disk_bytes
  const left = limit ? Math.max(0, limit - used) : undefined
  // With neither a limit nor the free space there is nothing to go by.
  const room = left === undefined ? free : free === undefined ? left : Math.min(left, free)
  const downloading = w.downloading
  const short = left === undefined || free === undefined || downloading ? 0 : shortfall(left, free)

  const headline = downloading || room === undefined
    ? <span className="muted">{downloading ? 'downloading, room not known' : 'room not known'}</span>
    : <><b>{free === undefined ? 'Up to ' : ''}{size(room)}</b> <span className="muted">free for models</span></>
  const amount = limit ? `${size(used).replace(' GB', '')} of ${size(limit)} used` : `${size(used)} used, no limit`
  const about = `${amount}. ${diskAbout(w, left, free)}`

  return (
    <Share about={about} head={<span>{headline}</span>}
      bar={limit ? (
        <div className="sbar">
          <Part kind={used > limit * 0.9 ? 'full' : 'models'} of={(used / limit) * 100} />
          <Part kind="free" of={((limit - used - short) / limit) * 100} />
          <Part kind="no-room" of={(short / limit) * 100} />
        </div>
      ) : undefined}>
      {amount}
    </Share>
  )
}
