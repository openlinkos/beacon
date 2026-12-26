// Agents' grants on an item, a collection or the person's own vault: who has it, with which permission and
// until when, with a form to give one and a button to end one. The permissions are the collections' members',
// by the same names. Giving one needs a recent sign-in (usePassword asks).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useMe } from '../../lib/session'
import { Who, toast, useConfirm } from '../../ui'
import { grantModes, permissionHelp, permissionLabels, usePassword } from './shared'
import type { Grant, GrantMode } from './shared'

type Agent = { name: string; owner: string }

const lifetimes = [1, 7, 30, 90, 365]

export function GrantsPanel({ target, manage }: { target: { item_id: string } | { collection_id: string } | { personal: true }; manage: boolean }) {
  const { t, format } = useI18n()
  const me = useMe()
  const personal = 'personal' in target
  const query = 'item_id' in target ? { item: target.item_id } : 'collection_id' in target ? { collection: target.collection_id } : { personal: true }
  const grants = useResource<{ grants: Grant[] }>('/vault/grants', { query })
  const agents = useResource<{ agents: Agent[] }>(manage ? '/agents' : null)
  const [unlock, passwordDialog] = usePassword()
  const [confirm, confirmDialog] = useConfirm()
  const [agent, setAgent] = useState('')
  const [mode, setMode] = useState<GrantMode>('use')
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
        toast(t('{agent} has access until {until}', { agent: done.agent, until: format.date(done.until) }))
        setAgent('')
        await grants.reload()
      }
    } catch (err) {
      setProblem(errorText(err))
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
      {list.length === 0 && !grants.loading && !manage && <p className="field-help">{t('No grants')}</p>}
      {list.length > 0 && (
        <ul className="vault-fields vault-grant-list">
          {list.map(g => (
            <li key={g.id}>
              <Who name={g.agent} kind="agent"><small title={g.last_used && format.dateTime(g.last_used)}>{t('of {owner}', { owner: g.owner })} · {g.last_used ? t('Used {when}', { when: format.relative(g.last_used) }) : t('Not used')}</small></Who>
              <span className="muted-text">{t(permissionLabels[grantModes[g.mode]])}</span>
              <small className="muted-text">{g.expired ? t('Ended {when}', { when: format.date(g.until) }) : t('Until {when}', { when: format.date(g.until) })}</small>
              {manage && (
                <button type="button" className="icon-button" onClick={() => revoke(g)} title={t('End access')} aria-label={t('End {agent}\'s access', { agent: g.agent })}>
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
            {(agents.data?.agents ?? []).filter(a => !personal || a.owner === me.username).map(a => <option key={a.name} value={a.name}>{a.owner}</option>)}
          </datalist>
          <select value={mode} aria-label={t('Permission')} onChange={e => setMode(e.target.value as GrantMode)}>
            {(Object.keys(grantModes) as GrantMode[]).map(m => <option key={m} value={m}>{t(permissionLabels[grantModes[m]])}</option>)}
          </select>
          <select value={days} aria-label={t('For how long')} onChange={e => setDays(Number(e.target.value))}>
            {lifetimes.map(d => <option key={d} value={d}>{d === 1 ? t('1 day') : t('{count} days', { count: d })}</option>)}
          </select>
          <button type="submit" className="button" disabled={busy || agent.trim() === ''}>{t('Give access')}</button>
          {problem
            ? <p className="operation-error" role="alert">{problem}</p>
            : <small className="field-help">{mode === 'manage' && !('collection_id' in target) ? t('Also deletes items for good and gives agents access.') : t(permissionHelp[grantModes[mode]])}</small>}
        </form>
      )}
      {passwordDialog}
      {confirmDialog}
    </div>
  )
}
