// Tokens: those the caller may see (GET /tokens), agents', machines' and standalone ones, with what each may do
// and when it expires; a row opens the token in a dialog (/tokens/:name). A new one is an agent's, made in a
// dialog that then shows its secret once; machines' are made with beacon enroll and beacon token on the host.
// How long an agent's lasts is edited in a dialog too. Revoke where the API says the caller may (revocable); an owner turns a legacy token into an agent's
// (POST /tokens/{name}/claim).
import { accessOf, machineAccessText, scopesText, scopeText } from '../../lib/words'
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { bothNames } from '../../lib/people'
import { href, Link, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Few, Field, Menu, Mono, PageHeader, Tag, toast, useConfirm, Who } from '../../ui'
import type { Column } from '../../ui'
import { EditToken, NewToken } from './agents-connect'
import { MachinesCell, NamedMark } from './parts'
import { useSignInAgain } from './twofactor'

type Token = {
  name: string; kind: 'agent' | 'machine' | 'standalone'; agent?: string; owner?: string; subject?: string; scopes: string[]; legacy?: boolean
  machine_summary?: string; machine_access?: string; everything?: boolean; machines?: string[]; created_by?: string; created: string; expires?: string; lifetime: string; renewed?: string
  expired: boolean; current: boolean; revocable: boolean
}
type Person = { username: string; display_name: string; role: string }

// The kinds of token, each with its mark.
const marks: Record<string, string> = { agent: 'bot', machine: 'server', standalone: 'key-round' }

