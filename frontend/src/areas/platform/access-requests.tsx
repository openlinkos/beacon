// Access requests: whoever lacks a role, a machine or a secret asks for it, an agent where it was refused and a
// person here, and whoever may give it gives it with one button. The list has those one asked, those of one's
// agents, and those one may give; a row opens the request in a dialog (/access-requests/:id), which says who asks for
// what and why. What is granted is given by the operation there is for it, so that its own checks come too: a recent
// sign-in for a role or an access rule, the password for the vault.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, refresh, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { href, navigate, setQuery, useFormLink, useQueryParam } from '../../lib/router'
import { roleName, useMe } from '../../lib/session'
import { Counts, DataTable, Dialog, EmptyState, Field, Modal, PageHeader, toast, Who, WhoLink } from '../../ui'
import type { Column, Tone } from '../../ui'
import { usePassword } from '../vault/shared'
import { DaysSelect, useAgentRole } from './agents-parts'
import { useSignInAgain } from './twofactor'

type State = 'open' | 'granted' | 'refused' | 'withdrawn' | 'expired'
export type AccessRequest = {
  id: string; kind: 'role' | 'access' | 'vault' | 'directory'; summary: string; asked_by: string; agent?: string; person?: string; current_role?: string
  reason: string; created: string; expires: string; state: State; answered_by?: string; answered_at?: string; note?: string
  own: boolean; may_grant: boolean; may_refuse: boolean
}
type Requests = { access_requests: AccessRequest[] }

const pathOf = (id: string) => '/access-requests/' + encodeURIComponent(id)
const stateWords: Record<State, { word: string; tone: string }> = {
  open: { word: msg('Pending'), tone: 'warning' }, granted: { word: msg('Granted'), tone: 'success' }, refused: { word: msg('Refused'), tone: 'neutral' },
  withdrawn: { word: msg('Withdrawn'), tone: 'neutral' }, expired: { word: msg('Expired'), tone: 'neutral' },
}

function StatePill({ state }: { state: State }) {
  const { t } = useI18n()
  return <span className={'pill-status ' + stateWords[state].tone}>{t(stateWords[state].word)}</span>
}

export function AccessRequestsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const requests = useResource<Requests>('/access-requests', { interval: 60_000 })
  const state = useQueryParam('state') ?? ''
  const [asking, toggleAsking, closeAsking] = useOpen()
  const asks = me.kind === 'person' && me.role !== 'owner' // an owner has all there is to ask for
  useFormLink('ask', toggleAsking, asks)
  const rows = requests.data?.access_requests
  const count = (key: State, icon: string, tone?: Tone) => ({ key, label: t(stateWords[key].word), icon, tone, count: rows?.filter(r => r.state === key).length })
  return (
    <div className="page-stack">
      <PageHeader title={t('Access requests')} actions={asks && (
        <button type="button" className="button primary" aria-expanded={!!asking} onClick={() => toggleAsking()}><Icon name="plus" size="xs" /><span>{t('Request access')}</span></button>
      )} />
      {!!rows?.length && <Counts label={t('State')} value={state} onChange={key => setQuery({ state: key || null })}
        items={[count('open', 'clock', 'warning'), count('granted', 'check'), count('refused', 'x')]} />}
      <AccessRequestTable requests={rows?.filter(r => !state || r.state === state)} loading={requests.loading} error={requests.error && errorText(requests.error)} urlState active={selected} />
      {selected && <AccessRequestDialog key={selected} id={selected} />}
      {asking && <AskDialog onClose={closeAsking} />}
    </div>
  )
}

