import { Icon } from '../../shared/ui/icons'
import { Secret } from '../../shared/ui/Secret'

const CLONE = 'git clone https://github.com/william-dwe/hivellama && cd hivellama'

// The steps follow what ./hive asks: scripts/setup.sh and scripts/join_hive.sh.
export function StartOnDevice() {
  return (
    <section className="card">
      <div className="card-head"><h2 className="with-icon"><Icon name="key" />Or start on the device</h2></div>
      <p className="muted">No need to add the worker here first. In a terminal on that device:</p>
      <ol className="steps">
        <li>
          Clone the repository, if this is the first time:
          <Command text={CLONE} label="Copy the clone command" />
        </li>
        <li>
          Inside the <code>hivellama</code> folder, start the guided setup:
          <Command text="./hive" label="Copy the setup command" />
        </li>
        <li>Choose <strong>Worker</strong> and enter the hub URL <code>{location.origin}</code></li>
        <li>Answer the questions about its name and how much to share.</li>
        <li>At the key prompt, press Enter, then <a href="#/approve">approve the code it shows</a>.</li>
      </ol>
    </section>
  )
}

function Command({ text, label }: { text: string; label: string }) {
  return <div className="command" aria-live="polite"><Secret value={text} visible copyLabel={label} /></div>
}
