// The clipboard API only exists on https; the hub is plain http in the tailnet.
export async function copy(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    const box = document.createElement('textarea')
    box.value = text
    // An open dialog makes the rest of the page inert, where nothing can be selected.
    const parent = document.querySelector('dialog[open]') ?? document.body
    parent.append(box)
    box.select()
    const done = document.execCommand('copy')
    box.remove()
    return done
  }
}
