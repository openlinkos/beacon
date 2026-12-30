// An input request: a call that an agent prepared and that waits for values it should not see. It
// opens in a dialog that says who asks, why, and what becomes of the value in one sentence (use), with the
// addresses it goes to as they are now, and warns when an agent chose one, when the way there is not encrypted and when
// its name can pass for another; the call itself, with the places the server read from its body, is in the details. The
// agent's own words, the reason and the hints, stand in quotation marks. What is typed is sent with the version of the target that was shown,
// so that it goes there or nowhere, and is kept nowhere here; what the call does not take is corrected and sent again.
import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { api, ApiError, errorText, refresh, say, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { href, navigate } from '../../lib/router'
import { useCalled, useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, Fold, Modal, Mono, SecretInput, toast, Who, WhoLink } from '../../ui'
import { channelFieldWord, providerWords, typeWords } from '../monitoring/shared'
import type { MonitorType } from '../monitoring/shared'

type Fact = { label: string; value?: string; new?: string }
type Target = {
  kind: 'cluster' | 'database' | 'machine' | 'channel' | 'settings' | 'monitor' | 'item' | 'vault' | 'agent'
  name: string; type?: string; facts?: Fact[]; changed_by?: string; changed_at?: string; agent_changed?: { by: string; at: string }; asker_reads?: boolean; insecure?: boolean; gone?: boolean; version: string
}
type Use = { text: string; facts?: Fact[]; given?: boolean; unencrypted?: boolean; lookalike?: boolean }
type Asked = { name: string; label: string; hint?: string; secret?: boolean; multiline?: boolean; places?: string[] }
type InputRequest = {
  id: string; state: 'open' | 'done' | 'declined' | 'expired'; asker: string; agent?: string; method: string; path: string; summary?: string
  body?: unknown; use?: Use; target?: Target; inputs: Asked[]; reason: string; created: string; expires: string
  answered_by?: string; answered_at?: string; note?: string; status?: number; code?: string; error?: string; error_input?: string; tries_left?: number
}

// visible is a text with what does not show, or turns the line round, written out, and plain is that of a text as
// JSON writes it: what the person checks must be what is sent.
const plain = (text: string) => visible(JSON.stringify(text))
const visible = (text: string) => text.replace(/[\p{C}\p{Zl}\p{Zp}\p{DI}\u2800]/gu, c => '\\u{' + (c.codePointAt(0) ?? 0).toString(16) + '}')

const kindWords: Record<Target['kind'], string> = {
  cluster: msg('Cluster'), database: msg('Database'), machine: msg('Machine'), channel: msg('Notification channel'), settings: msg('Settings'),
  monitor: msg('Monitor'), item: msg('Item'), vault: msg('Vault'), agent: msg('Agent'),
}
const sectionWords: Record<string, string> = {
  '': msg('All settings'), general: msg('General'), security: msg('Security'), ssh: msg('SSH access'), storage: msg('Storage'), probe: msg('Probe locations'),
  vault: msg('Vault'), email: msg('Email'), alerting: msg('Notification rules'),
}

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
  const called = useCalled()
  const me = useMe()
  const path = '/inputs/' + encodeURIComponent(id)
  const request = useResource<InputRequest>(path)
  const [values, setValues] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const [wrong, setWrong] = useState('') // the input the error is about, when it can be told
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
    setWrong('')
    try {
      const next = await send()
      request.setData(next)
      if (next.state === 'open' && next.error) { // none of it was taken: what was typed stays, to be corrected
        setError(say(next.error))
        setWrong(next.error_input ?? '')
        return
      }
      setValues({})
      closeDeclining()
      if (next.state !== 'done' || (!next.error && !next.code)) toast(said)
      void refresh('/inputs')
    } catch (err) {
      setError(errorText(err))
      if (err instanceof ApiError && (err.code === 'input.changed' || err.code === 'input.no_target')) await request.reload()
    } finally {
      setBusy(false)
    }
  }
  const target = r.target
  const warnings: string[] = []
  if (target?.gone) warnings.push(t('What this request changes is not there any more.'))
  else {
    if (target?.agent_changed) warnings.push(t('{agent} changed this {time}, so check where the value goes.', { agent: called(target.agent_changed.by, true), time: format.relative(target.agent_changed.at) }))
    if (r.use?.given) warnings.push(t('The agent gave this address, so check it first.'))
    else if (r.use?.facts?.some(f => f.new !== undefined)) warnings.push(t('The agent changes what is marked, so check it first.'))
    if (r.use?.lookalike) warnings.push(t('The address uses letters that can look like others, so check it.'))
    if (r.use?.unencrypted) warnings.push(t('The connection is not encrypted, so others may read the value on the way.'))
    if (target?.insecure) warnings.push(t("The server's certificate is not checked, so the value may reach another server."))
  }
  const submit = (e: FormEvent) => { e.preventDefault(); void answered(() => api.post<InputRequest>(path + '/fill', { values, target: target?.version }), t('Values submitted')) }

  return (
    <Dialog title={t('Input request')} onClose={close} footer={open && (
      <>
        <button type="button" className="button" disabled={busy} aria-expanded={!!declining} onClick={() => toggleDeclining()}>{t('Decline request')}</button>
        <button type="submit" form="input-form" className="button primary" disabled={busy || target?.gone}>{t('Submit values')}</button>
      </>
    )}>
      <dl className="facts">
        <div><dt>{t('Asked by')}</dt><dd><WhoLink name={r.asker} both /></dd></div>
        <div><dt>{t('Reason')}</dt><dd>{t('“{text}”', { text: r.reason })}</dd></div>
        {r.use ? <div><dt>{t('Once filled in')}</dt><dd>{r.use.text}</dd></div> : r.summary && <div><dt>{t('Request')}</dt><dd>{r.summary}</dd></div>}
        {r.use?.facts?.map((f, i) => <FactRow key={i} fact={f} target={target} />)}
        {r.state === 'open' && <div><dt>{t('Open until')}</dt><dd>{format.dateTime(r.expires)}</dd></div>}
        {r.state !== 'open' && <div><dt>{t('Result')}</dt><dd><Outcome r={r} /></dd></div>}
        {r.answered_by && <div><dt>{t('Answered by')}</dt><dd><Who name={r.answered_by} /> · {format.dateTime(r.answered_at)}</dd></div>}
        {r.note && <div><dt>{t('Note')}</dt><dd>{r.note}</dd></div>}
      </dl>
      {open && (
        <form id="input-form" className="admin-form" autoComplete="off" onSubmit={submit}>
          {warnings.map(w => <p key={w} className="callout callout-warning" role="alert">{w}</p>)}
          {target?.asker_reads && <p className="callout callout-warning">{t('{asker} can read the value where it is kept.', { asker: r.asker })}</p>}
          {error && !wrong && !declining && <p className="operation-error" role="alert">{error}</p>}
          {r.inputs.map(f => {
            const field = 'input-' + f.name, value = values[f.name] ?? ''
            const set = (v: string) => setValues(old => ({ ...old, [f.name]: v }))
            return (
              <Field key={f.name} label={f.label} htmlFor={field} error={wrong === f.name ? error : undefined} help={f.hint || !f.secret ? <>{f.hint && <div>{t('“{text}”', { text: f.hint })}</div>}{!f.secret && <div>{t('Not kept secret')}</div>}</> : undefined}>
                {f.multiline ? <textarea id={field} className="mono" rows={5} required spellCheck={false} autoComplete="off" value={value} onChange={e => set(e.target.value)} />
                  : f.secret ? <SecretInput id={field} required value={value} onChange={set} />
                    : <input id={field} required spellCheck={false} autoComplete="off" value={value} onChange={e => set(e.target.value)} />}
              </Field>
            )
          })}
          {!!r.code && !!r.tries_left && <p className="field-help">{t('Attempts left: {count}', { count: r.tries_left })}</p>}
          {!target?.asker_reads && r.inputs.every(f => f.secret) && <p className="field-help">{t('The agent is not shown what you type.')}</p>}
        </form>
      )}
      <Fold title={t('Details')}>
        <dl className="facts">
          <div><dt>{t('Request')}</dt><dd>{r.use && r.summary && <div>{r.summary}</div>}<Mono>{r.method + ' ' + r.path}</Mono></dd></div>
          {target && <TargetFacts target={target} />}
          {r.inputs.some(f => f.places?.length) && <div><dt>{t('Goes to')}</dt><dd>{r.inputs.map(f => <div key={f.name}>{f.label} <code>{f.places?.join(', ')}</code></div>)}</dd></div>}
          {r.body !== undefined && <div><dt>{t('Body')}</dt><dd><pre className="mono-block" tabIndex={0}>{written(r.body, label)}</pre></dd></div>}
        </dl>
      </Fold>
      {declining && <Decline busy={busy} error={error} onClose={closeDeclining} onDecline={note => void answered(() => api.post<InputRequest>(path + '/decline', { note }), t('Request declined'))} />}
    </Dialog>
  )
}

