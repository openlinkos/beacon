// An input request: a call that an agent prepared and that waits for values it should not see. It
// opens in a dialog that says who asks, why and what the call is, with the places each value goes to as the
// server read them from the body, since the agent chose them and may be able to read there. What is typed is
// sent once and kept nowhere, here or there.
import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { api, errorText, refresh, say, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { href, Link, navigate } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, Modal, Mono, SecretInput, toast, Who } from '../../ui'

type Asked = { name: string; label: string; hint?: string; secret?: boolean; multiline?: boolean; places?: string[] }
type InputRequest = {
  id: string; state: 'open' | 'done' | 'declined' | 'expired'; asker: string; agent?: string; method: string; path: string; summary?: string
  body?: unknown; inputs: Asked[]; reason: string; created: string; expires: string
  answered_by?: string; answered_at?: string; note?: string; status?: number; error?: string
}

// plain is a text of the body as JSON writes it, with what does not show, or turns the line round, written out:
// what the person checks must be what is sent.
const plain = (text: string) => JSON.stringify(text).replace(/[\p{C}\p{Zl}\p{Zp}\p{DI}\u2800]/gu, c => '\\u{' + (c.codePointAt(0) ?? 0).toString(16) + '}')

const blankOf = (v: unknown) => (v && typeof v === 'object' && '$input' in v ? String(v.$input) : undefined)

// written is a body as indented JSON, each value that is to be filled in marked with its label.
function written(v: unknown, label: (name: string) => string, indent = ''): ReactNode[] {
  const name = blankOf(v)
  if (name !== undefined) return [<mark key={indent + name}>{label(name)}</mark>]
  if (typeof v === 'string') return [plain(v)]
  if (!v || typeof v !== 'object') return [JSON.stringify(v)]
  const list = Array.isArray(v)
  const items: [string, unknown][] = list ? v.map(x => ['', x]) : Object.entries(v).map(([k, x]) => [plain(k) + ': ', x])
  if (!items.length) return [list ? '[]' : '{}']
  const next = indent + '  '
  return [
    list ? '[' : '{',
    ...items.map(([key, x], i) => <span key={i}>{'\n' + next + key}{written(x, label, next)}{i < items.length - 1 ? ',' : ''}</span>),
    '\n' + indent + (list ? ']' : '}'),
  ]
}

