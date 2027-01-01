import { Secret } from '../../shared/ui/Secret'

export function Command({ text, label }: { text: string; label: string }) {
  return <div className="command" aria-live="polite"><Secret value={text} visible copyLabel={label} /></div>
}
