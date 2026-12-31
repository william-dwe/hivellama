import type { Worker } from '../../shared/api/api'
import { gb } from '../../shared/lib/format'

// Memory and disk read the same way: the amount, what it is, its bar, and last
// what the device has. Without a limit there is no share to draw, so no bar.
type Props = { amount: string; what: string; bar?: { value: number; max: number; label: string; full?: boolean }; device: string }

function Share({ amount, what, bar, device }: Props) {
  return (
    <div className="share">
      <div>{amount}</div>
      <div className="muted">{what}</div>
      {bar
        ? <progress className={bar.full ? 'full' : ''} max={bar.max} value={bar.value} aria-label={bar.label} />
        : <div className="no-bar" aria-hidden="true" />}
      <div className="muted">{device}</div>
    </div>
  )
}

// The limit is the largest single model accepted. Workers do not report how
// much memory is in use, so nothing here may read as usage.
export function Memory({ w }: { w: Worker }) {
  const limit = w.limits?.max_memory_bytes
  const total = w.ram_bytes
  return (
    <Share amount={limit ? gb(limit) : limit === 0 ? 'No limit' : 'Not reported'} what="largest model accepted"
      bar={limit && total ? { value: limit, max: total, label: 'Largest model accepted, as a share of device memory' } : undefined}
      device={total ? `${gb(total)} total on device` : 'total not reported'} />
  )
}

export function Disk({ w }: { w: Worker }) {
  const limit = w.limits?.max_disk_bytes
  const used = w.installed?.reduce((sum, m) => sum + m.size, 0)
  const amount = used === undefined ? 'Not reported' : limit ? `${gb(used)} of ${gb(limit)}` : limit === 0 ? `${gb(used)}, no limit` : gb(used)
  return (
    <Share amount={amount} what="models downloaded"
      bar={limit && used !== undefined ? { value: used, max: limit, full: used > limit * 0.9, label: 'Models downloaded, as a share of the disk limit' } : undefined}
      device={w.free_disk_bytes === undefined ? 'free space not reported' : `${gb(w.free_disk_bytes)} free on device`} />
  )
}
