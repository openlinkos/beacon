import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import type { Label, ListMeta, Tone } from './api'
import { APIError, mutate } from './api'
import { CopyBlock, Empty, Loading, Modal, PageHeading, PagerBar, Signal, Tabs } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

type AuditData = {
  entries: {
    time: string
    actor: string
    via: string
    action: string
    actionCode: string
    target: string
    detail: string
  }[]
  list: ListMeta
}

type ChangesData = {
  changes: {
    Time: string
    Source: string
    Kind: string
    Service: string
    Machine: string
    Summary: string
    Href: string
    PostedBy: string
  }[]
  list: ListMeta
}

type ConfigVersionRow = {
  version: number
  time: string
  who: string
  via: string
  action: string
  reverts?: number
  note?: string
  summary: string
}

type ConfigHistoryData = {
  versions: ConfigVersionRow[]
  nextBefore: number
  canRevert: boolean
}

type ConfigDiffData = {
  change: ConfigVersionRow
  items: {
    kind: string
    kindLabel: string
    key: string
    op: string
    opLabel: string
    lines: { Text: string; Tone: Tone }[]
  }[]
  canRevert: boolean
}

export function AuditView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const tab = params.get('tab') || 'audit'
  const cleanParams = new URLSearchParams(query)
  cleanParams.delete('tab')
  const qs = cleanParams.toString() ? `?${cleanParams.toString()}` : ''

  const [rev, setRev] = useState(0)
  const auditRes = useResource<AuditData>(tab === 'audit' ? `/audit${qs}` : '/session', rev)
  const changesRes = useResource<ChangesData>(tab === 'changes' ? `/changes${qs}` : '/session', rev)
  const versionsRes = useResource<ConfigHistoryData>(tab === 'versions' ? '/config/history' : '/session', rev)

  const [diffVersion, setDiffVersion] = useState<number>(0)
  const diffRes = useResource<ConfigDiffData>(diffVersion > 0 ? `/config/history/${diffVersion}` : '/session', rev)
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')

  function switchTab(next: string) {
    navigate(next === 'audit' ? '/workspace/audit' : `/workspace/audit?tab=${encodeURIComponent(next)}`)
  }

  function onSearch(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const next = new URLSearchParams(query)
    next.delete('page')
    const val = String(new FormData(e.currentTarget).get('q') || '').trim()
    if (val) next.set('q', val)
    else next.delete('q')
    const s = next.toString()
    navigate('/workspace/audit' + (s ? `?${s}` : ''))
  }

  async function revertConfig(version: number) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', `/config/history/${version}/revert`, csrf, { note: `Revert #${version}` })
      setDiffVersion(0)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeading title={t('audit')} />
      <Tabs
        active={tab}
        onChange={switchTab}
        ariaLabel={t('audit')}
        tabs={[
          { id: 'audit', label: t('tabAuditLog'), icon: 'scroll-text' },
          { id: 'changes', label: t('tabDeployChanges'), icon: 'history' },
          { id: 'versions', label: t('tabConfigVersions'), icon: 'layers' },
        ]}
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}

      {tab === 'audit' && (
        auditRes.error ? <Empty icon="triangle-alert">{t('loadError')}</Empty>
        : !auditRes.data ? <Loading t={t} />
        : (
          <div className="list-stack">
            <div className="toolbar-row">
              <form className="search-bar" role="search" onSubmit={onSearch} key={auditRes.data.list.Query}>
                <div className="search-input-wrap">
                  <Icon name="search" size="xs" />
                  <input type="search" name="q" defaultValue={auditRes.data.list.Query} placeholder={t('search')} aria-label={t('search')} />
                </div>
                <button type="submit" className="button">{t('search')}</button>
              </form>
            </div>
            {auditRes.data.list.Facets?.length ? (
              <div className="facet-bar">
                {auditRes.data.list.Facets.map(f => (
                  <div className="facet-group" key={f.Title}>
                    <span className="facet-title">{f.Title}:</span>
                    {f.Values.slice(0, 6).map(v => (
                      <Link key={v.Href} href={v.Href} className={`facet-chip${v.On ? ' is-active' : ''}`}>
                        <span>{v.Label}</span>
                      </Link>
                    ))}
                  </div>
                ))}
              </div>
            ) : null}
            {auditRes.data.entries.length ? (
              <div className="panel table-panel">
                <div className="table-scroll">
                  <table className="resource-table">
                    <thead>
                      <tr>
                        <th scope="col">{t('time')}</th>
                        <th scope="col">{t('actor')}</th>
                        <th scope="col">{t('action')}</th>
                        <th scope="col">{t('target')}</th>
                        <th scope="col">{t('via')}</th>
                        <th scope="col">{t('detail')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {auditRes.data.entries.map((row, idx) => (
                        <tr key={idx}>
                          <td className="cell-when">{row.time}</td>
                          <td className="cell-nowrap"><strong>{row.actor}</strong></td>
                          <td className="cell-nowrap">{row.action}</td>
                          <td className="audit-target">{row.target ? <code title={row.target}>{row.target}</code> : '—'}</td>
                          <td className="cell-nowrap">{row.via}</td>
                          <td>{row.detail || '—'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            ) : <Empty icon="scroll-text">{t('noMatches')}</Empty>}
            <PagerBar list={auditRes.data.list} t={t} />
          </div>
        )
      )}

      {tab === 'changes' && (
        changesRes.error ? <Empty icon="triangle-alert">{t('loadError')}</Empty>
        : !changesRes.data ? <Loading t={t} />
        : (
          <div className="list-stack">
            <div className="toolbar-row">
              <form className="search-bar" role="search" onSubmit={onSearch} key={changesRes.data.list.Query}>
                <div className="search-input-wrap">
                  <Icon name="search" size="xs" />
                  <input type="search" name="q" defaultValue={changesRes.data.list.Query} placeholder={t('search')} aria-label={t('search')} />
                </div>
                <button type="submit" className="button">{t('search')}</button>
              </form>
            </div>
            {changesRes.data.changes.length ? (
              <div className="panel table-panel">
                <div className="table-scroll">
                  <table className="resource-table">
                    <thead>
                      <tr>
                        <th scope="col">{t('time')}</th>
                        <th scope="col">{t('kind')}</th>
                        <th scope="col">{t('service')}</th>
                        <th scope="col">{t('detail')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {changesRes.data.changes.map((c, idx) => (
                        <tr key={idx}>
                          <td className="cell-when">{c.Time}</td>
                          <td><code className="mono-chip">{c.Source}</code> {c.Kind}</td>
                          <td>{c.Service || c.Machine || '—'}</td>
                          <td>
                            {c.Href ? (
                              <a href={c.Href} target="_blank" rel="noopener">{c.Summary}</a>
                            ) : c.Summary}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            ) : <Empty icon="history">{t('noChanges')}</Empty>}
            <PagerBar list={changesRes.data.list} t={t} />
          </div>
        )
      )}

      {tab === 'versions' && (
        versionsRes.error ? <Empty icon="triangle-alert">{t('loadError')}</Empty>
        : !versionsRes.data ? <Loading t={t} />
        : versionsRes.data.versions.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('version')}</th>
                    <th scope="col">{t('time')}</th>
                    <th scope="col">{t('actor')}</th>
                    <th scope="col">{t('action')}</th>
                    <th scope="col">{t('detail')}</th>
                    <th scope="col">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {versionsRes.data.versions.map(v => (
                    <tr key={v.version}>
                      <td className="cell-nowrap"><code>#{v.version}</code></td>
                      <td className="cell-when">{v.time}</td>
                      <td className="cell-nowrap"><strong>{v.who}</strong> · {v.via}</td>
                      <td className="cell-nowrap">{v.action}</td>
                      <td>
                        <span>{v.summary}</span>
                        {v.note && <span className="row-sub">{v.note}</span>}
                      </td>
                      <td>
                        <div className="row-btns">
                          <button type="button" className="button btn-sm" onClick={() => setDiffVersion(v.version)}>
                            {t('viewDiff')}
                          </button>
                          {versionsRes.data?.canRevert && (
                            <button type="button" className="button btn-sm" disabled={busy} onClick={() => void revertConfig(v.version)}>
                              {t('revert')}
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
        ) : <Empty icon="layers">{t('noMatches')}</Empty>
      )}

      <Modal open={diffVersion > 0} title={`#${diffVersion}`} wide onClose={() => setDiffVersion(0)}>
        {diffVersion > 0 && diffRes.data ? (
          <div className="ws-form">
            {diffRes.data.items.map((it, idx) => (
              <div key={idx} className="diff-block">
                <div className="inline-between">
                  <strong>{`${it.opLabel} · ${it.kindLabel}: ${it.key}`}</strong>
                </div>
                <pre className="change-diff">
                  {it.lines.map((ln, lIdx) => (
                    <span key={lIdx} data-tone={ln.Tone || undefined}>{ln.Text}</span>
                  ))}
                </pre>
              </div>
            ))}
            <div className="modal-actions">
              {diffRes.data.canRevert && (
                <button type="button" className="button danger" disabled={busy} onClick={() => void revertConfig(diffVersion)}>
                  {t('revert')}
                </button>
              )}
              <button type="button" className="button primary" onClick={() => setDiffVersion(0)}>{t('close')}</button>
            </div>
          </div>
        ) : <Loading t={t} />}
      </Modal>
    </div>
  )
}

// ---- Database-Driven System Settings View

type EscalationPolicy = {
  channel: string
  buzz: string
  pushover: string
  bark: string
}

type WakeHookDef = {
  name: string
  kind: 'webhook' | 'github'
  severities: string[]
  service?: string
  resolved?: boolean
  resolved_after?: string
  reporter?: string
  url?: string
  repository?: string
  workflow?: string
  ref?: string
  api?: string
}

type RuntimeSettings = {
  public_url: string
  trusted_proxies: string[]
  language: string
  timezone: string
  routing: {
    group_by: string[]
    group_wait: string
    group_interval: string
    resolve_timeout: string
    routes: unknown[]
    inhibit: unknown[]
  }
  victoriametrics: { url: string; username: string }
  gateway: { exercise_target: string }
  storage: {
    audit: { checkpoint_interval: string; retention: string }
    incident_retention: string
  }
  ssh: {
    public_address: string
    source_addresses: string[]
    keep: string
    recordings: string
    recordings_s3: { endpoint: string; region: string; bucket: string }
  }
  links: { grafana_service: string; runbook: string }
  pages: { link_ttl: string }
  branding: { title: string; powered_by?: boolean }
  credentials: { allowed_hosts: string[] }
  oauth: { client_id_documents?: boolean }
  feishu: {
    domain: string
    callback: string
    chat_id: string
    on_call: { open_id: string; name: string }[]
    monthly_budget: number
    webhook_keyword: string
  }
  pushover: { retry: string; expire: string; api: string }
  escalation: Record<string, EscalationPolicy>
  ack_ttl: string
  agents: WakeHookDef[]
  changes: { keep: string }
}

type SettingsEnvelope = {
  view: {
    version: number
    settings: RuntimeSettings
    configured_secrets: {
      rules_token: boolean
      victoriametrics_password: boolean
      s3_access_key: boolean
      feishu_app: boolean
      feishu_callback_encryption: boolean
      feishu_group_bot: boolean
      feishu_group_bot_secret: boolean
      notification_webhook: boolean
      slack_webhook: boolean
      pushover: boolean
      bark: boolean
      healthchecks: boolean
      agent_secrets?: Record<string, { has_secret: boolean; header_names?: string[] }>
    }
  }
  canWrite: boolean
  isOwner: boolean
  drillActive: boolean
  drillEnds: string
  drillRun: unknown
}

function linesToArray(raw: string): string[] {
  return raw.split('\n').map(s => s.trim()).filter(Boolean)
}

export function SettingsView({
  query,
  csrf,
  onSessionChange,
  t,
}: {
  query: string
  csrf: string
  onSessionChange: () => void
  t: Label
}) {
  const params = new URLSearchParams(query)
  const tab = params.get('tab') || 'general'
  const [rev, setRev] = useState(0)
  const resource = useResource<SettingsEnvelope>('/settings', rev)

  const [draft, setDraft] = useState<RuntimeSettings | null>(null)
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [clearFlags, setClearFlags] = useState<Record<string, boolean>>({})
  const [hookSecrets, setHookSecrets] = useState<Record<string, { secret?: string; headers?: string }>>({})
  const [hookModal, setHookModal] = useState<{
    editIndex: number
    hook: WakeHookDef
    secret: string
    headers: string
  } | null>(null)
  const [rotatedToken, setRotatedToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [toastMsg, setToastMsg] = useState('')

  useEffect(() => {
    if (resource.data?.view?.settings) {
      setDraft( structuredClone(resource.data.view.settings) )
      setSecrets({})
      setClearFlags({})
      setHookSecrets({})
    }
  }, [resource.data])

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  if (!resource.data || !draft) return <Loading t={t} />

  const env = resource.data
  const configured = env.view.configured_secrets
  const canWrite = env.canWrite

  function switchTab(next: string) {
    setErrMsg('')
    setToastMsg('')
    navigate(next === 'general' ? '/workspace/settings' : `/workspace/settings?tab=${encodeURIComponent(next)}`)
  }

  function secretValue(key: string): string | undefined {
    if (clearFlags[key]) return ''
    if (secrets[key] && secrets[key].trim() !== '') return secrets[key].trim()
    return undefined
  }

  async function saveAll(nextSettings: RuntimeSettings = draft!, extraAgentSecrets = hookSecrets) {
    setBusy(true)
    setErrMsg('')
    setToastMsg('')
    try {
      const secPayload: Record<string, unknown> = {}
      const keys = [
        'victoriametrics_password',
        's3_access_key_id',
        's3_secret_access_key',
        'feishu_app_id',
        'feishu_app_secret',
        'feishu_verification_token',
        'feishu_encrypt_key',
        'feishu_webhook_url',
        'feishu_webhook_secret',
        'notification_webhook_url',
        'notification_webhook_secret',
        'slack_webhook_url',
        'pushover_user_key',
        'pushover_token',
        'bark_url',
        'healthchecks_bridge_url',
      ]
      for (const k of keys) {
        const v = secretValue(k)
        if (v !== undefined) secPayload[k] = v
      }
      if (Object.keys(extraAgentSecrets).length > 0) {
        secPayload.agent_secrets = extraAgentSecrets
      }
      await mutate('PUT', '/settings', csrf, {
        if_version: env.view.version,
        settings: nextSettings,
        secrets: Object.keys(secPayload).length > 0 ? secPayload : undefined,
      })
      setToastMsg(t('saved'))
      setRev(n => n + 1)
      onSessionChange()
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function rotateRules() {
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<{ rules_token: string }>('POST', '/settings/rules-token', csrf)
      setRotatedToken(res.rules_token)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function triggerDrill(duration: string) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', '/drill', csrf, { duration })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  function renderSecretField(label: string, key: string, isConfigured: boolean, placeholder = '') {
    return (
      <div className="field" key={key}>
        <div className="inline-between">
          <span>{label}</span>
          <Signal tone={isConfigured ? 'success' : ''}>{isConfigured ? t('configured') : t('notConfigured')}</Signal>
        </div>
        <input
          type="password"
          disabled={!canWrite || Boolean(clearFlags[key])}
          value={secrets[key] || ''}
          onChange={e => setSecrets({ ...secrets, [key]: e.target.value })}
          placeholder={placeholder}
          autoComplete="new-password"
        />
        {isConfigured && canWrite && (
          <label className="choice">
            <input
              type="checkbox"
              checked={Boolean(clearFlags[key])}
              onChange={e => setClearFlags({ ...clearFlags, [key]: e.target.checked })}
            />
            <span>{t('clearSecret')}</span>
          </label>
        )}
      </div>
    )
  }

  const severities: ('critical' | 'warning' | 'info')[] = ['critical', 'warning', 'info']

  return (
    <div className="page-stack">
      <PageHeading
        title={t('settings')}
        badge={<code className="mono-chip">{`v${env.view.version}`}</code>}
        actions={
          canWrite && tab !== 'drill' && (
            <button type="button" className="button primary" disabled={busy} onClick={() => void saveAll()}>
              <Icon name="check" size="xs" />
              <span>{t('save')}</span>
            </button>
          )
        }
      />

      <Tabs
        active={tab}
        onChange={switchTab}
        ariaLabel={t('settings')}
        tabs={[
          { id: 'general', label: t('tabGeneralSettings'), icon: 'sliders' },
          { id: 'routing', label: t('tabRoutingSettings'), icon: 'activity' },
          { id: 'notify', label: t('tabNotifySettings'), icon: 'bell' },
          { id: 'storage', label: t('tabStorageSettings'), icon: 'server' },
          { id: 'drill', label: t('tabDrill'), icon: 'shield-check' },
        ]}
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}
      {toastMsg && <div className="operation-result" role="status">{toastMsg}</div>}

      {tab === 'general' && (
        <div className="settings-grid">
          <section className="panel">
            <div className="panel-head"><h2>{t('tabGeneralSettings')}</h2></div>
            <div className="ws-form">
              <label className="field">
                <span>{t('publicUrl')}</span>
                <input
                  type="url"
                  disabled={!canWrite}
                  value={draft.public_url}
                  onChange={e => setDraft({ ...draft, public_url: e.target.value })}
                  placeholder="https://beacon.example.com"
                />
              </label>
              <div className="form-grid">
                <label className="field">
                  <span>{t('language')}</span>
                  <select
                    disabled={!canWrite}
                    value={draft.language}
                    onChange={e => setDraft({ ...draft, language: e.target.value })}
                  >
                    <option value="zh">{t('langZh')}</option>
                    <option value="en">{t('langEn')}</option>
                  </select>
                </label>
                <label className="field">
                  <span>{t('timezone')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.timezone}
                    onChange={e => setDraft({ ...draft, timezone: e.target.value })}
                    placeholder="Asia/Shanghai"
                  />
                </label>
              </div>
              <div className="form-grid">
                <label className="field">
                  <span>{t('brandTitle')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.branding.title}
                    onChange={e => setDraft({ ...draft, branding: { ...draft.branding, title: e.target.value } })}
                    placeholder="Beacon"
                  />
                </label>
                <label className="field">
                  <span>{t('shareLinkTtl')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.pages.link_ttl}
                    onChange={e => setDraft({ ...draft, pages: { ...draft.pages, link_ttl: e.target.value } })}
                    placeholder="720h"
                  />
                </label>
              </div>
              <label className="choice">
                <input
                  type="checkbox"
                  disabled={!canWrite}
                  checked={draft.branding.powered_by !== false}
                  onChange={e => setDraft({ ...draft, branding: { ...draft.branding, powered_by: e.target.checked } })}
                />
                <span>{t('poweredBy')}</span>
              </label>
              <label className="choice">
                <input
                  type="checkbox"
                  disabled={!canWrite}
                  checked={draft.oauth.client_id_documents !== false}
                  onChange={e => setDraft({ ...draft, oauth: { ...draft.oauth, client_id_documents: e.target.checked } })}
                />
                <span>{t('oauthClientDocs')}</span>
              </label>
              <label className="field">
                <span>{t('trustedProxies')}</span>
                <textarea
                  rows={3}
                  disabled={!canWrite}
                  value={(draft.trusted_proxies || []).join('\n')}
                  onChange={e => setDraft({ ...draft, trusted_proxies: linesToArray(e.target.value) })}
                  placeholder="10.0.0.0/8"
                />
              </label>
            </div>
          </section>

          <section className="panel">
            <div className="panel-head"><h2>{t('sshAndVm')}</h2></div>
            <div className="ws-form">
              <label className="field">
                <span>{t('sshPublicAddress')}</span>
                <input
                  disabled={!canWrite}
                  value={draft.ssh.public_address}
                  onChange={e => setDraft({ ...draft, ssh: { ...draft.ssh, public_address: e.target.value } })}
                  placeholder="ssh.example.com:17002"
                />
              </label>
              <label className="field">
                <span>{t('sshSourceCidrs')}</span>
                <textarea
                  rows={2}
                  disabled={!canWrite}
                  value={(draft.ssh.source_addresses || []).join('\n')}
                  onChange={e => setDraft({ ...draft, ssh: { ...draft.ssh, source_addresses: linesToArray(e.target.value) } })}
                  placeholder="203.0.113.0/24"
                />
              </label>
              <label className="field">
                <span>{t('vmUrl')}</span>
                <input
                  type="url"
                  disabled={!canWrite}
                  value={draft.victoriametrics.url}
                  onChange={e => setDraft({ ...draft, victoriametrics: { ...draft.victoriametrics, url: e.target.value } })}
                />
              </label>
              <label className="field">
                <span>{t('vmUsername')}</span>
                <input
                  disabled={!canWrite}
                  value={draft.victoriametrics.username}
                  onChange={e => setDraft({ ...draft, victoriametrics: { ...draft.victoriametrics, username: e.target.value } })}
                />
              </label>
              {renderSecretField(t('vmPassword'), 'victoriametrics_password', configured.victoriametrics_password)}
              <label className="field">
                <span>{t('allowedHosts')}</span>
                <textarea
                  rows={2}
                  disabled={!canWrite}
                  value={(draft.credentials.allowed_hosts || []).join('\n')}
                  onChange={e => setDraft({ ...draft, credentials: { allowed_hosts: linesToArray(e.target.value) } })}
                  placeholder="api.example.com"
                />
              </label>
              <div className="form-grid">
                <label className="field">
                  <span>{t('grafanaUrl')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.links.grafana_service}
                    onChange={e => setDraft({ ...draft, links: { ...draft.links, grafana_service: e.target.value } })}
                  />
                </label>
                <label className="field">
                  <span>{t('runbookUrl')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.links.runbook}
                    onChange={e => setDraft({ ...draft, links: { ...draft.links, runbook: e.target.value } })}
                  />
                </label>
              </div>
            </div>
          </section>
        </div>
      )}

      {tab === 'routing' && (
        <div className="list-stack">
          <section className="panel">
            <div className="panel-head"><h2>{t('tabRoutingSettings')}</h2></div>
            <div className="ws-form">
              <div className="form-grid">
                <label className="field">
                  <span>{t('groupBy')}</span>
                  <input
                    disabled={!canWrite}
                    value={(draft.routing.group_by || []).join(', ')}
                    onChange={e =>
                      setDraft({
                        ...draft,
                        routing: {
                          ...draft.routing,
                          group_by: e.target.value.split(',').map(s => s.trim()).filter(Boolean),
                        },
                      })
                    }
                  />
                </label>
                <label className="field">
                  <span>{t('ackTtl')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.ack_ttl}
                    onChange={e => setDraft({ ...draft, ack_ttl: e.target.value })}
                    placeholder="4h"
                  />
                </label>
              </div>
              <div className="form-grid">
                <label className="field">
                  <span>{t('groupWait')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.routing.group_wait}
                    onChange={e => setDraft({ ...draft, routing: { ...draft.routing, group_wait: e.target.value } })}
                    placeholder="30s"
                  />
                </label>
                <label className="field">
                  <span>{t('groupInterval')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.routing.group_interval}
                    onChange={e => setDraft({ ...draft, routing: { ...draft.routing, group_interval: e.target.value } })}
                    placeholder="2m"
                  />
                </label>
                <label className="field">
                  <span>{t('resolveTimeout')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.routing.resolve_timeout}
                    onChange={e => setDraft({ ...draft, routing: { ...draft.routing, resolve_timeout: e.target.value } })}
                    placeholder="5m"
                  />
                </label>
              </div>
            </div>
          </section>

          <section className="panel table-panel">
            <div className="panel-head"><h2>{t('escalationPolicy')}</h2></div>
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('severity')}</th>
                    <th scope="col">{t('primaryChannel')}</th>
                    <th scope="col">{t('feishuBuzzDelay')}</th>
                    <th scope="col">{t('pushoverDelay')}</th>
                    <th scope="col">{t('barkDelay')}</th>
                  </tr>
                </thead>
                <tbody>
                  {severities.map(sev => {
                    const pol = draft.escalation?.[sev] || { channel: 'none', buzz: '0s', pushover: '0s', bark: '0s' }
                    const updatePol = (patch: Partial<EscalationPolicy>) => {
                      setDraft({
                        ...draft,
                        escalation: { ...draft.escalation, [sev]: { ...pol, ...patch } },
                      })
                    }
                    return (
                      <tr key={sev}>
                        <td>
                          <strong>
                            {sev === 'critical' ? t('severityCritical') : sev === 'warning' ? t('severityWarning') : t('severityInfo')}
                          </strong>
                        </td>
                        <td>
                          <select disabled={!canWrite} value={pol.channel} onChange={e => updatePol({ channel: e.target.value })}>
                            <option value="none">{t('channelNone')}</option>
                            <option value="app">{t('feishuApp')}</option>
                            <option value="webhook">{t('feishuGroupBot')}</option>
                            <option value="slack">{t('slackWebhook')}</option>
                            <option value="notification_webhook">{t('signedWebhook')}</option>
                          </select>
                        </td>
                        <td>
                          <input disabled={!canWrite} value={pol.buzz} onChange={e => updatePol({ buzz: e.target.value })} placeholder="0s" />
                        </td>
                        <td>
                          <input disabled={!canWrite} value={pol.pushover} onChange={e => updatePol({ pushover: e.target.value })} placeholder="0s" />
                        </td>
                        <td>
                          <input disabled={!canWrite} value={pol.bark} onChange={e => updatePol({ bark: e.target.value })} placeholder="0s" />
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </section>
        </div>
      )}

      {tab === 'notify' && (
        <div className="list-stack">
          <div className="settings-grid">
            {/* Feishu App */}
            <section className="panel">
              <div className="panel-head">
                <h2>{t('feishuApp')}</h2>
                <Signal tone={configured.feishu_app ? 'success' : ''}>
                  {configured.feishu_app ? t('configured') : t('notConfigured')}
                </Signal>
              </div>
              <div className="ws-form">
                <div className="form-grid">
                  <label className="field">
                    <span>{t('feishuDomain')}</span>
                    <select
                      disabled={!canWrite}
                      value={draft.feishu.domain}
                      onChange={e => setDraft({ ...draft, feishu: { ...draft.feishu, domain: e.target.value } })}
                    >
                      <option value="feishu">{t('feishuCn')}</option>
                      <option value="lark">{t('feishuLark')}</option>
                    </select>
                  </label>
                  <label className="field">
                    <span>{t('feishuCallback')}</span>
                    <select
                      disabled={!canWrite}
                      value={draft.feishu.callback}
                      onChange={e => setDraft({ ...draft, feishu: { ...draft.feishu, callback: e.target.value } })}
                    >
                      <option value="websocket">{t('cbWebsocket')}</option>
                      <option value="http">{t('cbHttp')}</option>
                    </select>
                  </label>
                </div>
                <div className="form-grid">
                  <label className="field">
                    <span>{t('feishuChatId')}</span>
                    <input
                      disabled={!canWrite}
                      value={draft.feishu.chat_id}
                      onChange={e => setDraft({ ...draft, feishu: { ...draft.feishu, chat_id: e.target.value } })}
                      placeholder="oc_..."
                    />
                  </label>
                  <label className="field">
                    <span>{t('monthlyBudget')}</span>
                    <input
                      type="number"
                      min={100}
                      disabled={!canWrite}
                      value={draft.feishu.monthly_budget}
                      onChange={e => setDraft({ ...draft, feishu: { ...draft.feishu, monthly_budget: Number(e.target.value) || 10000 } })}
                    />
                  </label>
                </div>
                {renderSecretField(t('feishuAppId'), 'feishu_app_id', configured.feishu_app)}
                {renderSecretField(t('feishuAppSecret'), 'feishu_app_secret', configured.feishu_app)}
                {draft.feishu.callback === 'http' && (
                  <>
                    {renderSecretField(t('verificationToken'), 'feishu_verification_token', configured.feishu_callback_encryption)}
                    {renderSecretField(t('encryptKey'), 'feishu_encrypt_key', configured.feishu_callback_encryption)}
                  </>
                )}
              </div>
            </section>

            {/* Webhooks & Push */}
            <section className="panel">
              <div className="panel-head"><h2>{t('notifications')}</h2></div>
              <div className="ws-form">
                {renderSecretField(t('feishuGroupBot') + ' URL', 'feishu_webhook_url', configured.feishu_group_bot, 'https://open.feishu.cn/open-apis/bot/v2/hook/...')}
                {renderSecretField(t('feishuGroupBot') + ' · ' + t('signingSecret'), 'feishu_webhook_secret', configured.feishu_group_bot_secret)}
                {renderSecretField(t('slackWebhook'), 'slack_webhook_url', configured.slack_webhook, 'https://hooks.slack.com/services/...')}
                {renderSecretField(t('signedWebhook') + ' URL', 'notification_webhook_url', configured.notification_webhook, 'https://ops.example.com/beacon/alerts')}
                {renderSecretField(t('signedWebhook') + ' · ' + t('signingSecret'), 'notification_webhook_secret', configured.notification_webhook)}
                {renderSecretField(t('pushoverUserKey'), 'pushover_user_key', configured.pushover)}
                {renderSecretField(t('pushoverApiToken'), 'pushover_token', configured.pushover)}
                {renderSecretField(t('bark') + ' URL', 'bark_url', configured.bark)}
                {renderSecretField(t('healthchecks') + ' URL', 'healthchecks_bridge_url', configured.healthchecks)}
              </div>
            </section>
          </div>

          {/* Agent Wake Hooks */}
          <section className="panel table-panel">
            <div className="panel-head">
              <h2>{t('wakeHooks')}</h2>
              {canWrite && (
                <button
                  type="button"
                  className="button btn-sm primary"
                  onClick={() => {
                    setErrMsg('')
                    setHookModal({
                      editIndex: -1,
                      hook: { name: '', kind: 'webhook', severities: ['critical'], resolved: true, url: 'https://' },
                      secret: '',
                      headers: '',
                    })
                  }}
                >
                  <Icon name="plus" size="xs" />
                  <span>{t('addWakeHook')}</span>
                </button>
              )}
            </div>
            {(draft.agents || []).length ? (
              <div className="table-scroll">
                <table className="resource-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('name')}</th>
                      <th scope="col">{t('kind')}</th>
                      <th scope="col">{t('target')}</th>
                      <th scope="col">{t('severity')}</th>
                      {canWrite && <th scope="col">{t('actions')}</th>}
                    </tr>
                  </thead>
                  <tbody>
                    {draft.agents.map((hk, idx) => (
                      <tr key={hk.name}>
                        <td><strong>{hk.name}</strong></td>
                        <td><code className="mono-chip">{hk.kind}</code></td>
                        <td><code>{hk.kind === 'github' ? `${hk.repository}:${hk.workflow}` : hk.url}</code></td>
                        <td>{(hk.severities || []).join(', ')}</td>
                        {canWrite && (
                          <td>
                            <div className="row-btns">
                              <button
                                type="button"
                                className="button btn-sm"
                                onClick={() => {
                                  setHookModal({
                                    editIndex: idx,
                                    hook: { ...hk },
                                    secret: hookSecrets[hk.name]?.secret || '',
                                    headers: hookSecrets[hk.name]?.headers || '',
                                  })
                                }}
                              >
                                {t('edit')}
                              </button>
                              <button
                                type="button"
                                className="button btn-sm danger"
                                disabled={busy}
                                onClick={() => {
                                  const nextHooks = draft.agents.filter((_, i) => i !== idx)
                                  setDraft({ ...draft, agents: nextHooks })
                                  void saveAll({ ...draft, agents: nextHooks })
                                }}
                              >
                                {t('delete')}
                              </button>
                            </div>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : <Empty icon="bot">{t('none')}</Empty>}
          </section>
        </div>
      )}

      {tab === 'storage' && (
        <div className="settings-grid">
          <section className="panel">
            <div className="panel-head"><h2>{t('tabStorageSettings')}</h2></div>
            <div className="ws-form">
              <div className="form-grid">
                <label className="field">
                  <span>{t('sshRetention')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.ssh.keep}
                    onChange={e => setDraft({ ...draft, ssh: { ...draft.ssh, keep: e.target.value } })}
                    placeholder="4320h"
                  />
                </label>
                <label className="field">
                  <span>{t('incidentRetention')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.storage.incident_retention}
                    onChange={e => setDraft({ ...draft, storage: { ...draft.storage, incident_retention: e.target.value } })}
                    placeholder="4320h"
                  />
                </label>
              </div>
              <div className="form-grid">
                <label className="field">
                  <span>{t('auditRetention')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.storage.audit.retention}
                    onChange={e =>
                      setDraft({
                        ...draft,
                        storage: { ...draft.storage, audit: { ...draft.storage.audit, retention: e.target.value } },
                      })
                    }
                    placeholder="8760h"
                  />
                </label>
                <label className="field">
                  <span>{t('checkpointInterval')}</span>
                  <input
                    disabled={!canWrite}
                    value={draft.storage.audit.checkpoint_interval}
                    onChange={e =>
                      setDraft({
                        ...draft,
                        storage: { ...draft.storage, audit: { ...draft.storage.audit, checkpoint_interval: e.target.value } },
                      })
                    }
                    placeholder="24h"
                  />
                </label>
              </div>
              <label className="field">
                <span>{t('changesRetention')}</span>
                <input
                  disabled={!canWrite}
                  value={draft.changes.keep}
                  onChange={e => setDraft({ ...draft, changes: { keep: e.target.value } })}
                  placeholder="720h"
                />
              </label>
            </div>
          </section>

          <section className="panel">
            <div className="panel-head"><h2>{t('s3Storage')}</h2></div>
            <div className="ws-form">
              <label className="field">
                <span>{t('kind')}</span>
                <select
                  disabled={!canWrite}
                  value={draft.ssh.recordings}
                  onChange={e => setDraft({ ...draft, ssh: { ...draft.ssh, recordings: e.target.value } })}
                >
                  <option value="dir">{t('localStorage')}</option>
                  <option value="s3">{t('s3Storage')}</option>
                </select>
              </label>
              {draft.ssh.recordings === 's3' && (
                <>
                  <label className="field">
                    <span>{t('httpsEndpoint')}</span>
                    <input
                      type="url"
                      disabled={!canWrite}
                      value={draft.ssh.recordings_s3.endpoint}
                      onChange={e =>
                        setDraft({
                          ...draft,
                          ssh: { ...draft.ssh, recordings_s3: { ...draft.ssh.recordings_s3, endpoint: e.target.value } },
                        })
                      }
                      placeholder="https://s3.example.com"
                    />
                  </label>
                  <div className="form-grid">
                    <label className="field">
                      <span>{t('region')}</span>
                      <input
                        disabled={!canWrite}
                        value={draft.ssh.recordings_s3.region}
                        onChange={e =>
                          setDraft({
                            ...draft,
                            ssh: { ...draft.ssh, recordings_s3: { ...draft.ssh.recordings_s3, region: e.target.value } },
                          })
                        }
                      />
                    </label>
                    <label className="field">
                      <span>{t('s3Bucket')}</span>
                      <input
                        disabled={!canWrite}
                        value={draft.ssh.recordings_s3.bucket}
                        onChange={e =>
                          setDraft({
                            ...draft,
                            ssh: { ...draft.ssh, recordings_s3: { ...draft.ssh.recordings_s3, bucket: e.target.value } },
                          })
                        }
                      />
                    </label>
                  </div>
                  {renderSecretField(t('s3AccessKeyId'), 's3_access_key_id', configured.s3_access_key)}
                  {renderSecretField(t('s3SecretAccessKey'), 's3_secret_access_key', configured.s3_access_key)}
                </>
              )}
              <hr className="divider" />
              <div className="inline-between">
                <div>
                  <strong>{t('ruleEngineToken')}</strong>
                </div>
                {env.isOwner && (
                  <button type="button" className="button" disabled={busy} onClick={() => void rotateRules()}>
                    {t('rotateRulesToken')}
                  </button>
                )}
              </div>
            </div>
          </section>
        </div>
      )}

      {tab === 'drill' && (
        <section className="panel">
          <div className="panel-head">
            <h2>{t('tabDrill')}</h2>
            <Signal tone={env.drillActive ? 'warning' : 'success'}>
              {env.drillActive ? `${t('drillActive')} (${env.drillEnds})` : t('drillIdle')}
            </Signal>
          </div>
          {env.isOwner && (
            <div className="form-actions">
              {env.drillActive ? (
                <button type="button" className="button danger" disabled={busy} onClick={() => void triggerDrill('off')}>
                  {t('stopDrill')}
                </button>
              ) : (
                <>
                  <button type="button" className="button primary" disabled={busy} onClick={() => void triggerDrill('5m')}>
                    {`${t('startDrill')} (5m)`}
                  </button>
                  <button type="button" className="button" disabled={busy} onClick={() => void triggerDrill('15m')}>
                    {`${t('startDrill')} (15m)`}
                  </button>
                </>
              )}
            </div>
          )}
          {Boolean(env.drillRun) && (
            <pre className="json-viewer">{JSON.stringify(env.drillRun, null, 2)}</pre>
          )}
        </section>
      )}

      {/* Wake Hook Add/Edit Modal */}
      <Modal
        open={!!hookModal}
        title={hookModal && hookModal.editIndex >= 0 ? t('editWakeHook') : t('addWakeHook')}
        wide
        onClose={() => setHookModal(null)}
      >
        {hookModal && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              const hk = hookModal.hook
              const nextAgents = [...(draft.agents || [])]
              if (hookModal.editIndex >= 0) nextAgents[hookModal.editIndex] = hk
              else nextAgents.push(hk)
              const nextHookSec = { ...hookSecrets }
              if (hookModal.secret.trim() || hookModal.headers.trim()) {
                nextHookSec[hk.name] = {
                  secret: hookModal.secret.trim() || undefined,
                  headers: hookModal.headers.trim() || undefined,
                }
              }
              setDraft({ ...draft, agents: nextAgents })
              setHookSecrets(nextHookSec)
              setHookModal(null)
              void saveAll({ ...draft, agents: nextAgents }, nextHookSec)
            }}
          >
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input
                  value={hookModal.hook.name}
                  disabled={hookModal.editIndex >= 0}
                  onChange={e => setHookModal({ ...hookModal, hook: { ...hookModal.hook, name: e.target.value } })}
                  placeholder="oncall-agent"
                  required
                />
              </label>
              <label className="field">
                <span>{t('kind')}</span>
                <select
                  value={hookModal.hook.kind}
                  onChange={e =>
                    setHookModal({
                      ...hookModal,
                      hook: { ...hookModal.hook, kind: e.target.value as 'webhook' | 'github' },
                    })
                  }
                >
                  <option value="webhook">{t('hookKindWebhook')}</option>
                  <option value="github">{t('hookKindGithub')}</option>
                </select>
              </label>
            </div>
            {hookModal.hook.kind === 'webhook' ? (
              <>
                <label className="field">
                  <span>URL</span>
                  <input
                    type="url"
                    value={hookModal.hook.url || ''}
                    onChange={e => setHookModal({ ...hookModal, hook: { ...hookModal.hook, url: e.target.value } })}
                    placeholder="https://agent.example.com/wake"
                    required
                  />
                </label>
                <label className="field">
                  <span>{t('signingSecret')}</span>
                  <input
                    type="password"
                    value={hookModal.secret}
                    onChange={e => setHookModal({ ...hookModal, secret: e.target.value })}
                    placeholder={hookModal.editIndex >= 0 ? '••••••••' : t('min24Chars')}
                  />
                </label>
                <label className="field">
                  <span>{t('customHeaders')}</span>
                  <textarea
                    rows={2}
                    value={hookModal.headers}
                    onChange={e => setHookModal({ ...hookModal, headers: e.target.value })}
                    placeholder="Authorization: Bearer ..."
                  />
                </label>
              </>
            ) : (
              <>
                <div className="form-grid">
                  <label className="field">
                    <span>{t('ghRepository')}</span>
                    <input
                      value={hookModal.hook.repository || ''}
                      onChange={e => setHookModal({ ...hookModal, hook: { ...hookModal.hook, repository: e.target.value } })}
                      placeholder="owner/repo"
                      required
                    />
                  </label>
                  <label className="field">
                    <span>{t('ghWorkflow')}</span>
                    <input
                      value={hookModal.hook.workflow || ''}
                      onChange={e => setHookModal({ ...hookModal, hook: { ...hookModal.hook, workflow: e.target.value } })}
                      placeholder="oncall.yml"
                      required
                    />
                  </label>
                </div>
                <label className="field">
                  <span>{t('signingSecret')}</span>
                  <input
                    type="password"
                    value={hookModal.secret}
                    onChange={e => setHookModal({ ...hookModal, secret: e.target.value })}
                    required={hookModal.editIndex < 0}
                  />
                </label>
              </>
            )}
            <label className="field">
              <span>{t('servicePattern')}</span>
              <input
                value={hookModal.hook.service || ''}
                onChange={e => setHookModal({ ...hookModal, hook: { ...hookModal.hook, service: e.target.value } })}
                placeholder=".*"
              />
            </label>
            <fieldset>
              <legend>{t('severity')}</legend>
              {severities.map(sev => (
                <label key={sev} className="choice">
                  <input
                    type="checkbox"
                    checked={(hookModal.hook.severities || []).includes(sev)}
                    onChange={e => {
                      const cur = hookModal.hook.severities || []
                      const next = e.target.checked ? [...cur, sev] : cur.filter(x => x !== sev)
                      setHookModal({ ...hookModal, hook: { ...hookModal.hook, severities: next } })
                    }}
                  />
                  <span>{sev === 'critical' ? t('severityCritical') : sev === 'warning' ? t('severityWarning') : t('severityInfo')}</span>
                </label>
              ))}
            </fieldset>
            <label className="choice">
              <input
                type="checkbox"
                checked={Boolean(hookModal.hook.resolved)}
                onChange={e => setHookModal({ ...hookModal, hook: { ...hookModal.hook, resolved: e.target.checked } })}
              />
              <span>{t('sendResolved')}</span>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setHookModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Rotated Rules Token Modal */}
      <Modal open={!!rotatedToken} title={t('ruleEngineToken')} wide onClose={() => setRotatedToken('')}>
        <div className="ws-form">
          <CopyBlock title="rules_token" code={rotatedToken} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <div className="modal-actions">
            <button type="button" className="button primary" onClick={() => setRotatedToken('')}>{t('close')}</button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
