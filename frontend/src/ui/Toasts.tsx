// Toasts confirm what just happened ("Copied", "Group saved") or say what failed, in a polite live
// region at the bottom right; they go by themselves after a few seconds, errors after longer. toast()
// may be called from anywhere; the shell renders <Toasts /> once.
//
// A modal <dialog> (Modal, Dialog, the palette) sits in the browser's top layer and makes the rest of
// the page inert, so toasts shown beside it would be hidden behind its backdrop, and could be neither
// read by a screen reader nor dismissed. While one is open, the toasts are drawn inside the topmost.
import { useEffect, useState, useSyncExternalStore } from 'react'
import { createPortal } from 'react-dom'
import { Icon } from '../icons'
import { msg, useT } from '../lib/i18n'

type ToastTone = 'success' | 'danger' | 'info'
type Toast = { id: number; text: string; tone: ToastTone; plain?: boolean } // plain: still to be translated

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

// toast shows text (already translated) for a few seconds: a failure and a longer text for twice as long.
export function toast(text: string, tone: ToastTone = 'success', plain = false) {
  const id = nextID++
  toasts = [...toasts.slice(-3), { id, text, tone, plain }]
  emit()
  window.setTimeout(() => dismissToast(id), tone === 'danger' || text.length > 40 ? 8000 : 4000)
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
          <span>{item.plain ? t(item.text) : item.text}</span>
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
// where the browser lets the page read it back (it clears only what it copied). Over plain HTTP a page
// has no clipboard of its own: the old way copies then, and what cannot be copied is said, never passed
// over, since a token or a link may be shown only once.
export async function copyText(text: string, done: string, secret = false) {
  let own = false
  try {
    await navigator.clipboard.writeText(text)
    own = true
  } catch {
    if (!copySelected(text)) {
      toast(msg('Could not copy. Select the text and copy it.'), 'danger', true)
      return
    }
  }
  if (!secret || own) toast(done)
  else toast(msg('Copied'), 'success', true) // nothing can clear it later
  if (secret && own) {
    window.setTimeout(async () => {
      try {
        if ((await navigator.clipboard.readText()) === text) await navigator.clipboard.writeText('')
      } catch {
        // The browser keeps the clipboard to itself; nothing more to do.
      }
    }, 30_000)
  }
}

// copySelected copies text by selecting it in a field nobody sees, inside the dialog on top, outside of
// which nothing can be selected.
function copySelected(text: string): boolean {
  const from = document.activeElement
  const field = document.createElement('textarea')
  field.value = text
  field.readOnly = true
  field.setAttribute('aria-hidden', 'true')
  Object.assign(field.style, { position: 'fixed', top: '0', left: '0', width: '1px', height: '1px', opacity: '0' })
  ;(topDialog() ?? document.body).append(field)
  field.select()
  let copied = false
  try {
    copied = document.execCommand('copy')
  } catch {
    // refused: said by the caller
  }
  field.remove()
  if (from instanceof HTMLElement) from.focus({ preventScroll: true })
  return copied
}