export function TokensPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const admin = useCan('accounts:write')
  const kind = useQueryParam('kind')
  const tokens = useResource<{ tokens: Token[] }>('/tokens', { interval: 60_000 })
  const me = useMe()
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const agents = useResource<{ agents: { name: string; display_name?: string }[] }>(me.kind === 'person' ? '/agents' : null)
  const [making, toggleMaking, closeMaking] = useOpen()
  const [confirm, confirmDialog] = useConfirm()
  const [claiming, toggleClaiming, closeClaiming] = useOpen<string>() // the token's name
  const [editing, toggleEditing, closeEditing] = useOpen<string>() // the token's name
  const kinds: Record<string, string> = { agent: t('Agent'), machine: t('Machine'), standalone: t('Standalone') }
  const rows = (tokens.data?.tokens ?? []).filter(tk => !kind || tk.kind === kind)
  const open = tokens.data?.tokens.find(tk => tk.name === selected)
  const claimed = tokens.data?.tokens.find(tk => tk.name === claiming)
  const edited = tokens.data?.tokens.find(tk => tk.name === editing)
  const close = () => navigate(href('/tokens') + location.search)

  function revoke(tk: Token) {
    confirm({
      title: t('Revoke {name}?', { name: tk.name }),
      consequence: t('Requests with it are refused from now on and what it has open on machines closes.'),
      confirmLabel: t('Revoke token'),
      run: async () => {
        await api.del('/tokens/' + encodeURIComponent(tk.name))
        toast(t('{name} revoked', { name: tk.name }))
        if (tk.name === selected) close()
        await tokens.reload()
      },
    })
  }

  const whose = (tk: Token) => tk.agent ? called(`${tk.owner} / ${tk.agent}`)
    : tk.subject ? t('Writes as {subject}', { subject: tk.subject }) : tk.created_by ? t('Made by {name}', { name: called(tk.created_by) }) : ''
  const ofAgent = <span className="muted-text">{t('What its agent may')}</span>
  const menu = (tk: Token) => {
    const items = []
    if (tk.agent && !tk.expired && me.kind === 'person') items.push({ label: t('Edit'), icon: 'edit', onSelect: () => toggleEditing(tk.name) })
    if (tk.revocable) items.push({ label: t('Revoke'), icon: 'trash', danger: true, onSelect: () => revoke(tk) })
    if (tk.legacy && admin) items.push({ label: t('Convert to agent'), icon: 'bot', onSelect: () => toggleClaiming(tk.name) })
    if (tk.agent) items.push({ label: t('Open the agent'), icon: 'bot', onSelect: () => navigate(href('/agents/' + encodeURIComponent(tk.agent ?? ''))) })
    return items.length ? <Menu label={t('Actions for {name}', { name: tk.name })} items={items} /> : null
  }

  const columns: Column<Token>[] = [
    {
      key: 'name', header: t('Token'), primary: true,
      render: tk => <NamedMark icon={marks[tk.kind] ?? 'key-round'} name={<span className="mono-text">{tk.name}</span>} sub={whose(tk)} />,
    },
    { key: 'kind', header: t('Kind'), width: '110px', value: tk => kinds[tk.kind] ?? tk.kind, render: tk => <span className="nowrap">{kinds[tk.kind] ?? tk.kind}</span> },
    {
      key: 'scopes', header: t('May do'), width: '30%', phone: false, value: tk => tk.kind === 'agent' ? '' : scopesText(t, tk.scopes).join(' ') + ' ' + tk.scopes.join(' '),
      render: tk => tk.kind === 'agent' ? ofAgent
        : <div className="cell-fill" title={scopesText(t, tk.scopes).join(t(', '))}><Few items={tk.scopes} max={2} text={s => scopeText(t, s)} render={s => <Tag key={s} name={scopeText(t, s)} />} /></div>,
    },
    { key: 'machines', header: t('Machines'), width: '22%', phone: false, value: tk => tk.machine_access ? machineAccessText(t, accessOf(tk), tk.machines) : '', render: tk => <MachinesCell access={accessOf(tk)} machines={tk.machines} /> },
    {
      key: 'expires', header: t('Expires'), width: '150px', value: tk => tk.expires ?? t('No end'),
      render: tk => tk.expired
        ? <span className="pill-status danger">{t('Expired')}</span>
        : tk.expires ? <time dateTime={tk.expires} title={format.dateTime(tk.expires)}>{format.relative(tk.expires)}</time> : t('No end'),
    },
    { key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px', render: menu },
  ]

  const own = agents.data?.agents ?? []
  const newButton = own.length > 0 && (
    <button type="button" className="button primary" aria-expanded={!!making} onClick={() => toggleMaking()}>
      <Icon name="plus" size="xs" /><span>{t('New token')}</span>
    </button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Tokens')} actions={newButton} />
      <DataTable
        label={t('Tokens')}
        rows={tokens.data ? rows : undefined}
        loading={tokens.loading}
        error={tokens.error && errorText(tokens.error)}
        columns={columns}
        rowKey={tk => tk.name}
        urlState
        defaultSort={{ key: 'expires', dir: 'asc' }}
        searchPlaceholder={t('Search tokens')}
        filters={(
          <select aria-label={t('Kind')} value={kind} onChange={e => setQuery({ kind: e.target.value || null })}>
            <option value="">{t('Every kind')}</option>
            {Object.entries(kinds).map(([k, label]) => <option key={k} value={k}>{label}</option>)}
          </select>
        )}
        onRowClick={tk => navigate(href('/tokens/' + encodeURIComponent(tk.name)) + location.search)}
        activeKey={selected}
        empty={<EmptyState icon="key-round" title={t('No tokens')} action={newButton} />}
      />
      {open && (
        <Dialog title={open.name} subtitle={kinds[open.kind] ?? open.kind} actions={menu(open)} onClose={close}>
          <dl className="facts">
            {open.agent && <div><dt>{t('Agent')}</dt><dd><Link href={href('/agents/' + encodeURIComponent(open.agent))}><Who name={`${open.owner} / ${open.agent}`} /></Link></dd></div>}
            {open.subject && <div><dt>{t('Writes as')}</dt><dd><Mono>{open.subject}</Mono></dd></div>}
            <div><dt>{t('May do')}</dt><dd>{open.kind === 'agent' ? ofAgent : <ul className="fact-list">{open.scopes.map(s => <li key={s} title={s}>{scopeText(t, s)}</li>)}</ul>}</dd></div>
            {open.machine_access && <div><dt>{t('Machines')}</dt><dd>{open.machines?.length ? <span className="tag-list">{open.machines.map(m => <Tag key={m} name={m} />)}</span> : machineAccessText(t, accessOf(open))}</dd></div>}
            <div><dt>{t('Created')}</dt><dd><time dateTime={open.created}>{format.dateTime(open.created)}</time>{open.created_by ? ' · ' + called(open.created_by) : ''}</dd></div>
            {open.renewed && <div><dt>{t('Renewed')}</dt><dd><time dateTime={open.renewed}>{format.dateTime(open.renewed)}</time></dd></div>}
            <div><dt>{t('Expires')}</dt><dd>{open.expired ? <span className="pill-status danger">{t('Expired')}</span> : open.expires ? <time dateTime={open.expires}>{format.dateTime(open.expires)}</time> : t('No end')}</dd></div>
          </dl>
        </Dialog>
      )}
      {selected && tokens.data && !open && (
        <Dialog title={selected} onClose={close}><EmptyState icon="search" title={t('No token called {name}', { name: selected })} /></Dialog>
      )}
      {claimed && (
        <ClaimDialog key={claimed.name} token={claimed} people={people.data?.users ?? []} onClose={closeClaiming}
          onDone={async () => { closeClaiming(); await tokens.reload() }} />
      )}
      {edited && <EditToken key={edited.name} token={edited} onClose={closeEditing} onSaved={() => { closeEditing(); void tokens.reload() }} />}
      {making && <NewToken agents={own} onClose={closeMaking} onMade={() => void tokens.reload()} />}
      {confirmDialog}
    </div>
  )
}

