import { useLayoutEffect, useRef, type ReactNode } from 'react'

// Open dialogs, the newest last: Escape only reaches the one on top.
const open: object[] = []

// Without onClose, Escape does nothing: used where closing would lose something.
export function Dialog({ label, onClose, children }: { label: string; onClose?: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  const close = useRef(onClose)
  close.current = onClose
  // A layout effect closes the dialog while it is still in the page: closed any
  // later, the browser does not give focus back to the button that opened it.
  useLayoutEffect(() => {
    const dialog = ref.current!
    const me = {}
    open.push(me)
    // Stopping the key itself: browsers close on a second Escape even when
    // the dialog's cancel event is refused.
    function escape(event: KeyboardEvent) {
      if (event.key !== 'Escape') return
      event.preventDefault()
      if (open[open.length - 1] === me) close.current?.()
    }
    document.addEventListener('keydown', escape)
    dialog.showModal()
    return () => {
      open.splice(open.indexOf(me), 1)
      document.removeEventListener('keydown', escape)
      dialog.close()
    }
  }, [])
  return (
    <dialog ref={ref} className="dialog" aria-label={label} onCancel={e => e.preventDefault()}>
      {children}
    </dialog>
  )
}
