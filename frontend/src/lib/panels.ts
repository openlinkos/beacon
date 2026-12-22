// What a click opens, and the one rule for all of it. There are four answers, and each has its place:
//
//   An object with content of its own (a machine, a monitor, a person) opens its page, with the list's name
//   above it to go back (ui/Page.tsx's ObjectPage). The list waits under it as it was.
//   A few settings, and every form, are a dialog in the middle (ui/Modal.tsx's Dialog): a click beside it,
//   Escape and its close button all close it.
//   A record (a command, a line of a log) unfolds under its row, and the same click folds it (ui/DataTable.tsx).
//   A question about a list is asked in the list, with its filters.
//
//   Leaving a form with something typed and not saved asks first, and so does reloading or closing the page, which
//   would also end an open shell. Opening adds one step to the browser's history and closing takes it back
//   (lib/steps.ts), so that Back closes what is open and then leaves the page.
import { useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { move } from './motion'

export type Form = {
  dirty: () => boolean // something typed in it is not saved
  forget: () => void
}

let forms: Form[] = []
let question: (() => void) | null = null
const listeners = new Set<() => void>()
const changed = () => { for (const l of listeners) l() }
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }

// unsaved is whether something typed anywhere is not saved.
export const unsaved = () => forms.some(f => f.dirty())

export function addForm(f: Form): () => void {
  forms = [...forms, f]
  watchPage()
  return () => { forms = forms.filter(x => x !== f); watchPage() }
}

// useForm is for a form that is a page of its own, outside a dialog and an object's page, which watch theirs.
export function useForm(dirty: boolean) {
  const typed = useRef(dirty)
  typed.current = dirty
  useLayoutEffect(() => addForm({ dirty: () => typed.current, forget: () => { typed.current = false } }), [])
}

// addShell says that a shell is open; what it gives back says it ended.
let shells = 0
export function addShell(): () => void {
  let ended = false
  shells++
  watchPage()
  return () => { if (!ended) { ended = true; shells--; watchPage() } }
}

// The browser asks before the page is reloaded or closed, only while that would end or lose something.
const ask = (e: Event) => { if (shells > 0 || unsaved()) e.preventDefault() }
function watchPage() {
  if (shells > 0 || forms.length > 0) addEventListener('beforeunload', ask)
  else removeEventListener('beforeunload', ask)
}

// depart leaves the console for good, as signing out does: nothing is asked again.
export function depart(go: () => void) {
  forms = []
  shells = 0
  watchPage()
  go()
}

// leave runs go, which closes what is open or puts something else in its place; with unsaved changes it asks
// first. own is the form being left, when only that one is.
export function leave(go: () => void, own?: Form) {
  const left = own ? [own] : forms
  if (!left.some(f => f.dirty())) return go()
  question = () => { for (const f of left) f.forget(); go() }
  changed()
}

// useLeaving is the question leave asks: discard, or keep editing.
export function useLeaving(): [(() => void) | null, () => void] {
  return [useSyncExternalStore(subscribe, () => question), () => { question = null; changed() }]
}

type Step = 'open' | 'swap' | 'close'
let step: Step | undefined

// stepping is what the change being made does to what is open, for the browser's history (navigation.tsx).
export const stepping = () => step

// openRow opens a row's object, puts it in the last one's place or closes it, with its movement.
export function openRow(kind: Step, change: () => void) {
  leave(() => move(kind, () => {
    step = kind
    try { change() } finally { step = undefined }
  }))
}

// shut closes what is open, asking first when something typed in it is not saved.
export function shut(close: () => void) {
  openRow('close', close)
}

// useRows is openRow for a list of rows of its own (DataTable has it): pick(key, change) opens the row of
// this key, or closes it when it is the one open.
export function useRows(active: string | undefined) {
  return (key: string, open: () => void, close: () => void) =>
    openRow(key === active ? 'close' : active ? 'swap' : 'open', key === active ? close : open)
}

// useOpen is a form or a tool that a button opens: toggle() with a value opens it with that value (the object to
// edit, say), and the same button closes it.
export function useOpen<T = true>(): [T | null, (value?: T) => void, () => void] {
  const [open, setOpen] = useState<T | null>(null)
  const close = () => setOpen(null)
  const toggle = (value?: T) => {
    const next = value ?? (true as T)
    leave(() => setOpen(now => (now !== null && now === next ? null : next)))
  }
  return [open, toggle, close]
}