export function AccessRequestTable({ requests, loading, error, urlState, active }: { requests?: AccessRequest[]; loading?: boolean; error?: string; urlState?: boolean; active?: string }) {
  const { t, format } = useI18n()
  const columns: Column<AccessRequest>[] = [
    { key: 'summary', header: t('Access'), primary: true, width: '32%' },
    ...(urlState ? [{ key: 'asked_by', header: t('Requested by'), render: r => <Who name={r.asked_by} /> } as Column<AccessRequest>] : []),
    { key: 'reason', header: t('Reason'), phone: false },
    { key: 'state', header: t('State'), width: '120px', value: r => t(stateWords[r.state].word), render: r => <StatePill state={r.state} /> },
    { key: 'created', header: t('Created'), width: '140px', value: r => r.created, render: r => <time dateTime={r.created} title={format.dateTime(r.created)}>{format.relative(r.created)}</time>, phone: false },
  ]
  return (
    <DataTable label={t('Access requests')} rows={requests} loading={loading} error={error} columns={columns} rowKey={r => r.id} urlState={urlState} search={!!urlState}
      searchPlaceholder={t('Search access requests')} pageSize={urlState ? undefined : 0} activeKey={active} onRowClick={r => navigate(href(pathOf(r.id)) + (urlState ? location.search : ''))}
      empty={<EmptyState icon="shield" title={t('No access requests')} />} />
  )
}

// useAccessRequests are the open requests of an agent, for the agent's page.
export function useAccessRequests(agent: string): AccessRequest[] {
  return useResource<Requests>('/access-requests', { query: { agent, state: 'open' }, interval: 60_000 }).data?.access_requests ?? []
}

// AccessRequestDialog is one request, with what whoever reads it may do with it.
function AccessRequestDialog({ id }: { id: string }) {
  const { t, format } = useI18n()
  const roleOf = useAgentRole()
  const path = pathOf(id)
  const request = useResource<AccessRequest>(path)
  const again = useSignInAgain('access-grant')
  const [unlock, password] = usePassword()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [refusing, toggleRefusing, closeRefusing] = useOpen()
  const r = request.data
  const close = () => navigate(href('/access-requests') + location.search)
  if (!r) {
    return (
      <Dialog title={t('Access request')} onClose={close}>
        {request.error && <EmptyState icon="search" title={errorText(request.error)} />}
      </Dialog>
    )
  }

  async function answer(act: () => Promise<AccessRequest | null>, said: string) {
    setBusy(true)
    setError('')
    try {
      const next = await again.run(act)
      if (!next) return // the password was not given
      request.setData(next)
      closeRefusing()
      toast(said)
      void refresh('/access-requests')
    } catch (err) {
      setError(again.problem(err))
      await request.reload()
    } finally {
      setBusy(false)
    }
  }
  const role = r.current_role && (r.agent ? roleOf(r.current_role) : roleName(t, r.current_role))
  const open = r.state === 'open'
  return (
    <Dialog title={t('Access request')} onClose={close} footer={open && (r.may_grant || r.may_refuse || r.own) && (
      <>
        {r.own && <button type="button" className="button" disabled={busy} onClick={() => void answer(() => api.post<AccessRequest>(path + '/withdraw'), t('Request withdrawn'))}>{t('Withdraw request')}</button>}
        {r.may_refuse && <button type="button" className="button" disabled={busy} aria-expanded={!!refusing} onClick={() => toggleRefusing()}>{t('Refuse request')}</button>}
        {r.may_grant && <button type="submit" form="access-grant" className="button primary" disabled={busy}>{t('Grant access')}</button>}
      </>
    )}>
      <dl className="facts">
        <div><dt>{t('Requested by')}</dt><dd><WhoLink name={r.asked_by} both /></dd></div>
        <div><dt>{t('Access')}</dt><dd><strong>{r.summary}</strong></dd></div>
        {role && <div><dt>{t('Current role')}</dt><dd>{role}</dd></div>}
        <div><dt>{t('Reason')}</dt><dd>{t('“{text}”', { text: r.reason })}</dd></div>
        {open ? <div><dt>{t('Answer by')}</dt><dd>{format.dateTime(r.expires)}</dd></div> : <div><dt>{t('Result')}</dt><dd><StatePill state={r.state} /></dd></div>}
        {r.answered_by && <div><dt>{t('Answered by')}</dt><dd><Who name={r.answered_by} /> · {format.dateTime(r.answered_at)}</dd></div>}
        {r.note && <div><dt>{t('Note')}</dt><dd>{r.note}</dd></div>}
      </dl>
      <form id="access-grant" className="admin-form" onSubmit={e => { e.preventDefault(); void answer(() => unlock(() => api.post<AccessRequest>(path + '/grant')), t('Granted')) }}>
        {open && r.may_refuse && !r.may_grant && <p className="callout callout-warning">{t('Someone with more access has to grant this.')}</p>}
        {error && !refusing && <p className="operation-error" role="alert">{error}</p>}
        {again.fields}
      </form>
      {password}
      {refusing && <Refuse busy={busy} error={error} onClose={closeRefusing} onRefuse={note => void answer(() => api.post<AccessRequest>(path + '/refuse', { note }), t('Request refused'))} />}
    </Dialog>
  )
}

