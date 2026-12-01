// Modal and Drawer are native <dialog>s opened modally: the browser keeps focus inside, Esc closes
// them, and focus returns to what opened them. A Modal asks one thing in the middle of the screen (the
// confirm dialog is one); a Drawer slides in from the right to show or edit one object beside the page
// it belongs to, full width on a phone.
import { useCallback, useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Icon } from '../icons'
import { useT } from '../lib/i18n'

function useDialog(open: boolean) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    if (open && !el.open) el.showModal()
    else if (!open && el.open) el.close()
  }, [open])
  return ref
}

export function Modal({ open, title, onClose, wide = false, footer, children }: {
  open: boolean
  title: string
  onClose: () => void
  wide?: boolean
  footer?: ReactNode // the actions, bottom right
  children: ReactNode
}) {
  const ref = useDialog(open)
  const t = useT()
  if (!open) return null
  return (
    <dialog
      ref={ref}
      className={`ws-modal${wide ? ' ws-modal-wide' : ''}`}
      aria-label={title}
      onClose={onClose}
      onCancel={e => { e.preventDefault(); onClose() }}
      onClick={e => { if (e.target === ref.current) onClose() }}
    >
      <div className="ws-modal-head">
        <h2>{title}</h2>
        <button type="button" className="icon-btn" onClick={onClose} aria-label={t('Close')}>
          <Icon name="x" size="sm" />
        </button>
      </div>
      <div className="ws-modal-body">{children}</div>
      {footer && <div className="ws-modal-foot">{footer}</div>}
    </dialog>
  )
}

export function Drawer({ open, title, subtitle, actions, onClose, footer, wide = false, children }: {
  open: boolean
  title: ReactNode
  subtitle?: ReactNode
  actions?: ReactNode // beside the close button: the object's "…" menu, a status
  onClose: () => void
  footer?: ReactNode // the actions, bottom right: Save last
  wide?: boolean
  children: ReactNode
}) {
  const ref = useDialog(open)
  const t = useT()
  if (!open) return null
  return (
    <dialog
      ref={ref}
      className={`drawer${wide ? ' drawer-wide' : ''}`}
      aria-labelledby="drawer-title"
      onClose={onClose}
      onCancel={e => { e.preventDefault(); onClose() }}
      onClick={e => { if (e.target === ref.current) onClose() }}
    >
      <div className="drawer-panel">
        <header className="drawer-head">
          <div className="drawer-title">
            <h2 id="drawer-title">{title}</h2>
            {subtitle && <p>{subtitle}</p>}
          </div>
          {actions && <div className="drawer-actions">{actions}</div>}
          <button type="button" className="icon-btn" onClick={onClose} aria-label={t('Close')}>
            <Icon name="x" size="sm" />
          </button>
        </header>
        <div className="drawer-body">{children}</div>
        {footer && <footer className="drawer-foot">{footer}</footer>}
      </div>
    </dialog>
  )
}

// Confirm asks before an action that cannot be undone or that others feel at once: it names the
// action, says what happens, and runs it only on the confirming button; an error stays in the dialog.
export type ConfirmRequest = {
  title: string
  consequence: string
  confirmLabel: string
  danger?: boolean // default true
  run: () => Promise<void> | void
}

export function useConfirm(cancelLabel?: string): [(request: ConfirmRequest) => void, ReactNode] {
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
          <button type="button" className="button" onClick={close} disabled={busy}>{cancelLabel ?? t('Cancel')}</button>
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
                setError(err instanceof Error ? err.message : String(err))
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
        <form id="ask-form" className="ws-form" onSubmit={e => { e.preventDefault(); finish(text) }}>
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
