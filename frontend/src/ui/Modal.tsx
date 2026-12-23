// A dialog in the middle of the screen: a Modal asks one thing (to confirm, a password, a name), a Dialog holds
// a form or a few settings, with a head and a foot. Both are the native <dialog>: the browser keeps focus
// inside, and focus returns to what opened it. A click beside it, Escape and the close button all close it; with
// something typed and not saved, a Dialog asks first. React passes a dialog's close and cancel on to the dialog
// it was opened from, and a file field's cancel too: each answers only its own.
import { createContext, useCallback, useContext, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Icon } from '../icons'
import { errorText } from '../lib/api'
import { useT } from '../lib/i18n'
import { addForm, leave, useLeaving } from '../lib/panels'
import { useBack } from '../navigation'

const firstField = ':is(.ws-modal-body, .dialog-body) :is(input:not([type=radio], [type=checkbox], [type=file], [type=range]), textarea):not(:disabled, [readonly])'

function useDialog(open: boolean) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    if (open && !el.open) {
      const from = document.activeElement
      el.showModal()
      // autoFocus comes too early: React gives it before the dialog is shown, when nothing in it can take it
      el.querySelector<HTMLElement>(firstField)?.focus()
      // the browser gives focus back when a dialog closes, not when React takes it out of the page
      return () => { if (from instanceof HTMLElement && from.isConnected && document.activeElement === document.body) from.focus({ preventScroll: true }) }
    } else if (!open && el.open) el.close()
  }, [open])
  return ref
}

// useUnsaved watches the forms in an element: what was typed in one is unsaved until it is sent, and again when
// the answer is an error. What another dialog over it asks is that one's.
export function useUnsaved<T extends HTMLElement>(root: { current: T | null }) {
  const typed = useRef(false)
  const sent = useRef(false)
  const [self] = useState(() => ({
    dirty: () => typed.current && !(sent.current && !root.current?.querySelector('[role=alert], [aria-invalid=true], [data-invalid=true]')),
    forget: () => { typed.current = false },
  }))
  useLayoutEffect(() => addForm(self), [self])
  const own = (at: Element) => root.current?.contains(at) && at.closest('dialog') === root.current.closest('dialog')
  return {
    self,
    watch: {
      onInput: (e: { target: EventTarget }) => { const at = e.target as HTMLInputElement; if (at.type !== 'search' && own(at) && at.closest('form:not([data-free])')) { typed.current = true; sent.current = false } },
      onSubmit: (e: { target: EventTarget }) => { if (own(e.target as Element)) sent.current = true },
      // (a form's own button sends only what the browser finds valid: onSubmit says so)
      onClickCapture: (e: { target: EventTarget }) => {
        const at = e.target as Element, button = at.closest<HTMLButtonElement>('.button.primary, .button.danger')
        if (own(at) && button && !(button.type === 'submit' && button.form)) sent.current = true
      },
    },
  }
}

// DialogHost is where the dialogs of a page with colours of its own, the terminals, are put: outside it,
// so that they keep the console's.
export const DialogHost = createContext<HTMLElement | null>(null)

export function Modal({ open, title, onClose, wide = false, once = false, footer, children }: {
  open: boolean
  title: string
  onClose: () => void
  wide?: boolean
  once?: boolean // it shows what is not shown again: only its footer closes it
  footer?: ReactNode // the actions, bottom right
  children: ReactNode
}) {
  const ref = useDialog(open)
  const host = useContext(DialogHost)
  const t = useT()
  const early = useEarly(open)
  const leaves = () => { if (!once) onClose() }
  useBack(open, leaves)
  if (!open) return null
  const dialog = (
    <dialog
      ref={ref}
      className={`ws-modal${wide ? ' ws-modal-wide' : ''}`}
      onKeyDown={e => { if (once && e.key === 'Escape') e.preventDefault() }} // a browser closes a dialog at a second Escape, whatever cancel answers
      aria-label={title}
      onClickCapture={e => { if (early(e.detail > 0 && (e.target === ref.current || !!(e.target as Element).closest('.ws-modal-foot')))) { e.preventDefault(); e.stopPropagation() } }}
      onClose={e => { if (e.target === ref.current) { if (once) ref.current?.showModal(); else onClose() } }}
      onCancel={e => { if (e.target === ref.current) { e.preventDefault(); leaves() } }}
      onClick={e => { if (e.target === ref.current) leaves() }}
    >
      <div className="ws-modal-head">
        <h2>{title}</h2>
        {!once && (
          <button type="button" className="icon-btn" onClick={onClose} aria-label={t('Close')}>
            <Icon name="x" size="sm" />
          </button>
        )}
      </div>
      <div className="ws-modal-body">{children}</div>
      {footer && <div className="ws-modal-foot">{footer}</div>}
    </dialog>
  )
  return host ? createPortal(dialog, host) : dialog
}

// useEarly tells the second click of a double click, which was meant for what stood here before: beside the
// dialog, or where its actions are now.
function useEarly(open: boolean) {
  const shown = useRef(0)
  useLayoutEffect(() => { if (open) shown.current = performance.now() }, [open])
  return (there: boolean) => there && performance.now() - shown.current < 450
}