// ClaimDialog makes an agent of a token from before agents had owners.
function ClaimDialog({ token, people, onClose, onDone }: { token: Token; people: Person[]; onClose: () => void; onDone: () => void | Promise<void> }) {
  const { t } = useI18n()
  const [owner, setOwner] = useState('')
  const [agent, setAgent] = useState(token.name)
  const [preset, setPreset] = useState('readonly')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const again = useSignInAgain('claim')

  async function claim(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await again.run(() => api.post('/tokens/' + encodeURIComponent(token.name) + '/claim', { owner, agent, preset }))
      toast(t('{name} is now an agent of {owner}', { name: agent, owner }))
      await onDone()
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Convert {name} to an agent', { name: token.name })} onClose={onClose}
      footer={(
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="claim-form" className="button primary" disabled={busy || !owner}>{t('Convert to agent')}</button>
        </>
      )}>
      <form id="claim-form" className="admin-form" onSubmit={e => void claim(e)}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <p>{t('The token keeps working, with no more access than it has now.')}</p>
        <Field label={t('Owner')} htmlFor="claim-owner">
          <select id="claim-owner" value={owner} onChange={e => setOwner(e.target.value)} required>
            <option value="">{t('Choose a person')}</option>
            {people.map(p => <option key={p.username} value={p.username}>{bothNames(p)}</option>)}
          </select>
        </Field>
        <Field label={t('Agent name')} htmlFor="claim-agent">
          <input id="claim-agent" value={agent} onChange={e => setAgent(e.target.value)} required maxLength={40} />
        </Field>
        <Field label={t('Role')} htmlFor="claim-preset">
          <select id="claim-preset" value={preset} onChange={e => setPreset(e.target.value)}>
            <option value="readonly">{t('Read only')}</option>
            <option value="auditor">{t('Auditor')}</option>
            <option value="oncall">{t('User')}</option>
            <option value="operator">{t('Operator')}</option>
            <option value="custom">{t('Custom (keep its permissions)')}</option>
          </select>
        </Field>
        {again.fields}
      </form>
    </Dialog>
  )
}
