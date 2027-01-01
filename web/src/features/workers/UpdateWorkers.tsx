import type { Worker } from '../../shared/api/api'
import { Command } from '../../shared/ui/Command'

// A worker that starts out draining has sent only its name and address.
export const hasReported = (w: Worker) => w.state !== 'never_seen' && !!(w.ollama_version || w.ram_bytes)

// What `git checkout` needs for the hub's version: its tag, or the commit some way
// after one. Nothing for a build that names neither.
function source(hub: string) {
  const tagged = /^\d+\.\d+\.\d+(-\d+-g[0-9a-f]+)?$/.test(hub)
  return tagged ? `v${hub}` : /^dev-([0-9a-f]{7,})$/.exec(hub)?.[1]
}

const list = (names: string[]) => new Intl.ListFormat('en').format(names)

// How to bring workers to the hub's version; nothing while all have it.
export function UpdateWorkers({ hub, workers }: { hub: string; workers: Worker[] }) {
  const reported = workers.filter(hasReported)
  const differ = reported.filter(w => w.version && w.version !== hub).map(w => w.name)
  const unknown = reported.filter(w => !w.version).map(w => w.name)
  if (!differ.length && !unknown.length) return null
  const commit = source(hub)
  return (
    <div className="update">
      <h3>Update workers</h3>
      {differ.length > 0 && (
        <p>
          {list(differ)} {differ.length === 1 ? 'runs' : 'run'} another version of Hivellama than this hub, which
          has {hub}.
        </p>
      )}
      {unknown.length > 0 && (
        <p>
          {list(unknown)} {unknown.length === 1 ? 'does' : 'do'} not say which version of Hivellama{' '}
          {unknown.length === 1 ? 'it runs' : 'they run'}. Versions before 1.3.0 don't.
        </p>
      )}
      <p className="muted">
        They keep working, but may lack something new. To give one the hub's version, run this on that device, in
        the <code>hivellama</code> folder:
      </p>
      <ul className="steps">
        <li>
          On a Mac, press Ctrl+C in the worker's terminal first:
          <Command text="rm bin/hive-worker && ./hive worker up" label="Copy the update command for a Mac" />
          <p className="muted">
            If it uses your own Ollama, put <code>OLLAMA_MODELS=~/.ollama/models</code> before <code>./hive</code> at
            each start, with the folder where that Ollama keeps its models; this is the usual one. It is not
            remembered. Without it, the worker may not be able to check the free space, and a download can fill the
            disk.
          </p>
        </li>
        <li>
          On Linux{commit ? '' : ', for the newest version'}:
          <Command text={`${commit ? `git fetch --tags && git checkout ${commit}` : 'git checkout main && git pull'} && ./hive worker up`}
            label="Copy the update command for Linux" />
          <p className="muted">
            If you started it with <code>HIVE_GPU=1</code>, put that before <code>./hive</code> again, or it runs
            without the GPU. The same goes for <code>HIVE_OLLAMA_MEM</code> and <code>HIVE_PARALLEL</code>: none of
            them is remembered.
          </p>
        </li>
      </ul>
    </div>
  )
}