// Dialog is a form, or an object that is only a few settings.
export function Dialog({ open = true, title, subtitle, actions, wide, tall, onClose, footer, children }: {
  open?: boolean
  title: ReactNode
  subtitle?: ReactNode
  actions?: ReactNode // beside the close button: the object's "…" menu, a status
  wide?: boolean // for a form in two columns, or a table
  tall?: boolean // as high as the window allows from the start, for a tool whose content changes
  onClose: () => void
  footer?: ReactNode // the actions, bottom right: Save last
  children: ReactNode
}) {
  const ref = useDialog(open)
  const host = useContext(DialogHost)
  const id = useId()
  const t = useT()
  const { self, watch } = useUnsaved(ref)
  const early = useEarly(open)
  useBack(open, () => leave(onClose, self))
  const pressed = useRef<EventTarget | null>(null) // a selection of text that ends beside the dialog closes nothing
  if (!open) return null
  const close = () => leave(onClose, self)
  const dialog = (
    <dialog
      ref={ref}
      className="dialog"
      data-wide={wide ? 'true' : undefined}
      data-tall={tall ? 'true' : undefined}
      aria-labelledby={id}
      {...watch}
      onClickCapture={e => {
        if (early(e.detail > 0 && (e.target === ref.current || !!(e.target as Element).closest('.dialog-foot')))) { e.preventDefault(); e.stopPropagation(); return }
        watch.onClickCapture(e)
      }}
      onPointerDown={e => { pressed.current = e.target }}
      onClose={e => { if (e.target === ref.current) onClose() }}
      onCancel={e => { if (e.target === ref.current) { e.preventDefault(); close() } }}
      onClick={e => { if (e.target === ref.current && pressed.current === ref.current) close() }}
    >
      <div className="dialog-panel">
        <header className="dialog-head">
          <div className="dialog-title">
            <h2 id={id}>{title}</h2>
            {subtitle && <p>{subtitle}</p>}
          </div>
          {actions && <div className="dialog-actions">{actions}</div>}
          <button type="button" className="icon-btn" onClick={close} aria-label={t('Close')} title={t('Close')}>
            <Icon name="x" size="sm" />
          </button>
        </header>
        <div className="dialog-body">{children}</div>
        {footer && <footer className="dialog-foot">{footer}</footer>}
      </div>
    </dialog>
  )
  return host ? createPortal(dialog, host) : dialog
}

// Leaving asks before what was typed in a form is lost.
export function Leaving() {
  const t = useT()
  const [go, done] = useLeaving()
  return (
    <Modal open={go !== null} title={t('Discard the changes?')} onClose={done}
      footer={<>
        <button type="button" className="button" onClick={done}>{t('Keep editing')}</button>
        <button type="button" className="button danger" onClick={() => { done(); go?.() }}>{t('Discard')}</button>
      </>}>
      <p className="confirm-consequence">{t('What you entered has not been saved.')}</p>
    </Modal>
  )
}

// Confirm asks before an action that cannot be undone or that others feel at once: it names the
// action, says what happens, and runs it only on the confirming button; an error stays in the dialog.
export type ConfirmRequest = {
  title: string
  consequence: string
  confirmLabel: string
  cancelLabel?: string // default Cancel; another word where that is what confirming does
  danger?: boolean // default true
  run: () => Promise<void> | void
}

export function useConfirm(): [(request: ConfirmRequest) => void, ReactNode] {
  const t = useT()
  const [request, setRequest] = useState<ConfirmRequest | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const close = () => { if (!busy) { setRequest(null); setError('') } }
  const dialog = (
    <Modal
      open={request !== null}
      title={request?.title ?? ''}
      onClose={close}
      footer={request && (
        <>
          <button type="button" className="button" onClick={close} disabled={busy}>{request.cancelLabel ?? t('Cancel')}</button>
          <button
            type="button"
            className={request.danger === false ? 'button primary' : 'button danger'}
            disabled={busy}
            onClick={async () => {
              setBusy(true)
              setError('')
              try {
                await request.run()
                setRequest(null)
              } catch (err) {
                setError(errorText(err))
              } finally {
                setBusy(false)
              }
            }}
          >
            {request.confirmLabel}
          </button>
        </>
      )}
    >
      {request && (
        <div className="confirm-body">
          <p className="confirm-consequence">{request.consequence}</p>
          {error && <p className="operation-error" role="alert">{error}</p>}
        </div>
      )}
    </Modal>
  )
  return [setRequest, dialog]
}

export type AskRequest = { title: string; label: string; value?: string; confirmLabel?: string }

// useAsk asks for one line of text in a dialog, where a page would otherwise use window.prompt (which
// the console's themes and languages do not reach): ask resolves with what was typed, trimmed, or
// null when the person cancels or leaves it as it was.
export function useAsk(): [(request: AskRequest) => Promise<string | null>, ReactNode] {
  const t = useT()
  const [request, setRequest] = useState<(AskRequest & { resolve: (v: string | null) => void }) | null>(null)
  const [text, setText] = useState('')
  const finish = (v: string | null) => {
    request?.resolve(v === null || v.trim() === '' || v.trim() === (request.value ?? '') ? null : v.trim())
    setRequest(null)
  }
  const ask = useCallback((r: AskRequest) => new Promise<string | null>(resolve => {
    setText(r.value ?? '')
    setRequest({ ...r, resolve })
  }), [])
  const dialog = (
    <Modal
      open={request !== null}
      title={request?.title ?? ''}
      onClose={() => finish(null)}
      footer={request && (
        <>
          <button type="button" className="button" onClick={() => finish(null)}>{t('Cancel')}</button>
          <button type="submit" form="ask-form" className="button primary" disabled={text.trim() === ''}>{request.confirmLabel ?? t('Save')}</button>
        </>
      )}
    >
      {request && (
        <form id="ask-form" className="ws-form" data-free onSubmit={e => { e.preventDefault(); finish(text) }}>
          <div className="form-field">
            <label htmlFor="ask-input">{request.label}</label>
            <input id="ask-input" value={text} autoFocus autoComplete="off" spellCheck={false} onChange={e => setText(e.target.value)} />
          </div>
        </form>
      )}
    </Modal>
  )
  return [ask, dialog]
}
