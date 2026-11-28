import { useState } from 'react'
import type { FormEvent } from 'react'
import type { Label, OptionItem, WorkspaceSession } from './api'
import { APIError, mutate } from './api'
import { CapabilitiesHub } from './capabilities-page'
import { CopyBlock, Empty, Loading, Modal, PageHeading, Signal, Tabs } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

type MemberRow = {
  username: string
  displayName: string
  role: string
  roleLabel: string
  feishuOpenId?: string
  disabled: boolean
  created: string
  lastSignIn?: string
  agents: string[]
  self: boolean
}

type PendingLink = {
  id: string
  kind: string
  role?: string
  username?: string
  note?: string
  created_by: string
  expires_at: string
}

type AgentTokenView = {
  name: string
  created: string
  expires: string
  expired?: boolean
}

type AgentGrantView = {
  id: string
  client_name: string
  client_id: string
  created: string
  last_used?: string
}

type AgentItem = {
  name: string
  owner: string
  actor: string
  preset: string
  presetLabel: string
  scopes: string[]
  wanted: string[]
  machineAccess: 'all' | 'named'
  machinesText: string
  machines: string[]
  tokens: AgentTokenView[]
  grants: AgentGrantView[]
  sshKeys: { fingerprint: string; comment?: string }[]
  created: string
}

type TokenRow = {
  name: string
  kind: 'node' | 'agent' | 'legacy'
  kindLabel?: string
  subject?: string
  agent?: string
  scopes: string[]
  machines?: string
  created: string
  expires: string
  renewed?: string
  expired: boolean
  self: boolean
  legacy: boolean
  canRevoke: boolean
  canClaim: boolean
  closestPreset?: string
}

type MembersData = {
  account: {
    person: boolean
    username?: string
    displayName?: string
    role?: string
    roleLabel?: string
    feishuOpenId?: string
    created?: string
    lastSignIn?: string
    token?: string
    scopes?: string[]
    expires?: string
  }
  isOwner: boolean
  canCreate: boolean
  canCustom: boolean
  canEnroll: boolean
  members: MemberRow[]
  links: PendingLink[]
  agents: AgentItem[]
  tokens: TokenRow[]
  roles: OptionItem[]
  presets: OptionItem[]
  scopes: OptionItem[]
  expiries: OptionItem[]
  machines: string[]
  owners: OptionItem[]
  locations: string[]
  claudeMcpCmd: string
  codexMcpCmd: string
}

type CredentialGrant = {
  agent: string
  owner: string
  mode?: string
  until: string
}

type CredentialItem = {
  id: string
  name: string
  kind?: string
  vault?: string
  username?: string
  url?: string
  endpoint?: string
  method?: string
  header_name?: string
  note?: string
  policy?: string
  version: number
  updated: string
  grants?: CredentialGrant[]
}

type CredentialHistoryRow = {
  time: string
  actor: string
  onBehalf?: string
  via: string
  action: string
  actionCode: string
  objectId: string
  objectName?: string
  detail?: string
}

type CredentialsData = {
  credentials: CredentialItem[]
  agentChoices: string[]
  history: CredentialHistoryRow[]
}