// FactRow is one thing of what the request changes: what it is, and what the call makes it.
function FactRow({ fact: f, target }: { fact: Fact; target?: Target }) {
  const { t } = useI18n()
  return (
    <div>
      <dt>{target?.kind === 'channel' ? t(channelFieldWord(target.type ?? '', f.label)) : f.label}</dt>
      <dd>{f.value !== undefined && visible(f.value)}{f.new !== undefined && <>{f.value && ' → '}<mark>{visible(f.new)}</mark></>}</dd>
    </div>
  )
}

// TargetFacts are what the request changes as it is now, each with what the call makes it.
function TargetFacts({ target }: { target: Target }) {
  const { t, format } = useI18n()
  const type = target.type && t(target.kind === 'monitor' ? typeWords[target.type as MonitorType] ?? target.type : providerWords[target.type] ?? target.type)
  return (
    <>
      <div><dt>{t(kindWords[target.kind])}</dt><dd><strong>{target.kind === 'settings' ? t(sectionWords[target.name] ?? target.name) : target.name}</strong>{type && ' · ' + type}</dd></div>
      {target.facts?.map((f, i) => <FactRow key={i} fact={f} target={target} />)}
      {target.changed_at && <div><dt>{t('Last changed')}</dt><dd>{target.changed_by && <><Who name={target.changed_by} /> · </>}{format.dateTime(target.changed_at)}</dd></div>}
    </>
  )
}

function Outcome({ r }: { r: InputRequest }) {
  const { t } = useI18n()
  if (r.state === 'declined') return <span className="pill-status">{t('Declined')}</span>
  if (r.state === 'expired') return <span className="pill-status">{t('Expired')}</span>
  if (r.error || r.code || (r.status ?? 0) >= 400) { // what it said is told once, when the values were given
    const why = r.error ? say(r.error) : r.code && errorText(new ApiError(r.status ?? 0, r.code, ''))
    return <><span className="pill-status danger">{t('Failed')}</span>{why && <div>{why}</div>}</>
  }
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

// useInputs are the open requests of an agent that ask the person, for the agent's page.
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
