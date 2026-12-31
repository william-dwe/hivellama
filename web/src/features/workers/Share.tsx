import type { Worker } from '../../shared/api/api'
import { gb } from '../../shared/lib/format'

// Memory and disk read the same way: the amount, what it is, its bar, and last
// what the device has. Without a limit there is no share to draw, so no bar.
// unavailable is the end part of the bar that the device cannot provide now; note
// says the same in words.
type Bar = { value: number; max: number; label: string; full?: boolean; unavailable?: number }
type Props = { amount: string; what: string; bar?: Bar; device: string; note?: string }

function Share({ amount, what, bar, device, note }: Props) {
  return (
    <div className="share">
      <div>{amount}</div>
      <div className="muted">{what}</div>
      {bar
        ? (
          <div className="bar">
            <progress className={bar.full ? 'full' : ''} max={bar.max} value={bar.value} aria-label={bar.label} />
            {!!bar.unavailable && <span className="unavailable" style={{ width: `${(bar.unavailable / bar.max) * 100}%` }} />}
          </div>
        )
        : <div className="no-bar" aria-hidden="true" />}
      <div className="muted">{device}</div>
      {note && <div className="note-line">{note}</div>}
    </div>
  )
}

function memoryNote(w: Worker) {
  const use = w.memory_use
  if (!use) return w.state === 'online' ? 'memory use not reported yet' : 'memory use not reported'
  const minutes = Math.floor(use.seconds / 60)
  const window = minutes >= 5 ? '5 min' : minutes ? `${minutes} min so far` : 'under 1 min so far'
  return `${Math.max(1, Math.round(use.average_percent))}% used on average (${window})${w.state === 'online' ? '' : ' when last reported'}`
}

// The bar is the largest single model accepted, not what is in use: that is
// only in the note.
export function Memory({ w }: { w: Worker }) {
  const limit = w.limits?.max_memory_bytes
  const total = w.ram_bytes
  return (
    <Share amount={limit ? gb(limit) : limit === 0 ? 'No limit' : 'Not reported'} what="largest model accepted"
      bar={limit && total ? { value: limit, max: total, label: 'Largest model accepted, as a share of device memory' } : undefined}
      device={total ? `${gb(total)} total on device` : 'total not reported'} note={memoryNote(w)} />
  )
}

// How much of what is left of the disk limit the device has no room for. Amounts
// that read the same are the same: "27.0 of 27.0 GB fits" would only confuse.
function shortfall(left: number, free: number | undefined) {
  return free === undefined || free >= left || gb(free) === gb(left) ? 0 : left - free
}

function shortfallNote(left: number, free: number, online: boolean) {
  const room = !free ? 'None' : free < 0.05e9 ? 'Less than 0.1 GB' : `Only ${gb(free)}`
  return `${room} of the remaining ${gb(left)} ${online ? 'fits on this device now' : 'fit when last reported'}`
}

// A partial download has already lowered the free space, but how much of it is
// on disk is not reported. So the shortfall cannot be told until it is done.
function downloadingNote(online: boolean) {
  return `Cannot tell how much more fits${online ? ' while a model is downloading' : ': a model was downloading when last reported'}`
}

export function Disk({ w }: { w: Worker }) {
  const limit = w.limits?.max_disk_bytes
  const used = w.installed?.reduce((sum, m) => sum + m.size, 0)
  const free = w.free_disk_unknown ? undefined : w.free_disk_bytes
  const left = limit && used !== undefined ? Math.max(0, limit - used) : 0
  const short = shortfall(left, free)
  const missing = w.downloading ? 0 : short
  const online = w.state === 'online'
  const amount = used === undefined ? 'Not reported' : limit ? `${gb(used)} of ${gb(limit)}` : limit === 0 ? `${gb(used)}, no limit` : gb(used)
  return (
    <Share amount={amount} what="models downloaded"
      bar={limit && used !== undefined ? { value: used, max: limit, full: used > limit * 0.9, unavailable: missing, label: 'Models downloaded, as a share of the disk limit' } : undefined}
      device={free === undefined ? 'free space not reported' : `${gb(free)} free on device`}
      note={!short || free === undefined ? undefined : w.downloading ? downloadingNote(online) : shortfallNote(left, free, online)} />
  )
}