export function MembersView({
  query,
  session,
  csrf,
  onSessionChange,
  t,
}: {
  query: string
  session: WorkspaceSession
  csrf: string
  onSessionChange: () => void
  t: Label
}) {
  const params = new URLSearchParams(query)
  const tab = params.get('tab') || 'members'
  const [rev, setRev] = useState(0)
  const resource = useResource<MembersData>('/members', rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [toastMsg, setToastMsg] = useState('')
  const [secretModal, setSecretModal] = useState<{ title: string; label?: string; code: string } | null>(null)

  const [inviteModal, setInviteModal] = useState<{ role: string; note: string } | null>(null)
  const [userEditModal, setUserEditModal] = useState<{ username: string; role: string; feishuOpenId: string; disabled: boolean; self: boolean } | null>(null)
  const [agentModal, setAgentModal] = useState<{
    edit: boolean
    name: string
    owner: string
    preset: string
    scopes: string[]
    machineAccess: 'all' | 'named'
    machines: string[]
    expires: string
  } | null>(null)
  const [inspectAgent, setInspectAgent] = useState<AgentItem | null>(null)
  const [enrollModal, setEnrollModal] = useState<{ kind: string; subject: string; rotate: boolean } | null>(null)
  const [claimModal, setClaimModal] = useState<{ tokenName: string; owner: string; agent: string; preset: string } | null>(null)

  const [profileName, setProfileName] = useState<string | null>(null)
  const [curPw, setCurPw] = useState('')
  const [newPw, setNewPw] = useState('')
  const [confirmPw, setConfirmPw] = useState('')

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  function switchTab(next: string) {
    setErrMsg('')
    setToastMsg('')
    navigate(next === 'members' ? '/workspace/members' : `/workspace/members?tab=${encodeURIComponent(next)}`)
  }

  async function submitInvite(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!inviteModal) return
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<{ url: string; expires_at: string }>('POST', '/users/invitations', csrf, {
        role: inviteModal.role,
        note: inviteModal.note.trim(),
      })
      setInviteModal(null)
      setSecretModal({ title: t('inviteMember'), label: res.expires_at, code: res.url })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function submitUserEdit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!userEditModal) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('PATCH', `/users/${encodeURIComponent(userEditModal.username)}`, csrf, {
        role: userEditModal.role,
        feishu_open_id: userEditModal.feishuOpenId.trim(),
        disabled: userEditModal.disabled,
      })
      setUserEditModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function issueResetLink(username: string) {
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<{ url: string; expires_at: string }>('POST', `/users/${encodeURIComponent(username)}/reset`, csrf)
      setSecretModal({ title: `${t('resetPassword')}: ${username}`, label: res.expires_at, code: res.url })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function withdrawLink(id: string) {
    setBusy(true)
    try {
      await mutate('DELETE', `/users/links/${encodeURIComponent(id)}`, csrf)
      setRev(n => n + 1)
    } finally {
      setBusy(false)
    }
  }

  async function submitAgentForm(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!agentModal) return
    setBusy(true)
    setErrMsg('')
    try {
      if (agentModal.edit) {
        await mutate('PATCH', `/agents/${encodeURIComponent(agentModal.name)}`, csrf, {
          preset: agentModal.preset,
          scopes: agentModal.preset === 'custom' ? agentModal.scopes : undefined,
          machine_access: agentModal.machineAccess,
          machines: agentModal.machineAccess === 'named' ? agentModal.machines : undefined,
        })
        setAgentModal(null)
      } else {
        const res = await mutate<{ token?: string; token_expires?: string }>('POST', '/agents', csrf, {
          name: agentModal.name.trim(),
          owner: agentModal.owner,
          preset: agentModal.preset,
          scopes: agentModal.preset === 'custom' ? agentModal.scopes : undefined,
          machine_access: agentModal.machineAccess,
          machines: agentModal.machineAccess === 'named' ? agentModal.machines : undefined,
          expires: agentModal.expires,
        })
        setAgentModal(null)
        if (res.token) {
          setSecretModal({ title: `Agent: ${agentModal.name.trim()}`, label: res.token_expires, code: res.token })
        }
      }
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function issueAgentToken(agentName: string) {
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<{ name: string; token: string; expires: string }>(
        'POST',
        `/agents/${encodeURIComponent(agentName)}/tokens`,
        csrf,
        { expires: '365d' },
      )
      setSecretModal({ title: res.name, label: res.expires, code: res.token })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function removeAgent(agentName: string) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('DELETE', `/agents/${encodeURIComponent(agentName)}`, csrf)
      setInspectAgent(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function revokeGrant(agentName: string, grantId: string) {
    setBusy(true)
    try {
      await mutate('DELETE', `/agents/${encodeURIComponent(agentName)}/grants/${encodeURIComponent(grantId)}`, csrf)
      setInspectAgent(null)
      setRev(n => n + 1)
    } finally {
      setBusy(false)
    }
  }

  async function submitEnroll(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!enrollModal) return
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<{ name: string; token: string; expires: string }>('POST', '/enrolments', csrf, {
        kind: enrollModal.kind,
        subject: enrollModal.kind === 'rules' ? '' : enrollModal.subject.trim(),
        rotate: enrollModal.rotate,
      })
      setEnrollModal(null)
      setSecretModal({ title: res.name, label: res.expires, code: res.token })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function submitClaim(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!claimModal) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', `/tokens/${encodeURIComponent(claimModal.tokenName)}/claim`, csrf, {
        owner: claimModal.owner,
        agent: claimModal.agent.trim(),
        preset: claimModal.preset,
      })
      setClaimModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function revokeToken(tokenName: string) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('DELETE', `/tokens/${encodeURIComponent(tokenName)}`, csrf)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function saveProfile(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setBusy(true)
    setErrMsg('')
    setToastMsg('')
    try {
      const val = (profileName ?? data?.account.displayName ?? '').trim()
      await mutate('POST', '/account/profile', csrf, { displayName: val })
      setToastMsg(t('saved'))
      setRev(n => n + 1)
      onSessionChange()
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function savePassword(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (newPw !== confirmPw) {
      setErrMsg(t('passwordMismatch'))
      return
    }
    setBusy(true)
    setErrMsg('')
    setToastMsg('')
    try {
      await mutate('POST', '/account/password', csrf, { current: curPw, new: newPw })
      setCurPw('')
      setNewPw('')
      setConfirmPw('')
      setToastMsg(t('saved'))
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={t('members')}
        actions={
          <>
            {tab === 'members' && data.isOwner && (
              <button
                type="button"
                className="button"
                onClick={() => {
                  setErrMsg('')
                  setInviteModal({ role: 'oncall', note: '' })
                }}
              >
                <Icon name="users" size="xs" />
                <span>{t('inviteMember')}</span>
              </button>
            )}
            {tab === 'members' && data.canCreate && (
              <button
                type="button"
                className="button primary"
                onClick={() => {
                  setErrMsg('')
                  setAgentModal({
                    edit: false,
                    name: '',
                    owner: data.owners?.[0]?.Value || data.account.username || '',
                    preset: data.presets?.[0]?.Value || 'operator',
                    scopes: [],
                    machineAccess: 'all',
                    machines: [],
                    expires: '365d',
                  })
                }}
              >
                <Icon name="bot" size="xs" />
                <span>{t('createAgent')}</span>
              </button>
            )}
            {tab === 'tokens' && data.canEnroll && (
              <button
                type="button"
                className="button primary"
                onClick={() => {
                  setErrMsg('')
                  setEnrollModal({ kind: 'probe', subject: data.locations?.[0] || '', rotate: false })
                }}
              >
                <Icon name="plus" size="xs" />
                <span>{t('issueToken')}</span>
              </button>
            )}
          </>
        }
      />

      <Tabs
        active={tab}
        onChange={switchTab}
        ariaLabel={t('members')}
        tabs={[
          { id: 'members', label: t('tabMembersAndAgents'), icon: 'users', count: data.members.length + data.agents.length },
          { id: 'tokens', label: t('tabNodeTokens'), icon: 'key-round', count: data.tokens.length },
          { id: 'mcp', label: t('tabMcpApi'), icon: 'layers' },
          { id: 'account', label: t('tabMyAccount'), icon: 'sliders' },
        ]}
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}
      {toastMsg && <div className="operation-result" role="status">{toastMsg}</div>}

      {tab === 'members' && (
        <div className="list-stack">
          {/* Human Members */}
          <section className="panel table-panel">
            <div className="panel-head">
              <h2>{t('members')}</h2>
            </div>
            {data.members.length ? (
              <div className="table-scroll">
                <table className="resource-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('username')}</th>
                      <th scope="col">{t('role')}</th>
                      <th scope="col">{t('delegatedAgents')}</th>
                      <th scope="col">{t('feishuOpenId')}</th>
                      <th scope="col">{t('updated')}</th>
                      {data.isOwner && <th scope="col">{t('actions')}</th>}
                    </tr>
                  </thead>
                  <tbody>
                    {data.members.map(m => (
                      <tr key={m.username}>
                        <td>
                          <strong>{m.displayName || m.username}</strong>
                          {m.displayName && m.displayName !== m.username && (
                            <span className="row-sub"><code>{m.username}</code></span>
                          )}
                        </td>
                        <td>
                          <div className="cell-signals">
                            <Signal tone={m.disabled ? 'danger' : m.role === 'owner' ? 'info' : 'success'}>
                              {m.roleLabel}
                            </Signal>
                            {m.disabled && <Signal tone="danger">{t('disableAccount')}</Signal>}
                          </div>
                        </td>
                        <td>
                          {m.agents.length ? (
                            <div className="pill-row">
                              {m.agents.map(ag => <code key={ag} className="mono-chip">{ag}</code>)}
                            </div>
                          ) : <span className="muted-dash">—</span>}
                        </td>
                        <td>{m.feishuOpenId ? <code>{m.feishuOpenId}</code> : '—'}</td>
                        <td className="cell-when">{m.lastSignIn || m.created}</td>
                        {data.isOwner && (
                          <td>
                            <div className="row-btns">
                              <button
                                type="button"
                                className="button btn-sm"
                                onClick={() => {
                                  setErrMsg('')
                                  setUserEditModal({
                                    username: m.username,
                                    role: m.role,
                                    feishuOpenId: m.feishuOpenId || '',
                                    disabled: m.disabled,
                                    self: m.self,
                                  })
                                }}
                              >
                                {t('edit')}
                              </button>
                              {!m.self && (
                                <button
                                  type="button"
                                  className="button btn-sm"
                                  disabled={busy}
                                  onClick={() => void issueResetLink(m.username)}
                                >
                                  {t('resetPassword')}
                                </button>
                              )}
                            </div>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : <Empty icon="users">{t('noMatches')}</Empty>}
          </section>

          {/* Pending Links */}
          {data.links.length > 0 && (
            <section className="panel table-panel">
              <div className="panel-head">
                <h2>{t('pendingLinks')}</h2>
              </div>
              <div className="table-scroll">
                <table className="resource-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('kind')}</th>
                      <th scope="col">{t('target')}</th>
                      <th scope="col">{t('expires')}</th>
                      <th scope="col">{t('actions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.links.map(l => (
                      <tr key={l.id}>
                        <td><code>{l.kind}</code></td>
                        <td>{l.username || l.role || l.note || '—'}</td>
                        <td className="cell-when">{l.expires_at}</td>
                        <td>
                          <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void withdrawLink(l.id)}>
                            {t('withdraw')}
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>
          )}

          {/* Delegated Agents */}
          <section className="panel table-panel">
            <div className="panel-head">
              <h2>{t('delegatedAgents')}</h2>
            </div>
            {data.agents.length ? (
              <div className="table-scroll">
                <table className="resource-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('name')}</th>
                      <th scope="col">{t('owner')}</th>
                      <th scope="col">{t('preset')}</th>
                      <th scope="col">{t('machineScope')}</th>
                      <th scope="col">{t('agentTokens')}</th>
                      <th scope="col">{t('actions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.agents.map(ag => (
                      <tr key={ag.name}>
                        <td>
                          <button type="button" className="link-btn" onClick={() => setInspectAgent(ag)}>
                            {ag.name}
                          </button>
                          <span className="row-sub"><code>{ag.actor}</code></span>
                        </td>
                        <td>{ag.owner}</td>
                        <td>
                          <Signal tone="info">{ag.presetLabel}</Signal>
                        </td>
                        <td>{ag.machinesText}</td>
                        <td>{`${ag.tokens.length} / OAuth ${ag.grants.length} / SSH ${ag.sshKeys.length}`}</td>
                        <td>
                          <div className="row-btns">
                            <button type="button" className="button btn-sm" disabled={busy} onClick={() => void issueAgentToken(ag.name)}>
                              {t('issueToken')}
                            </button>
                            <button
                              type="button"
                              className="button btn-sm"
                              onClick={() => {
                                setErrMsg('')
                                setAgentModal({
                                  edit: true,
                                  name: ag.name,
                                  owner: ag.owner,
                                  preset: ag.preset,
                                  scopes: ag.wanted,
                                  machineAccess: ag.machineAccess,
                                  machines: ag.machines,
                                  expires: '365d',
                                })
                              }}
                            >
                              {t('edit')}
                            </button>
                            <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void removeAgent(ag.name)}>
                              {t('delete')}
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : <Empty icon="bot">{t('noMatches')}</Empty>}
          </section>
        </div>
      )}

      {tab === 'tokens' && (
        data.tokens.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('kind')}</th>
                    <th scope="col">{t('scopes')}</th>
                    <th scope="col">{t('expires')}</th>
                    <th scope="col">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.tokens.map(tok => (
                    <tr key={tok.name}>
                      <td>
                        <strong>{tok.name}</strong>
                        {(tok.subject || tok.agent) && <span className="row-sub"><code>{tok.subject || tok.agent}</code></span>}
                      </td>
                      <td>
                        <Signal tone={tok.expired ? 'danger' : tok.legacy ? 'warning' : 'info'}>{tok.kindLabel || tok.kind}</Signal>
                      </td>
                      <td>
                        <div className="pill-row">
                          {(tok.scopes || []).map(sc => <code key={sc} className="scope-pill">{sc}</code>)}
                        </div>
                      </td>
                      <td className="cell-when">{tok.expires}</td>
                      <td>
                        <div className="row-btns">
                          {tok.canClaim && (
                            <button
                              type="button"
                              className="button btn-sm"
                              onClick={() => {
                                setErrMsg('')
                                setClaimModal({
                                  tokenName: tok.name,
                                  owner: data.owners?.[0]?.Value || data.account.username || '',
                                  agent: tok.name,
                                  preset: tok.closestPreset || 'operator',
                                })
                              }}
                            >
                              {t('claimToken')}
                            </button>
                          )}
                          {tok.canRevoke && !tok.self && (
                            <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void revokeToken(tok.name)}>
                              {t('revoke')}
                            </button>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="key-round">{t('noMatches')}</Empty>
      )}

      {tab === 'mcp' && <CapabilitiesHub session={session} t={t} embedded />}

      {tab === 'account' && (
        <div className="two-col-grid">
          {data.account.person ? (
            <>
              <section className="panel">
                <div className="panel-head">
                  <h2>{t('tabMyAccount')}</h2>
                  <Signal tone="info">{data.account.roleLabel}</Signal>
                </div>
                <form className="ws-form" onSubmit={e => void saveProfile(e)}>
                  <label className="field">
                    <span>{t('username')}</span>
                    <input value={data.account.username || ''} disabled />
                  </label>
                  <label className="field">
                    <span>{t('displayName')}</span>
                    <input
                      value={profileName ?? data.account.displayName ?? ''}
                      onChange={e => setProfileName(e.target.value)}
                      maxLength={64}
                    />
                  </label>
                  <div className="form-actions">
                    <button type="submit" className="button primary" disabled={busy}>{t('saveProfile')}</button>
                    <Link className="button" href="/workspace/ssh-keys">{t('sshKeys')}</Link>
                  </div>
                </form>
              </section>

              <section className="panel">
                <div className="panel-head">
                  <h2>{t('changePassword')}</h2>
                </div>
                <form className="ws-form" onSubmit={e => void savePassword(e)}>
                  <label className="field">
                    <span>{t('currentPassword')}</span>
                    <input type="password" value={curPw} onChange={e => setCurPw(e.target.value)} autoComplete="current-password" required />
                  </label>
                  <label className="field">
                    <span>{t('newPassword')}</span>
                    <input type="password" value={newPw} onChange={e => setNewPw(e.target.value)} autoComplete="new-password" minLength={10} required />
                  </label>
                  <label className="field">
                    <span>{t('confirmPassword')}</span>
                    <input type="password" value={confirmPw} onChange={e => setConfirmPw(e.target.value)} autoComplete="new-password" minLength={10} required />
                  </label>
                  <div className="form-actions">
                    <button type="submit" className="button primary" disabled={busy}>{t('changePassword')}</button>
                  </div>
                </form>
              </section>
            </>
          ) : (
            <section className="panel">
              <div className="panel-head">
                <h2>{t('tabMyAccount')}</h2>
              </div>
              <dl className="facts">
                <div><dt>{t('name')}</dt><dd><code>{data.account.token}</code></dd></div>
                <div><dt>{t('expires')}</dt><dd>{data.account.expires}</dd></div>
              </dl>
            </section>
          )}
        </div>
      )}

      {/* Invite Member Modal */}
      <Modal open={!!inviteModal} title={t('inviteMember')} onClose={() => setInviteModal(null)}>
        {inviteModal && (
          <form className="ws-form" onSubmit={e => void submitInvite(e)}>
            <label className="field">
              <span>{t('role')}</span>
              <select value={inviteModal.role} onChange={e => setInviteModal({ ...inviteModal, role: e.target.value })}>
                {data.roles.map(r => <option key={r.Value} value={r.Value}>{r.Label}</option>)}
              </select>
            </label>
            <label className="field">
              <span>{t('note')}</span>
              <input value={inviteModal.note} onChange={e => setInviteModal({ ...inviteModal, note: e.target.value })} />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setInviteModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('inviteMember')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Edit Member Modal */}
      <Modal open={!!userEditModal} title={userEditModal?.username || ''} onClose={() => setUserEditModal(null)}>
        {userEditModal && (
          <form className="ws-form" onSubmit={e => void submitUserEdit(e)}>
            <label className="field">
              <span>{t('role')}</span>
              <select value={userEditModal.role} onChange={e => setUserEditModal({ ...userEditModal, role: e.target.value })}>
                {data.roles.map(r => <option key={r.Value} value={r.Value}>{r.Label}</option>)}
              </select>
            </label>
            <label className="field">
              <span>{t('feishuOpenId')}</span>
              <input
                value={userEditModal.feishuOpenId}
                onChange={e => setUserEditModal({ ...userEditModal, feishuOpenId: e.target.value })}
                placeholder="ou_..."
              />
            </label>
            {!userEditModal.self && (
              <label className="choice">
                <input
                  type="checkbox"
                  checked={userEditModal.disabled}
                  onChange={e => setUserEditModal({ ...userEditModal, disabled: e.target.checked })}
                />
                <span>{t('disableAccount')}</span>
              </label>
            )}
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setUserEditModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Create / Edit Agent Modal */}
      <Modal
        open={!!agentModal}
        title={agentModal?.edit ? `${t('edit')}: ${agentModal.name}` : t('createAgent')}
        wide
        onClose={() => setAgentModal(null)}
      >
        {agentModal && (
          <form className="ws-form" onSubmit={e => void submitAgentForm(e)}>
            {!agentModal.edit && (
              <div className="form-grid">
                <label className="field">
                  <span>{t('name')}</span>
                  <input
                    value={agentModal.name}
                    onChange={e => setAgentModal({ ...agentModal, name: e.target.value })}
                    placeholder="claude-oncall"
                    required
                  />
                </label>
                {data.owners?.length ? (
                  <label className="field">
                    <span>{t('owner')}</span>
                    <select value={agentModal.owner} onChange={e => setAgentModal({ ...agentModal, owner: e.target.value })}>
                      {data.owners.map(o => <option key={o.Value} value={o.Value}>{o.Label}</option>)}
                    </select>
                  </label>
                ) : null}
              </div>
            )}
            <div className="form-grid">
              <label className="field">
                <span>{t('preset')}</span>
                <select value={agentModal.preset} onChange={e => setAgentModal({ ...agentModal, preset: e.target.value })}>
                  {data.presets.map(p => <option key={p.Value} value={p.Value}>{p.Label}</option>)}
                </select>
              </label>
              {!agentModal.edit && (
                <label className="field">
                  <span>{t('expires')}</span>
                  <select value={agentModal.expires} onChange={e => setAgentModal({ ...agentModal, expires: e.target.value })}>
                    {data.expiries.map(ex => <option key={ex.Value} value={ex.Value}>{ex.Label}</option>)}
                  </select>
                </label>
              )}
            </div>
            {agentModal.preset === 'custom' && data.canCustom && (
              <fieldset>
                <legend>{t('customScopes')}</legend>
                {data.scopes.map(sc => (
                  <label key={sc.Value} className="choice">
                    <input
                      type="checkbox"
                      checked={agentModal.scopes.includes(sc.Value)}
                      onChange={e => {
                        const next = e.target.checked
                          ? [...agentModal.scopes, sc.Value]
                          : agentModal.scopes.filter(x => x !== sc.Value)
                        setAgentModal({ ...agentModal, scopes: next })
                      }}
                    />
                    <span><code>{sc.Value}</code></span>
                  </label>
                ))}
              </fieldset>
            )}
            <label className="field">
              <span>{t('machineScope')}</span>
              <select
                value={agentModal.machineAccess}
                onChange={e => setAgentModal({ ...agentModal, machineAccess: e.target.value as 'all' | 'named' })}
              >
                <option value="all">{t('allMachines')}</option>
                <option value="named">{t('namedMachines')}</option>
              </select>
            </label>
            {agentModal.machineAccess === 'named' && data.machines.length > 0 && (
              <fieldset>
                <legend>{t('machines')}</legend>
                {data.machines.map(mName => (
                  <label key={mName} className="choice">
                    <input
                      type="checkbox"
                      checked={agentModal.machines.includes(mName)}
                      onChange={e => {
                        const next = e.target.checked
                          ? [...agentModal.machines, mName]
                          : agentModal.machines.filter(x => x !== mName)
                        setAgentModal({ ...agentModal, machines: next })
                      }}
                    />
                    <span>{mName}</span>
                  </label>
                ))}
              </fieldset>
            )}
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setAgentModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Inspect Agent Modal */}
      <Modal open={!!inspectAgent} title={inspectAgent ? `Agent: ${inspectAgent.name}` : ''} wide onClose={() => setInspectAgent(null)}>
        {inspectAgent && (
          <div className="ws-form">
            <div className="pill-row">
              {inspectAgent.scopes.map(sc => <code key={sc} className="scope-pill">{sc}</code>)}
            </div>
            {inspectAgent.grants.length > 0 && (
              <div>
                <h3>{t('oauthGrants')}</h3>
                <ul className="plain-stack">
                  {inspectAgent.grants.map(g => (
                    <li key={g.id} className="inline-between">
                      <span><strong>{g.client_name || g.client_id}</strong> · {g.created}</span>
                      <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void revokeGrant(inspectAgent.name, g.id)}>
                        {t('revoke')}
                      </button>
                    </li>
                  ))}
                </ul>
              </div>
            )}
            <CopyBlock title="Claude Code" code={data.claudeMcpCmd} copyLabel={t('copy')} copiedLabel={t('copied')} />
            <CopyBlock title="Codex" code={data.codexMcpCmd} copyLabel={t('copy')} copiedLabel={t('copied')} />
          </div>
        )}
      </Modal>

      {/* Enroll Node Token Modal */}
      <Modal open={!!enrollModal} title={t('issueToken')} onClose={() => setEnrollModal(null)}>
        {enrollModal && (
          <form className="ws-form" onSubmit={e => void submitEnroll(e)}>
            <label className="field">
              <span>{t('nodeKind')}</span>
              <select value={enrollModal.kind} onChange={e => setEnrollModal({ ...enrollModal, kind: e.target.value })}>
                <option value="probe">{t('nodeProbe')}</option>
                <option value="host">{t('nodeHost')}</option>
                <option value="heartbeat">{t('nodeHeartbeat')}</option>
                <option value="rules">{t('nodeRules')}</option>
              </select>
            </label>
            {enrollModal.kind !== 'rules' && (
              <label className="field">
                <span>{t('subject')}</span>
                <input
                  value={enrollModal.subject}
                  onChange={e => setEnrollModal({ ...enrollModal, subject: e.target.value })}
                  placeholder={enrollModal.kind === 'probe' ? 'hk-bgp' : 'edge-01'}
                  required
                />
              </label>
            )}
            <label className="choice">
              <input
                type="checkbox"
                checked={enrollModal.rotate}
                onChange={e => setEnrollModal({ ...enrollModal, rotate: e.target.checked })}
              />
              <span>{t('rotateNodeToken')}</span>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setEnrollModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('issueToken')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Claim Legacy Token Modal */}
      <Modal open={!!claimModal} title={t('claimToken')} onClose={() => setClaimModal(null)}>
        {claimModal && (
          <form className="ws-form" onSubmit={e => void submitClaim(e)}>
            <label className="field">
              <span>{t('owner')}</span>
              <select value={claimModal.owner} onChange={e => setClaimModal({ ...claimModal, owner: e.target.value })}>
                {(data.owners || []).map(o => <option key={o.Value} value={o.Value}>{o.Label}</option>)}
              </select>
            </label>
            <label className="field">
              <span>{t('name')}</span>
              <input value={claimModal.agent} onChange={e => setClaimModal({ ...claimModal, agent: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('preset')}</span>
              <select value={claimModal.preset} onChange={e => setClaimModal({ ...claimModal, preset: e.target.value })}>
                {data.presets.filter(p => p.Value !== 'custom').map(p => <option key={p.Value} value={p.Value}>{p.Label}</option>)}
              </select>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setClaimModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('claimToken')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* One-Time Secret Display Modal */}
      <Modal open={!!secretModal} title={t('oneTimeSecret')} wide onClose={() => setSecretModal(null)}>
        {secretModal && (
          <div className="ws-form">
            <CopyBlock
              title={secretModal.title}
              label={secretModal.label}
              code={secretModal.code}
              copyLabel={t('copy')}
              copiedLabel={t('copied')}
            />
            <div className="modal-actions">
              <button type="button" className="button primary" onClick={() => setSecretModal(null)}>{t('close')}</button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}

export function CredentialsView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const tab = params.get('tab') || 'vault'
  const [rev, setRev] = useState(0)
  const resource = useResource<CredentialsData>('/credentials', rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [toastMsg, setToastMsg] = useState('')
  const [secretModal, setSecretModal] = useState<{ title: string; label?: string; code: string } | null>(null)
  const [credModal, setCredModal] = useState<{
    editId?: string
    version?: number
    name: string
    kind: string
    vault: string
    username: string
    url: string
    endpoint: string
    method: string
    headerName: string
    policy: string
    note: string
    value: string
  } | null>(null)
  const [grantModal, setGrantModal] = useState<{
    cred: CredentialItem
    agent: string
    mode: string
    hours: number
  } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  function switchTab(next: string) {
    navigate(next === 'vault' ? '/workspace/credentials' : `/workspace/credentials?tab=${encodeURIComponent(next)}`)
  }

  function kindLabel(kind?: string): string {
    switch (kind) {
      case 'api': return t('kindApi')
      case 'token': return t('kindToken')
      case 'ssh': return t('kindSsh')
      case 'database': return t('kindDatabase')
      case 'note': return t('kindNote')
      default: return t('kindPassword')
    }
  }

  function policyLabel(policy?: string): string {
    if (policy === 'read') return t('policyRead')
    if (policy === 'use') return t('policyUse')
    return t('policyNever')
  }

  async function revealCredential(c: CredentialItem) {
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<{ value: string }>('POST', `/credentials/${encodeURIComponent(c.id)}/reveal`, csrf)
      const meta = [c.username, c.endpoint || c.url].filter(Boolean).join(' · ')
      setSecretModal({ title: c.name, label: meta || undefined, code: res.value })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function testEndpoint(id: string) {
    setBusy(true)
    setErrMsg('')
    setToastMsg('')
    try {
      const res = await mutate<{ status_code: number }>('POST', `/credentials/${encodeURIComponent(id)}/test`, csrf)
      setToastMsg(`HTTP ${res.status_code}`)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function saveCredential(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!credModal) return
    setBusy(true)
    setErrMsg('')
    try {
      if (credModal.editId) {
        const body: Record<string, unknown> = {
          version: credModal.version,
          name: credModal.name.trim(),
          vault: credModal.vault.trim(),
          username: credModal.username.trim(),
          url: credModal.url.trim(),
          endpoint: credModal.kind === 'api' ? credModal.endpoint.trim() : '',
          method: credModal.kind === 'api' ? credModal.method : '',
          header_name: credModal.kind === 'api' ? credModal.headerName.trim() : '',
          policy: credModal.policy,
          note: credModal.note.trim(),
        }
        if (credModal.value !== '') body.value = credModal.value
        await mutate('PATCH', `/credentials/${encodeURIComponent(credModal.editId)}`, csrf, body)
      } else {
        await mutate('POST', '/credentials', csrf, {
          name: credModal.name.trim(),
          kind: credModal.kind,
          vault: credModal.vault.trim() || 'default',
          username: credModal.username.trim(),
          url: credModal.url.trim(),
          endpoint: credModal.kind === 'api' ? credModal.endpoint.trim() : '',
          method: credModal.kind === 'api' ? credModal.method : '',
          header_name: credModal.kind === 'api' ? credModal.headerName.trim() : '',
          policy: credModal.policy,
          note: credModal.note.trim(),
          value: credModal.value,
        })
      }
      setCredModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function removeCredential(c: CredentialItem) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('DELETE', `/credentials/${encodeURIComponent(c.id)}`, csrf, { version: c.version })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function submitGrant(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!grantModal) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', `/credentials/${encodeURIComponent(grantModal.cred.id)}/grants`, csrf, {
        version: grantModal.cred.version,
        agent: grantModal.agent,
        mode: grantModal.mode,
        hours: grantModal.hours,
      })
      setGrantModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function revokeGrant(c: CredentialItem, agent: string) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate(
        'DELETE',
        `/credentials/${encodeURIComponent(c.id)}/grants/${encodeURIComponent(agent)}`,
        csrf,
        { version: c.version },
      )
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={t('credentials')}
        actions={
          tab === 'vault' && (
            <button
              type="button"
              className="button primary"
              onClick={() => {
                setErrMsg('')
                setCredModal({
                  name: '',
                  kind: 'password',
                  vault: 'default',
                  username: '',
                  url: '',
                  endpoint: '',
                  method: 'GET',
                  headerName: 'Authorization',
                  policy: 'never',
                  note: '',
                  value: '',
                })
              }}
            >
              <Icon name="plus" size="xs" />
              <span>{t('addCredential')}</span>
            </button>
          )
        }
      />

      <Tabs
        active={tab}
        onChange={switchTab}
        ariaLabel={t('credentials')}
        tabs={[
          { id: 'vault', label: t('tabVault'), icon: 'shield', count: data.credentials.length },
          { id: 'history', label: t('tabAccessLog'), icon: 'history', count: data.history.length },
        ]}
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}
      {toastMsg && <div className="operation-result" role="status">{toastMsg}</div>}

      {tab === 'vault' ? (
        data.credentials.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('kind')}</th>
                    <th scope="col">{t('vault')}</th>
                    <th scope="col">{t('agentPolicy')}</th>
                    <th scope="col">{t('delegatedAgents')}</th>
                    <th scope="col">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.credentials.map(c => {
                    const effectiveKind = c.kind || (c.endpoint ? 'api' : 'password')
                    const effectivePol = c.policy || (effectiveKind === 'api' ? 'use' : 'never')
                    const subMeta = [c.username, c.endpoint || c.url].filter(Boolean).join(' · ')
                    return (
                      <tr key={c.id}>
                        <td>
                          <strong>{c.name}</strong>
                          {subMeta && <span className="row-sub">{subMeta}</span>}
                        </td>
                        <td><code className="mono-chip">{kindLabel(effectiveKind)}</code></td>
                        <td><code>{c.vault || 'default'}</code></td>
                        <td>
                          <Signal tone={effectivePol === 'never' ? '' : effectivePol === 'read' ? 'warning' : 'info'}>
                            {policyLabel(effectivePol)}
                          </Signal>
                        </td>
                        <td>
                          {c.grants?.length ? (
                            <div className="pill-row">
                              {c.grants.map(g => (
                                <button
                                  key={g.agent}
                                  type="button"
                                  className="mono-chip"
                                  title={t('revoke')}
                                  onClick={() => void revokeGrant(c, g.agent)}
                                >
                                  {`${g.agent} (${g.mode || 'use'}) ×`}
                                </button>
                              ))}
                            </div>
                          ) : <span className="muted-dash">—</span>}
                        </td>
                        <td>
                          <div className="row-btns">
                            <button type="button" className="button btn-sm" disabled={busy} onClick={() => void revealCredential(c)}>
                              {t('revealSecret')}
                            </button>
                            {c.endpoint && (
                              <button type="button" className="button btn-sm" disabled={busy} onClick={() => void testEndpoint(c.id)}>
                                {t('testEndpoint')}
                              </button>
                            )}
                            {effectivePol !== 'never' && data.agentChoices.length > 0 && (
                              <button
                                type="button"
                                className="button btn-sm"
                                onClick={() => {
                                  setErrMsg('')
                                  setGrantModal({
                                    cred: c,
                                    agent: data.agentChoices[0],
                                    mode: effectivePol === 'read' ? 'read' : 'use',
                                    hours: 24,
                                  })
                                }}
                              >
                                {t('grantAgent')}
                              </button>
                            )}
                            <button
                              type="button"
                              className="button btn-sm"
                              onClick={() => {
                                setErrMsg('')
                                setCredModal({
                                  editId: c.id,
                                  version: c.version,
                                  name: c.name,
                                  kind: effectiveKind,
                                  vault: c.vault || 'default',
                                  username: c.username || '',
                                  url: c.url || '',
                                  endpoint: c.endpoint || '',
                                  method: c.method || 'GET',
                                  headerName: c.header_name || 'Authorization',
                                  policy: effectivePol,
                                  note: c.note || '',
                                  value: '',
                                })
                              }}
                            >
                              {t('edit')}
                            </button>
                            <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void removeCredential(c)}>
                              {t('delete')}
                            </button>
                          </div>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="shield">{t('noCredentials')}</Empty>
      ) : (
        data.history.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('time')}</th>
                    <th scope="col">{t('actor')}</th>
                    <th scope="col">{t('action')}</th>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('via')}</th>
                    <th scope="col">{t('detail')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.history.map((h, i) => (
                    <tr key={`${h.objectId}-${i}`}>
                      <td className="cell-when">{h.time}</td>
                      <td>
                        <strong>{h.actor}</strong>
                        {h.onBehalf && <span className="row-sub">{h.onBehalf}</span>}
                      </td>
                      <td>{h.action}</td>
                      <td>{h.objectName || <code>{h.objectId.slice(0, 8)}</code>}</td>
                      <td>{h.via}</td>
                      <td>{h.detail || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="history">{t('noMatches')}</Empty>
      )}

      {/* Add / Edit Credential Modal */}
      <Modal
        open={!!credModal}
        title={credModal?.editId ? t('editCredential') : t('addCredential')}
        wide
        onClose={() => setCredModal(null)}
      >
        {credModal && (
          <form className="ws-form" onSubmit={e => void saveCredential(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input
                  value={credModal.name}
                  onChange={e => setCredModal({ ...credModal, name: e.target.value })}
                  required
                />
              </label>
              <label className="field">
                <span>{t('kind')}</span>
                <select
                  value={credModal.kind}
                  disabled={!!credModal.editId}
                  onChange={e => {
                    const nextKind = e.target.value
                    const nextPol = nextKind === 'api' ? 'use' : credModal.policy === 'use' ? 'never' : credModal.policy
                    setCredModal({ ...credModal, kind: nextKind, policy: nextPol })
                  }}
                >
                  <option value="password">{t('kindPassword')}</option>
                  <option value="api">{t('kindApi')}</option>
                  <option value="token">{t('kindToken')}</option>
                  <option value="ssh">{t('kindSsh')}</option>
                  <option value="database">{t('kindDatabase')}</option>
                  <option value="note">{t('kindNote')}</option>
                </select>
              </label>
            </div>

            <div className="form-grid">
              <label className="field">
                <span>{t('vault')}</span>
                <input
                  value={credModal.vault}
                  onChange={e => setCredModal({ ...credModal, vault: e.target.value })}
                  placeholder="default"
                />
              </label>
              <label className="field">
                <span>{t('agentPolicy')}</span>
                <select
                  value={credModal.policy}
                  onChange={e => setCredModal({ ...credModal, policy: e.target.value })}
                >
                  <option value="never">{t('policyNever')}</option>
                  {(credModal.kind === 'api' || credModal.endpoint !== '') && (
                    <option value="use">{t('policyUse')}</option>
                  )}
                  <option value="read">{t('policyRead')}</option>
                </select>
              </label>
            </div>

            {credModal.kind === 'api' ? (
              <div className="form-grid">
                <label className="field">
                  <span>{t('httpsEndpoint')}</span>
                  <input
                    type="url"
                    value={credModal.endpoint}
                    onChange={e => setCredModal({ ...credModal, endpoint: e.target.value })}
                    placeholder="https://api.example.com/v1/status"
                    required
                  />
                </label>
                <label className="field">
                  <span>{t('httpMethod')}</span>
                  <select value={credModal.method} onChange={e => setCredModal({ ...credModal, method: e.target.value })}>
                    <option value="GET">GET</option>
                    <option value="POST">POST</option>
                    <option value="HEAD">HEAD</option>
                  </select>
                </label>
                <label className="field">
                  <span>{t('headerName')}</span>
                  <input
                    value={credModal.headerName}
                    onChange={e => setCredModal({ ...credModal, headerName: e.target.value })}
                    placeholder="Authorization"
                  />
                </label>
              </div>
            ) : (
              <div className="form-grid">
                <label className="field">
                  <span>{t('username')}</span>
                  <input value={credModal.username} onChange={e => setCredModal({ ...credModal, username: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t('url')}</span>
                  <input value={credModal.url} onChange={e => setCredModal({ ...credModal, url: e.target.value })} placeholder="https://example.com" />
                </label>
              </div>
            )}

            <label className="field">
              <span>{credModal.editId ? t('newSecretValue') : t('secretValue')}</span>
              {credModal.kind === 'ssh' || credModal.kind === 'note' ? (
                <textarea
                  className="mono-textarea"
                  rows={4}
                  value={credModal.value}
                  onChange={e => setCredModal({ ...credModal, value: e.target.value })}
                  spellCheck={false}
                  required={!credModal.editId}
                />
              ) : (
                <input
                  type="password"
                  value={credModal.value}
                  onChange={e => setCredModal({ ...credModal, value: e.target.value })}
                  autoComplete="new-password"
                  required={!credModal.editId}
                />
              )}
            </label>

            <label className="field">
              <span>{t('note')}</span>
              <input value={credModal.note} onChange={e => setCredModal({ ...credModal, note: e.target.value })} />
            </label>

            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setCredModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Grant Agent Modal */}
      <Modal open={!!grantModal} title={t('grantAgent')} onClose={() => setGrantModal(null)}>
        {grantModal && (
          <form className="ws-form" onSubmit={e => void submitGrant(e)}>
            <label className="field">
              <span>{t('delegatedAgents')}</span>
              <select value={grantModal.agent} onChange={e => setGrantModal({ ...grantModal, agent: e.target.value })}>
                {data.agentChoices.map(ag => <option key={ag} value={ag}>{ag}</option>)}
              </select>
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('grantMode')}</span>
                <select value={grantModal.mode} onChange={e => setGrantModal({ ...grantModal, mode: e.target.value })}>
                  {Boolean(grantModal.cred.endpoint) && <option value="use">{t('modeUse')}</option>}
                  {grantModal.cred.policy === 'read' && <option value="read">{t('modeRead')}</option>}
                </select>
              </label>
              <label className="field">
                <span>{t('hours')}</span>
                <input
                  type="number"
                  min={1}
                  max={8760}
                  value={grantModal.hours}
                  onChange={e => setGrantModal({ ...grantModal, hours: Number(e.target.value) || 24 })}
                  required
                />
              </label>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setGrantModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('grantAgent')}</button>
            </div>
          </form>
        )}
      </Modal>

      <Modal open={!!secretModal} title={secretModal?.title || t('secretValue')} wide onClose={() => setSecretModal(null)}>
        {secretModal && (
          <div className="ws-form">
            <CopyBlock
              title={secretModal.title}
              label={secretModal.label}
              code={secretModal.code}
              copyLabel={t('copy')}
              copiedLabel={t('copied')}
            />
            <div className="modal-actions">
              <button type="button" className="button primary" onClick={() => setSecretModal(null)}>{t('close')}</button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}
