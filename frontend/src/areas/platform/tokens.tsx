// Tokens: a table page of the tokens the caller may see (GET /tokens): agents', machines' and standalone
// ones, with what each may do and when it expires. Revoke where the API says the caller may (revocable);
// an owner turns a legacy token into an agent's (POST /tokens/{name}/claim). Machines' tokens are made
// and revoked with beacon enroll and beacon token on the host, as the page says.
import { machineAccessText, scopeText } from '../../lib/words'
import { useState } from 'react'
import type { FormEvent } from 'react'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { useCan } from '../../lib/session'
import { DataTable, EmptyState, Field, Menu, Modal, Mono, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'

type Token = {
  name: string; kind: 'agent' | 'machine' | 'standalone'; agent?: string; owner?: string; subject?: string; scopes: string[]; legacy?: boolean
  machine_summary?: string; machine_access?: string; machines?: string[]; created_by?: string; created: string; expires: string; lifetime: string; renewed?: string
  expired: boolean; current: boolean; revocable: boolean
}
type Person = { username: string; display_name: string; role: string }

export function TokensPage() {
  const { t, format } = useI18n()
  const admin = useCan('accounts:write')
  const kind = useQueryParam('kind')
  const tokens = useResource<{ tokens: Token[] }>('/tokens', { interval: 60_000 })
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const [confirm, confirmDialog] = useConfirm()
  const [claiming, setClaiming] = useState<{ token: Token; owner: string; agent: string; preset: string } | null>(null)
  const [error, setError] = useState('')
  const kinds: Record<string, string> = { agent: t('Agent'), machine: t('Machine'), standalone: t('Standalone') }
  const rows = (tokens.data?.tokens ?? []).filter(tk => !kind || tk.kind === kind)

  function revoke(tk: Token) {
    confirm({
      title: t('Revoke {name}?', { name: tk.name }),
      consequence: tk.agent
        ? t('Requests with it are refused from now on and what it has open on machines closes. Agent {agent} keeps its other credentials.', { agent: tk.agent })
        : t('Requests with it are refused from now on and what it has open on machines closes.'),
      confirmLabel: t('Revoke token'),
      run: async () => {
        await api.del('/tokens/' + encodeURIComponent(tk.name))
        toast(t('{name} revoked', { name: tk.name }))
        await tokens.reload()
      },
    })
  }

  async function claim(e: FormEvent) {
    e.preventDefault()
    if (!claiming) return
    setError('')
    try {
      await api.post('/tokens/' + encodeURIComponent(claiming.token.name) + '/claim', { owner: claiming.owner, agent: claiming.agent, preset: claiming.preset })
      toast(t('{name} is now an agent of {owner}', { name: claiming.agent, owner: claiming.owner }))
      setClaiming(null)
      await tokens.reload()
    } catch (err) {
      setError(errorText(err))
    }
  }

  const columns: Column<Token>[] = [
    {
      key: 'name', header: t('Token'), primary: true,
      render: tk => (
        <span className="group-name">
          <strong><Mono>{tk.name}</Mono></strong>
          <small>{tk.agent ? t('Agent {owner} / {agent}', { owner: tk.owner ?? '', agent: tk.agent }) : tk.subject ? t('Writes as {subject}', { subject: tk.subject }) : tk.created_by ? t('Made by {name}', { name: tk.created_by }) : ''}</small>
        </span>
      ),
    },
    { key: 'kind', header: t('Kind'), width: '110px', value: tk => kinds[tk.kind] ?? tk.kind },
    {
      key: 'scopes', header: t('May do'), phone: false, value: tk => tk.scopes.join(' '),
      render: tk => tk.kind === 'agent' ? <span className="muted-text">{t('What its agent may')}</span> : <span className="tag-list">{tk.scopes.map(s => <span key={s} className="scope-pill" title={s}>{scopeText(t, s)}</span>)}</span>,
    },
    { key: 'machines', header: t('Machines'), phone: false, value: tk => tk.machine_access ? machineAccessText(t, tk.machine_access, tk.machines) : '' },
    {
      key: 'expires', header: t('Expires'), width: '150px', value: tk => tk.expires,
      render: tk => tk.expired
        ? <span className="state-pill" data-tone="danger">{t('Expired')}</span>
        : <time dateTime={tk.expires} title={format.dateTime(tk.expires)}>{format.relative(tk.expires)}</time>,
    },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px',
      render: tk => {
        const items = []
        if (tk.revocable) items.push({ label: t('Revoke'), icon: 'trash', danger: true, onSelect: () => revoke(tk) })
        if (tk.legacy && admin) items.push({ label: t('Make it an agent'), icon: 'bot', onSelect: () => { setError(''); setClaiming({ token: tk, owner: '', agent: tk.name, preset: 'readonly' }) } })
        if (tk.agent) items.push({ label: t('Open the agent'), icon: 'bot', onSelect: () => location.assign(href('/agents/' + encodeURIComponent(tk.agent ?? ''))) })
        return items.length ? <Menu label={t('Actions for {name}', { name: tk.name })} items={items} /> : null
      },
    },
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Tokens')} subtitle={t('The credentials of agents, machines and scripts. Each secret is shown once, when it is made; Beacon keeps only its hash.')} />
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
        empty={<EmptyState icon="key-round" title={t('No tokens')}>{t('Agents get theirs on their page; machines with beacon enroll on the host.')}</EmptyState>}
      />
      <p className="field-help">{t('A machine or a script gets a token of its own on the host: beacon enroll probe|host|heartbeat NAME, or beacon token create NAME -scopes … -expires …; beacon token revoke NAME ends one.')}</p>
      <Modal
        open={claiming !== null}
        title={t('Make {name} an agent', { name: claiming?.token.name ?? '' })}
        onClose={() => setClaiming(null)}
        footer={(
          <>
            <button type="button" className="button" onClick={() => setClaiming(null)}>{t('Cancel')}</button>
            <button type="submit" form="claim-form" className="button primary" disabled={!claiming?.owner}>{t('Make it an agent')}</button>
          </>
        )}
      >
        {claiming && (
          <form id="claim-form" className="admin-form" onSubmit={e => void claim(e)}>
            {error && <p className="operation-error" role="alert">{error}</p>}
            <p>{t('The token keeps working, as the agent of a person, and never does more than it did.')}</p>
            <Field label={t('Owner')} htmlFor="claim-owner">
              <select id="claim-owner" value={claiming.owner} onChange={e => setClaiming({ ...claiming, owner: e.target.value })} required>
                <option value="">{t('Choose a person')}</option>
                {(people.data?.users ?? []).map(p => <option key={p.username} value={p.username}>{p.display_name || p.username}</option>)}
              </select>
            </Field>
            <Field label={t('Agent name')} htmlFor="claim-agent">
              <input id="claim-agent" value={claiming.agent} onChange={e => setClaiming({ ...claiming, agent: e.target.value })} required maxLength={40} />
            </Field>
            <Field label={t('Preset')} htmlFor="claim-preset">
              <select id="claim-preset" value={claiming.preset} onChange={e => setClaiming({ ...claiming, preset: e.target.value })}>
                <option value="readonly">{t('Read only')}</option>
                <option value="oncall">{t('On call')}</option>
                <option value="operator">{t('Operator')}</option>
                <option value="custom">{t('Keep its own permissions (custom access)')}</option>
              </select>
            </Field>
          </form>
        )}
      </Modal>
      {confirmDialog}
    </div>
  )
}
