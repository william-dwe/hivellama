import { Icon } from '../../shared/ui/icons'
import { Command } from '../../shared/ui/Command'

const CLONE = 'git clone https://github.com/william-dwe/hivellama && cd hivellama'

// The steps follow what ./hive asks: scripts/setup.sh and scripts/join_hive.sh.
export function StartOnDevice() {
  return (
    <section className="card">
      <div className="card-head"><h2 className="with-icon"><Icon name="device" />Start inviting your device to the hive!</h2></div>
      <p className="muted">In a terminal on the device you want to add:</p>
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
