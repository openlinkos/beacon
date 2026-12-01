// Agents' grants on an item or a collection: who has it, in which mode and until when, with a form to
// give one and a button to end one. Giving one needs a recent sign-in (usePassword asks).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Tag, toast, useConfirm } from '../../ui'
import { usePassword } from './shared'
import type { Grant } from './shared'

type Agent = { name: string; owner: string }

const lifetimes = [1, 7, 30, 90, 365]

export function GrantsPanel({ target, manage }: { target: { item_id: string } | { collection_id: string }; manage: boolean }) {
  const { t, format } = useI18n()
  const query = 'item_id' in target ? { item: target.item_id } : { collection: target.collection_id }
  const grants = useResource<{ grants: Grant[] }>('/vault/grants', { query })
  const agents = useResource<{ agents: Agent[] }>(manage ? '/agents' : null)
  const [unlock, passwordDialog] = usePassword()
  const [confirm, confirmDialog] = useConfirm()
  const [agent, setAgent] = useState('')
  const [mode, setMode] = useState<'use' | 'read'>('use')
  const [days, setDays] = useState(30)
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)

  async function give(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const until = new Date(Date.now() + days * 86400_000).toISOString()
      const done = await unlock(() => api.post<Grant>('/vault/grants', { ...target, agent: agent.trim(), mode, until }))
      if (done) {
        toast(t('{agent} may now {mode} it until {until}', { agent: done.agent, mode: done.mode === 'read' ? t('read') : t('use'), until: format.date(done.until) }))
        setAgent('')
        await grants.reload()
      }
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'bad_input' ? err.message : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  function revoke(g: Grant) {
    confirm({
      title: t('End {agent}\'s access?', { agent: g.agent }),
      consequence: t('The agent loses it at its next request.'),
      confirmLabel: t('End access'),
      run: async () => {
        await api.del(`/vault/grants/${encodeURIComponent(g.id)}`)
        toast(t('Access ended'))
        await grants.reload()
      },
    })
  }

  const list = grants.data?.grants ?? []
  return (
    <div className="vault-grants">
      {grants.error && <p className="operation-error">{errorText(grants.error)}</p>}
      {list.length === 0 && !grants.loading && <p className="muted-text">{t('No agent has been given this.')}</p>}
      {list.length > 0 && (
        <ul className="vault-grant-list">
          {list.map(g => (
            <li key={g.id} data-expired={g.expired || undefined}>
              <Icon name="bot" size="xs" />
              <span className="vault-grant-who"><strong>{g.agent}</strong><small>{t('of {owner}', { owner: g.owner })}</small></span>
              <Tag name={g.mode === 'read' ? t('Read') : t('Use')} />
              <small className="muted-text">{g.expired ? t('Ended {when}', { when: format.date(g.until) }) : t('Until {when}', { when: format.date(g.until) })}</small>
              {manage && (
                <button type="button" className="button btn-sm" onClick={() => revoke(g)} aria-label={t('End {agent}\'s access', { agent: g.agent })}>
                  <Icon name="x" size="xs" />
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {manage && (
        <form className="vault-grant-form" onSubmit={give}>
          <input list="vault-agents" value={agent} placeholder={t('Agent')} aria-label={t('Agent')} onChange={e => setAgent(e.target.value)} />
          <datalist id="vault-agents">
            {(agents.data?.agents ?? []).map(a => <option key={a.name} value={a.name}>{a.owner}</option>)}
          </datalist>
          <select value={mode} aria-label={t('Mode')} onChange={e => setMode(e.target.value as 'use' | 'read')}>
            <option value="use">{t('Use without seeing')}</option>
            <option value="read">{t('Read the secrets')}</option>
          </select>
          <select value={days} aria-label={t('For how long')} onChange={e => setDays(Number(e.target.value))}>
            {lifetimes.map(d => <option key={d} value={d}>{d === 1 ? t('1 day') : t('{count} days', { count: d })}</option>)}
          </select>
          <button type="submit" className="button" disabled={busy || agent.trim() === ''}>{t('Give access')}</button>
          {problem && <p className="operation-error" role="alert">{problem}</p>}
        </form>
      )}
      {passwordDialog}
      {confirmDialog}
    </div>
  )
}
