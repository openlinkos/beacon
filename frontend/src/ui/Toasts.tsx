// Toasts confirm what just happened ("Copied", "Group saved") or say what failed, in a polite live
// region at the bottom right; they go by themselves after a few seconds, errors after longer. toast()
// may be called from anywhere; the shell renders <Toasts /> once.
//
// A modal <dialog> (Modal, Drawer, the palette) sits in the browser's top layer and makes the rest of
// the page inert, so toasts shown beside it would be hidden behind its backdrop, and could be neither
// read by a screen reader nor dismissed. While one is open, the toasts are drawn inside the topmost.
import { useEffect, useState, useSyncExternalStore } from 'react'
import { createPortal } from 'react-dom'
import { Icon } from '../icons'
import { useT } from '../lib/i18n'

type ToastTone = 'success' | 'danger' | 'info'
type Toast = { id: number; text: string; tone: ToastTone }

let toasts: Toast[] = []
let nextID = 1
const listeners = new Set<() => void>()

function emit() {
  listeners.forEach(l => l())
}

function dismissToast(id: number) {
  toasts = toasts.filter(t => t.id !== id)
  emit()
}

// toast shows text (already translated) for a few seconds.
export function toast(text: string, tone: ToastTone = 'success') {
  const id = nextID++
  toasts = [...toasts.slice(-3), { id, text, tone }]
  emit()
  window.setTimeout(() => dismissToast(id), tone === 'danger' ? 8000 : 4000)
}

// topDialog is the modal dialog open on top, the last in the document when dialogs open inside others.
function topDialog(): HTMLDialogElement | null {
  const open = Array.from(document.querySelectorAll<HTMLDialogElement>('dialog[open]')).filter(d => d.matches(':modal'))
  return open[open.length - 1] ?? null
}

// useTopDialog follows which modal dialog is open on top, if any, or else what fills the screen (the
// terminal), where toasts must be to be seen.
function useTopDialog(): Element | null {
  const [dialog, setDialog] = useState<Element | null>(null)
  useEffect(() => {
    const update = () => setDialog(topDialog() ?? document.fullscreenElement)
    const observer = new MutationObserver(update)
    observer.observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['open'] })
    document.addEventListener('fullscreenchange', update)
    update()
    return () => { observer.disconnect(); document.removeEventListener('fullscreenchange', update) }
  }, [])
  return dialog
}

export function Toasts() {
  const t = useT()
  const list = useSyncExternalStore(
    l => { listeners.add(l); return () => { listeners.delete(l) } },
    () => toasts,
  )
  const dialog = useTopDialog()
  const region = (
    <div className="toasts" role="status" aria-live="polite">
      {list.map(item => (
        <div key={item.id} className="toast" data-tone={item.tone}>
          <Icon name={item.tone === 'danger' ? 'circle-alert' : item.tone === 'info' ? 'info' : 'check-circle'} size="sm" />
          <span>{item.text}</span>
          <button type="button" className="icon-btn" aria-label={t('Dismiss')} onClick={() => dismissToast(item.id)}>
            <Icon name="x" size="xs" />
          </button>
        </div>
      ))}
    </div>
  )
  return dialog ? createPortal(region, dialog) : region
}

// copyText copies text, says so in a toast, and for a secret clears the clipboard after 30 seconds
// where the browser lets the page read it back (it clears only what it copied).
export async function copyText(text: string, done: string, secret = false) {
  await navigator.clipboard.writeText(text)
  toast(done)
  if (secret) {
    window.setTimeout(async () => {
      try {
        if ((await navigator.clipboard.readText()) === text) await navigator.clipboard.writeText('')
      } catch {
        // The browser keeps the clipboard to itself; nothing more to do.
      }
    }, 30_000)
  }
}
