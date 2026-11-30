// Toasts confirm what just happened ("Copied", "Group saved") or say what failed, in a polite live
// region at the bottom right; they go by themselves after a few seconds, errors after longer. toast()
// may be called from anywhere; the shell renders <Toasts /> once.
import { useSyncExternalStore } from 'react'
import { Icon } from '../icons'
import { useT } from '../lib/i18n'

export type ToastTone = 'success' | 'danger' | 'info'
type Toast = { id: number; text: string; tone: ToastTone }

let toasts: Toast[] = []
let nextID = 1
const listeners = new Set<() => void>()

function emit() {
  listeners.forEach(l => l())
}

export function dismissToast(id: number) {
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

export function Toasts() {
  const t = useT()
  const list = useSyncExternalStore(
    l => { listeners.add(l); return () => { listeners.delete(l) } },
    () => toasts,
  )
  return (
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