// InputDialog is one request: the form while it is open, then what became of it.
export function InputDialog({ id }: { id: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const path = '/inputs/' + encodeURIComponent(id)
  const request = useResource<InputRequest>(path)
  const [values, setValues] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [declining, toggleDeclining, closeDeclining] = useOpen()
  const r = request.data
  const close = () => navigate(href(r?.agent ? '/agents/' + encodeURIComponent(r.agent) : '/agents'))

  if (!r) { // the dialog opens with nothing to type in, so that the page starts at who asks and not at the first field
    return (
      <Dialog title={t('Input request')} onClose={close}>
        {request.error && <EmptyState icon="search" title={errorText(request.error)} />}
      </Dialog>
    )
  }
  const open = r.state === 'open' && me.kind === 'person'
  const label = (name: string) => r.inputs.find(f => f.name === name)?.label ?? name

  async function answered(send: () => Promise<InputRequest>, said: string) {
    setBusy(true)
    setError('')
    try {
      const next = await send()
      setValues({})
      closeDeclining()
      request.setData(next)
      if (!next.error) toast(said)
      void refresh('/inputs')
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const submit = (e: FormEvent) => { e.preventDefault(); void answered(() => api.post<InputRequest>(path + '/fill', { values }), t('Values submitted')) }

  return (
    <Dialog title={t('Input request')} onClose={close} footer={open && (
      <>
        <button type="button" className="button" disabled={busy} aria-expanded={!!declining} onClick={() => toggleDeclining()}>{t('Decline request')}</button>
        <button type="submit" form="input-form" className="button primary" disabled={busy}>{t('Submit values')}</button>
      </>
    )}>
      <dl className="facts">
        <div><dt>{t('Asked by')}</dt><dd>{r.agent ? <Link href={href('/agents/' + encodeURIComponent(r.agent))}><Who name={r.asker} /></Link> : <Who name={r.asker} />}</dd></div>
        <div><dt>{t('Reason')}</dt><dd>{r.reason}</dd></div>
        <div><dt>{t('Request')}</dt><dd>{r.summary && <div>{r.summary}</div>}<Mono>{r.method + ' ' + r.path}</Mono></dd></div>
        {r.body !== undefined && <div><dt>{t('Body')}</dt><dd><pre className="mono-block" tabIndex={0}>{written(r.body, label)}</pre></dd></div>}
        {r.state === 'open' && <div><dt>{t('Open until')}</dt><dd>{format.dateTime(r.expires)}</dd></div>}
        {r.state !== 'open' && <div><dt>{t('Result')}</dt><dd><Outcome r={r} /></dd></div>}
        {r.answered_by && <div><dt>{t('Answered by')}</dt><dd><Who name={r.answered_by} /> · {format.dateTime(r.answered_at)}</dd></div>}
        {r.note && <div><dt>{t('Note')}</dt><dd>{r.note}</dd></div>}
      </dl>
      {open && (
        <form id="input-form" className="admin-form" autoComplete="off" onSubmit={submit}>
          <p className="callout callout-warning">{t('The agent may be able to read what this request stores, so check where each value goes.')}</p>
          {error && !declining && <p className="operation-error" role="alert">{error}</p>}
          {r.inputs.map(f => {
            const field = 'input-' + f.name, value = values[f.name] ?? ''
            const set = (v: string) => setValues(old => ({ ...old, [f.name]: v }))
            return (
              <Field key={f.name} label={f.label} htmlFor={field} help={<>{f.hint && <>{f.hint}<br /></>}{t('Goes to')} <code>{f.places?.join(', ')}</code></>}>
                {f.multiline ? <textarea id={field} className="mono" rows={5} required spellCheck={false} autoComplete="off" value={value} onChange={e => set(e.target.value)} />
                  : f.secret ? <SecretInput id={field} required value={value} onChange={set} />
                    : <input id={field} required spellCheck={false} autoComplete="off" value={value} onChange={e => set(e.target.value)} />}
              </Field>
            )
          })}
        </form>
      )}
      {declining && <Decline busy={busy} error={error} onClose={closeDeclining} onDecline={note => void answered(() => api.post<InputRequest>(path + '/decline', { note }), t('Request declined'))} />}
    </Dialog>
  )
}

function Outcome({ r }: { r: InputRequest }) {
  const { t } = useI18n()
  if (r.state === 'declined') return <span className="pill-status">{t('Declined')}</span>
  if (r.state === 'expired') return <span className="pill-status">{t('Expired')}</span>
  if (r.error || (r.status ?? 0) >= 400) return <><span className="pill-status danger">{t('Failed')}</span>{r.error && <div>{say(r.error)}</div>}</>
  return <span className="pill-status success">{t('Done')}</span>
}

function Decline({ busy, error, onClose, onDecline }: { busy: boolean; error: string; onClose: () => void; onDecline: (note: string) => void }) {
  const { t } = useI18n()
  const [note, setNote] = useState('')
  return (
    <Modal open title={t('Decline the request?')} onClose={onClose} footer={(
      <>
        <button type="button" className="button" disabled={busy} onClick={onClose}>{t('Cancel')}</button>
        <button type="submit" form="decline-form" className="button danger" disabled={busy}>{t('Decline request')}</button>
      </>
    )}>
      <form id="decline-form" className="admin-form" onSubmit={e => { e.preventDefault(); onDecline(note) }}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Note')} htmlFor="decline-note" help={t('Optional. The agent reads it.')}>
          <input id="decline-note" maxLength={500} value={note} onChange={e => setNote(e.target.value)} />
        </Field>
      </form>
    </Modal>
  )
}

// useInputs are the open requests of an agent that the person may fill in, for the agent's page.
export function useInputs(agent: string): InputRequest[] {
  return useResource<{ inputs: InputRequest[] }>('/inputs', { query: { agent }, interval: 60_000 }).data?.inputs ?? []
}

export function InputTable({ inputs }: { inputs: InputRequest[] }) {
  const { t, format } = useI18n()
  return (
    <DataTable label={t('Input requests')} rows={inputs} search={false} pageSize={0} rowKey={r => r.id}
      onRowClick={r => navigate(href('/inputs/' + encodeURIComponent(r.id)))}
      columns={[
        { key: 'reason', header: t('Reason'), primary: true },
        { key: 'inputs', header: t('Values'), value: r => r.inputs.map(f => f.label).join(t(', ')), phone: false },
        { key: 'created', header: t('Created'), width: '150px', render: r => format.relative(r.created), phone: false },
        { key: 'expires', header: t('Open until'), width: '180px', render: r => format.dateTime(r.expires) },
      ]}
    />
  )
}