function Refuse({ busy, error, onClose, onRefuse }: { busy: boolean; error: string; onClose: () => void; onRefuse: (note: string) => void }) {
  const { t } = useI18n()
  const [note, setNote] = useState('')
  return (
    <Modal open title={t('Refuse the request?')} onClose={onClose} footer={(
      <>
        <button type="button" className="button" disabled={busy} onClick={onClose}>{t('Cancel')}</button>
        <button type="submit" form="refuse-form" className="button danger" disabled={busy}>{t('Refuse request')}</button>
      </>
    )}>
      <form id="refuse-form" className="admin-form" onSubmit={e => { e.preventDefault(); onRefuse(note) }}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <Field label={t('Note')} htmlFor="refuse-note" help={t('Optional. Whoever asked reads it.')}>
          <input id="refuse-note" maxLength={500} value={note} onChange={e => setNote(e.target.value)} />
        </Field>
      </form>
    </Modal>
  )
}

// what a person asks for here; an agent asks over MCP or the API, for a secret too
const wants = [['role', msg('Role')], ['machines', msg('Machines')], ['clusters', msg('Clusters')], ['databases', msg('Databases')], ['all', msg('All machines, clusters and databases')]] as const
const roles = ['viewer', 'auditor', 'oncall', 'operator', 'owner']

function AskDialog({ onClose }: { onClose: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const others = roles.slice(roles.indexOf(me.role ?? 'viewer') + 1)
  const [what, setWhat] = useState<string>('role')
  const [role, setRole] = useState(others[0])
  const [names, setNames] = useState('')
  const [days, setDays] = useState(30)
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = what === 'role' ? { role } : { ...(what === 'all' ? { all: true } : { [what]: names.split(/[,\uFF0C\u3001\s]+/).filter(Boolean) }), days }
    try {
      const made = await api.post<AccessRequest>('/access-requests', { ...body, reason })
      toast(t('Request sent'))
      onClose()
      void refresh('/access-requests')
      navigate(href(pathOf(made.id)))
    } catch (err) {
      setError(errorText(err))
      setBusy(false)
    }
  }
  return (
    <Dialog title={t('Request access')} onClose={onClose} footer={(
      <button type="submit" form="access-ask" className="button primary" disabled={busy}>{t('Send request')}</button>
    )}>
      <form id="access-ask" className="admin-form" onSubmit={e => void submit(e)}>
        <Field label={t('Access')} htmlFor="ask-what">
          <select id="ask-what" value={what} onChange={e => setWhat(e.target.value)}>{wants.map(([key, word]) => <option key={key} value={key}>{t(word)}</option>)}</select>
        </Field>
        {what === 'role' && (
          <Field label={t('Role')} htmlFor="ask-role">
            <select id="ask-role" value={role} onChange={e => setRole(e.target.value)}>{others.map(r => <option key={r} value={r}>{roleName(t, r)}</option>)}</select>
          </Field>
        )}
        {what !== 'role' && what !== 'all' && (
          <Field label={t('Names')} htmlFor="ask-names" help={t('With commas between them')}>
            <input id="ask-names" className="mono" required spellCheck={false} autoComplete="off" value={names} onChange={e => setNames(e.target.value)} />
          </Field>
        )}
        {what !== 'role' && <Field label={t('For how long')} htmlFor="ask-days"><DaysSelect id="ask-days" value={days} endless onChange={setDays} /></Field>}
        <Field label={t('Reason')} htmlFor="ask-reason">
          <input id="ask-reason" required maxLength={500} value={reason} onChange={e => setReason(e.target.value)} />
        </Field>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Dialog>
  )
}
