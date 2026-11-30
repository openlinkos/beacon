import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import type { Label, ListMeta, Tone } from './api'
import { APIError, mutate } from './api'
import { actorName, CopyBlock, DurationInput, Empty, ListFilters, Loading, Modal, PageHeading, PagerBar, Signal, useConfirm } from './components'
import { Icon } from './icons'
import { ProbingSettings } from './monitoring-view'
import { useResource } from './resources'

type AuditData = {
  entries: {
    time: string
    actor: string
    via: string
    viaCode: string
    action: string
    actionCode: string
    target: string
    targetText?: string
    detail: string
    detailSub?: string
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

// ---- Audit log: one kind of thing, filtered in one row

export function AuditView({ query, t }: { query: string; t: Label }) {
  const resource = useResource<AuditData>('/audit' + query)
  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  return (
    <div className="page-stack">
      <PageHeading title={t('audit')} />
      <ListFilters list={data.list} t={t} />
      {data.entries.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('time')}</th>
                  <th scope="col">{t('who')}</th>
                  <th scope="col">{t('action')}</th>
                  <th scope="col">{t('target')}</th>
                  <th scope="col">{t('detail')}</th>
                </tr>
              </thead>
              <tbody>
                {data.entries.map((row, idx) => (
                  <tr key={idx}>
                    <td className="cell-when" data-label={t('time')}>{row.time}</td>
                    <td className="cell-nowrap" data-label={t('who')}>
                      <strong>{actorName(row.actor, t)}</strong>
                      {row.viaCode !== 'cli' && row.via && <span className="row-sub">{row.via}</span>}
                    </td>
                    <td className="cell-nowrap cell-head">{row.action}</td>
                    <td className="audit-target" data-label={t('target')}>
                      {row.targetText
                        ? <span title={row.target}>{row.targetText}</span>
                        : row.target ? <code title={row.target}>{row.target}</code> : '—'}
                    </td>
                    <td className="cell-text" data-label={t('detail')}>
                      {row.detail || (row.detailSub ? '' : '—')}
                      {row.detailSub && <span className="row-sub scope-codes cell-break">{row.detailSub}</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : <Empty icon="scroll-text">{data.list.On ? t('noMatches') : t('auditEmpty')}</Empty>}
      <PagerBar list={data.list} t={t} />
    </div>
  )
}

// ---- Changes: deploys, then the monitoring configuration's versions, one section under the other

export function ChangesView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  // An address with #versions (or an old ?view=versions) opens at the versions.
  useEffect(() => {
    if (location.hash !== '#versions') return
    const timer = window.setTimeout(() => document.getElementById('versions')?.scrollIntoView(), 300)
    return () => window.clearTimeout(timer)
  }, [])
  return (
    <div className="page-stack">
      <PageHeading title={t('changesNav')} />
      <section className="page-section" id="deploys" aria-labelledby="deploys-title">
        <div className="section-heading"><h2 id="deploys-title">{t('deploysSection')}</h2></div>
        <DeployChanges query={query} t={t} />
      </section>
      <section className="page-section" id="versions" aria-labelledby="versions-title">
        <div className="section-heading"><h2 id="versions-title">{t('configVersionsSection')}</h2></div>
        <ConfigVersions csrf={csrf} t={t} />
      </section>
    </div>
  )
}

function DeployChanges({ query, t }: { query: string; t: Label }) {
  const resource = useResource<ChangesData>('/changes' + query)
  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  return (
    <>
      {(data.changes.length > 0 || data.list.On > 0) && <ListFilters list={data.list} t={t} />}
      {data.changes.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('time')}</th>
                  <th scope="col">{t('kind')}</th>
                  <th scope="col">{t('target')}</th>
                  <th scope="col">{t('detail')}</th>
                  <th scope="col">{t('source')}</th>
                </tr>
              </thead>
              <tbody>
                {data.changes.map((c, idx) => (
                  <tr key={idx}>
                    <td className="cell-when" data-label={t('time')}>{c.Time}</td>
                    <td className="cell-nowrap" data-label={t('kind')}><strong>{c.Kind}</strong></td>
                    <td className="cell-nowrap" data-label={t('target')}>{c.Service || c.Machine || '—'}</td>
                    <td className="cell-text cell-head">
                      {c.Href ? <a href={c.Href} target="_blank" rel="noopener">{c.Summary}</a> : c.Summary}
                    </td>
                    <td className="cell-nowrap" data-label={t('source')}>
                      <code className="mono-chip">{c.Source}</code>
                      {c.PostedBy && c.PostedBy.toLowerCase() !== c.Source.toLowerCase() && (
                        <span className="row-sub">{actorName(c.PostedBy, t)}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : <Empty icon="history">{data.list.On ? t('noMatches') : t('changesEmpty')}</Empty>}
      <PagerBar list={data.list} t={t} />
    </>
  )
}

function ConfigVersions({ csrf, t }: { csrf: string; t: Label }) {
  const [before, setBefore] = useState(0)
  const [rev, setRev] = useState(0)
  const resource = useResource<ConfigHistoryData>('/config/history' + (before ? `?before=${before}` : ''), rev)
  const [diffVersion, setDiffVersion] = useState(0)
  const diff = useResource<ConfigDiffData>(diffVersion > 0 ? `/config/history/${diffVersion}` : '/session', rev)
  const [confirm, confirmDialog] = useConfirm(t)

  const undo = (version: number) => confirm({
    title: t('confirmUndoTitle').replace('{n}', String(version)),
    consequence: t('confirmUndoText'),
    confirmLabel: t('undoChange'),
    run: async () => {
      await mutate('POST', `/config/history/${version}/revert`, csrf, { note: `Revert #${version}` })
      setDiffVersion(0)
      setBefore(0)
      setRev(n => n + 1)
    },
  })

  const data = resource.data
  return (
    <>
      {resource.error ? <Empty icon="triangle-alert">{t('loadError')}</Empty>
        : !data ? <Loading t={t} />
        : data.versions.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('version')}</th>
                    <th scope="col">{t('time')}</th>
                    <th scope="col">{t('who')}</th>
                    <th scope="col">{t('whatChanged')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.versions.map(v => (
                    <tr key={v.version}>
                      <td className="cell-nowrap cell-head">
                        <button type="button" className="link-btn row-title" title={t('viewChange')} onClick={() => setDiffVersion(v.version)}>
                          {t('versionN').replace('{n}', String(v.version))}
                        </button>
                      </td>
                      <td className="cell-when" data-label={t('time')}>{v.time}</td>
                      <td className="cell-nowrap" data-label={t('who')}>
                        <strong>{actorName(v.who, t)}</strong>
                        {v.via && !v.who.startsWith('cli:') && <span className="row-sub">{v.via}</span>}
                      </td>
                      <td className="cell-text" data-label={t('whatChanged')}>
                        <span>{v.action}{v.summary ? ` · ${v.summary}` : ''}</span>
                        {v.note && <span className="row-sub">{v.note}</span>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="layers">{t('noMatches')}</Empty>}
      {data && (before > 0 || data.nextBefore > 0) && (
        <nav className="pager">
          <span />
          <div className="pager-btns">
            {before > 0 && <button type="button" className="button btn-sm" onClick={() => setBefore(0)}>{t('newestVersions')}</button>}
            {data.nextBefore > 0 && (
              <button type="button" className="button btn-sm" onClick={() => setBefore(data.nextBefore)}>{t('olderVersions')}</button>
            )}
          </div>
        </nav>
      )}

      <Modal
        open={diffVersion > 0}
        title={t('versionChanges').replace('{n}', String(diffVersion))}
        wide
        onClose={() => setDiffVersion(0)}
      >
        {diffVersion > 0 && diff.data ? (
          <div className="ws-form">
            {diff.data.items.map((it, idx) => (
              <div key={idx} className="diff-block">
                <strong>{`${it.opLabel} · ${it.kindLabel}: ${it.key}`}</strong>
                <pre className="change-diff">
                  {it.lines.map((ln, lIdx) => (
                    <span key={lIdx} data-tone={ln.Tone || undefined}>{ln.Text}</span>
                  ))}
                </pre>
              </div>
            ))}
            <div className="modal-actions">
              {diff.data.canRevert && (
                <button type="button" className="button danger" onClick={() => undo(diffVersion)}>
                  {t('undoChange')}
                </button>
              )}
              <button type="button" className="button primary" onClick={() => setDiffVersion(0)}>{t('close')}</button>
            </div>
          </div>
        ) : <Loading t={t} />}
      </Modal>
      {confirmDialog}
    </>
  )
}

// ---- Settings: one page, sections by what they affect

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
  credentials: { allowed_hosts: string[]; exposed_password_check?: boolean }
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
    ssh_identity?: { host_public_key?: string; host_key_fingerprint?: string; ca_public_key?: string; ca_key_fingerprint?: string }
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
}

const settingsSections = [
  { id: 'general', label: 'settingsGeneral' },
  { id: 'notify', label: 'settingsNotify' },
  { id: 'ssh', label: 'settingsSsh' },
  { id: 'storage', label: 'settingsStorage' },
  { id: 'security', label: 'settingsSecurity' },
  { id: 'probing', label: 'settingsProbing' },
]

const secretKeys = [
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

// knownHostsLine is the line ~/.ssh/known_hosts needs for Beacon at address (host:port).
function knownHostsLine(address: string, key: string): string {
  const match = /^(.*):(\d+)$/.exec(address)
  if (!match) return `${address} ${key}`
  if (match[2] === '22') return `${match[1]} ${key}`
  return `[${match[1]}]:${match[2]} ${key}`
}

function SettingsSection({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section id={id} className="settings-section" aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`}>{title}</h2>
      {children}
    </section>
  )
}

function SettingsCard({ title, aside, help, flush = false, children }: {
  title?: string
  aside?: ReactNode
  help?: string
  flush?: boolean
  children: ReactNode
}) {
  return (
    <div className={`panel settings-card${flush ? ' table-panel' : ''}`}>
      {(title || aside) && (
        <div className="panel-head">
          {title && <h3>{title}</h3>}
          {aside}
        </div>
      )}
      {help && <p className="field-help settings-card-help">{help}</p>}
      {children}
    </div>
  )
}

// useActiveSection follows the reader down the page: the section whose heading last passed the top bar.
function useActiveSection(ids: string[], ready: boolean): [string, (id: string) => void] {
  const [active, setActive] = useState(ids[0])
  const pinned = useRef(0)
  useEffect(() => {
    if (!ready) return
    let frame = 0
    function measure() {
      frame = 0
      if (Date.now() < pinned.current) return
      let current = ids[0]
      for (const id of ids) {
        const el = document.getElementById(id)
        if (el && el.getBoundingClientRect().top <= 120) current = id
      }
      if (innerHeight + scrollY >= document.documentElement.scrollHeight - 4) current = ids[ids.length - 1]
      setActive(current)
    }
    function onScroll() {
      if (!frame) frame = requestAnimationFrame(measure)
    }
    measure()
    addEventListener('scroll', onScroll, { passive: true })
    return () => {
      removeEventListener('scroll', onScroll)
      if (frame) cancelAnimationFrame(frame)
    }
  }, [ready])
  return [active, (id: string) => {
    pinned.current = Date.now() + 800
    setActive(id)
  }]
}

export function SettingsView({
  csrf,
  onSessionChange,
  t,
}: {
  query?: string
  csrf: string
  onSessionChange: () => void
  t: Label
}) {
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
  const [active, pinActive] = useActiveSection(settingsSections.map(s => s.id), Boolean(draft))
  const arrived = useRef(false)
  const keepDraft = useRef(false)
  const [confirm, confirmDialog] = useConfirm(t)
  const [listText, setListText] = useState<Record<string, string>>({})

  useEffect(() => {
    if (resource.data?.view?.settings) {
      if (keepDraft.current) {
        keepDraft.current = false
        return
      }
      setDraft(structuredClone(resource.data.view.settings))
      setSecrets({})
      setClearFlags({})
      setHookSecrets({})
      setListText({})
    }
  }, [resource.data])

  // An address with a section (settings#notify, or an old settings?tab=notify) opens at that section.
  useEffect(() => {
    if (!draft || arrived.current) return
    arrived.current = true
    const id = location.hash.slice(1)
    if (id && settingsSections.some(s => s.id === id)) {
      document.getElementById(id)?.scrollIntoView()
      pinActive(id)
    }
  }, [draft])

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  if (!resource.data || !draft) return <Loading t={t} />

  const env = resource.data
  const saved = env.view.settings
  const configured = env.view.configured_secrets
  const canWrite = env.canWrite
  const dirty = JSON.stringify(draft) !== JSON.stringify(saved)
    || Object.values(secrets).some(v => v.trim() !== '')
    || Object.values(clearFlags).some(Boolean)
    || Object.keys(hookSecrets).length > 0

  function secretValue(key: string): string | undefined {
    if (clearFlags[key]) return ''
    if (secrets[key] && secrets[key].trim() !== '') return secrets[key].trim()
    return undefined
  }

  function discard() {
    setDraft(structuredClone(saved))
    setSecrets({})
    setClearFlags({})
    setHookSecrets({})
    setListText({})
    setErrMsg('')
  }

  async function saveAll(nextSettings: RuntimeSettings = draft!, extraAgentSecrets = hookSecrets) {
    setBusy(true)
    setErrMsg('')
    setToastMsg('')
    try {
      const secPayload: Record<string, unknown> = {}
      for (const k of secretKeys) {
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

  // Rotating the rules token is the one thing here that acts at once, so it asks first. Fields being
  // edited stay as they are: they still wait for the save bar.
  const rotateRules = () => confirm({
    title: t('confirmRotateRulesTitle'),
    consequence: t('confirmRotateRulesText'),
    confirmLabel: t('rotateRulesToken'),
    run: async () => {
      const res = await mutate<{ rules_token: string }>('POST', '/settings/rules-token', csrf)
      setRotatedToken(res.rules_token)
      keepDraft.current = true
      setRev(n => n + 1)
    },
  })

  // Each field has its label and, where the label alone may not say enough, one line of help under it.
  function fieldHelp(text?: string) {
    return text ? <small className="field-help">{text}</small> : null
  }

  function textField(label: string, value: string, change: (v: string) => void, placeholder = '', type = 'text', hint?: string) {
    return (
      <label className="field">
        <span>{label}</span>
        <input type={type} disabled={!canWrite} value={value} onChange={e => change(e.target.value)} placeholder={placeholder} />
        {fieldHelp(hint)}
      </label>
    )
  }

  function durationField(id: string, label: string, value: string, change: (v: string) => void, hint?: string) {
    return (
      <label className="field">
        <span>{label}</span>
        <DurationInput id={`setting-${id}`} value={value} onChange={change} disabled={!canWrite} t={t} />
        {fieldHelp(hint)}
      </label>
    )
  }

  // A list is edited as text (one item per line, or separated by commas); what is typed stays as typed,
  // so a new line or a comma can be added, and the list it makes goes into the draft.
  function listField(id: string, label: string, value: string[], change: (v: string[]) => void, placeholder: string, opts: { rows?: number; commas?: boolean; hint?: string } = {}) {
    const sep = opts.commas ? ', ' : '\n'
    const shown = listText[id] ?? (value || []).join(sep)
    const parse = (raw: string) => (opts.commas ? raw.split(',') : raw.split('\n')).map(s => s.trim()).filter(Boolean)
    const onChange = (raw: string) => {
      setListText({ ...listText, [id]: raw })
      change(parse(raw))
    }
    return (
      <label className="field">
        <span>{label}</span>
        {opts.commas
          ? <input disabled={!canWrite} value={shown} onChange={e => onChange(e.target.value)} placeholder={placeholder} />
          : <textarea rows={opts.rows || 3} disabled={!canWrite} value={shown} onChange={e => onChange(e.target.value)} placeholder={placeholder} />}
        {fieldHelp(opts.hint)}
      </label>
    )
  }

  function secretField(label: string, key: string, isConfigured: boolean, placeholder = '') {
    return (
      <div className="field" key={key}>
        <div className="inline-between">
          <span>{label}</span>
          <Signal tone={isConfigured ? 'success' : ''}>{isConfigured ? t('configured') : t('notConfigured')}</Signal>
        </div>
        <input
          type="password"
          aria-label={label}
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
  const severityText = (sev: string) => sev === 'critical' ? t('severityCritical') : sev === 'warning' ? t('severityWarning') : t('severityInfo')
  const d = draft

  return (
    <div className="page-stack">
      <PageHeading title={t('settings')} />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}
      {toastMsg && !dirty && <div className="operation-result" role="status">{toastMsg}</div>}

      <div className="settings-layout">
        <nav className="settings-nav" aria-label={t('settings')}>
          {settingsSections.map(s => (
            <a
              key={s.id}
              href={`#${s.id}`}
              aria-current={active === s.id ? 'true' : undefined}
              onClick={e => {
                e.preventDefault()
                document.getElementById(s.id)?.scrollIntoView({ behavior: 'smooth' })
                history.replaceState(history.state, '', `#${s.id}`)
                pinActive(s.id)
              }}
            >
              {t(s.label)}
            </a>
          ))}
        </nav>

        <div className="settings-body">
          <SettingsSection id="general" title={t('settingsGeneral')}>
            <SettingsCard>
              <div className="ws-form">
                {textField(t('publicUrl'), d.public_url, v => setDraft({ ...d, public_url: v }), 'https://beacon.example.com', 'url')}
                <div className="form-grid">
                  <label className="field">
                    <span>{t('defaultLanguage')}</span>
                    <select disabled={!canWrite} value={d.language} onChange={e => setDraft({ ...d, language: e.target.value })}>
                      <option value="zh">{t('langZh')}</option>
                      <option value="en">{t('langEn')}</option>
                    </select>
                    {fieldHelp(t('defaultLanguageHelp'))}
                  </label>
                  {textField(t('timezone'), d.timezone, v => setDraft({ ...d, timezone: v }), 'Asia/Shanghai', 'text', t('timezoneHelp'))}
                </div>
                <div className="form-grid">
                  {textField(t('siteTitle'), d.branding.title, v => setDraft({ ...d, branding: { ...d.branding, title: v } }), 'Beacon')}
                  {durationField('link-ttl', t('shareLinkLifetime'), d.pages.link_ttl, v => setDraft({ ...d, pages: { ...d.pages, link_ttl: v } }), t('shareLinkLifetimeHelp'))}
                </div>
                <label className="choice">
                  <input
                    type="checkbox"
                    disabled={!canWrite}
                    checked={d.branding.powered_by !== false}
                    onChange={e => setDraft({ ...d, branding: { ...d.branding, powered_by: e.target.checked } })}
                  />
                  <span>{t('poweredBy')}</span>
                </label>
              </div>
            </SettingsCard>
          </SettingsSection>

          <SettingsSection id="notify" title={t('settingsNotify')}>
            <SettingsCard title={t('grouping')}>
              <div className="ws-form">
                <div className="form-grid">
                  {listField('group-by', t('groupBy'), d.routing.group_by, v => setDraft({ ...d, routing: { ...d.routing, group_by: v } }), 'alertname, service', { commas: true, hint: t('groupByHelp') })}
                  {durationField('ack-ttl', t('ackLifetime'), d.ack_ttl, v => setDraft({ ...d, ack_ttl: v }), t('ackLifetimeHelp'))}
                </div>
                <div className="form-grid form-grid-3">
                  {durationField('group-wait', t('groupWait'), d.routing.group_wait, v => setDraft({ ...d, routing: { ...d.routing, group_wait: v } }), t('groupWaitHelp'))}
                  {durationField('group-interval', t('groupInterval'), d.routing.group_interval, v => setDraft({ ...d, routing: { ...d.routing, group_interval: v } }), t('groupIntervalHelp'))}
                  {durationField('resolve-timeout', t('resolveTimeout'), d.routing.resolve_timeout, v => setDraft({ ...d, routing: { ...d.routing, resolve_timeout: v } }), t('resolveTimeoutHelp'))}
                </div>
              </div>
            </SettingsCard>

            <SettingsCard title={t('escalation')} help={t('escalationHelp')} flush>
              <div className="table-scroll">
                <table className="resource-table settings-table">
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
                      const pol = d.escalation?.[sev] || { channel: 'none', buzz: '0s', pushover: '0s', bark: '0s' }
                      const update = (patch: Partial<EscalationPolicy>) => setDraft({ ...d, escalation: { ...d.escalation, [sev]: { ...pol, ...patch } } })
                      return (
                        <tr key={sev}>
                          <td className="cell-head"><strong>{severityText(sev)}</strong></td>
                          <td data-label={t('primaryChannel')}>
                            <select aria-label={t('primaryChannel')} disabled={!canWrite} value={pol.channel} onChange={e => update({ channel: e.target.value })}>
                              <option value="none">{t('channelNone')}</option>
                              <option value="app">{t('feishuApp')}</option>
                              <option value="webhook">{t('feishuGroupBot')}</option>
                              <option value="slack">{t('slackWebhook')}</option>
                              <option value="notification_webhook">{t('signedWebhook')}</option>
                            </select>
                          </td>
                          <td data-label={t('feishuBuzzDelay')}><DurationInput label={t('feishuBuzzDelay')} disabled={!canWrite} value={pol.buzz} onChange={v => update({ buzz: v })} t={t} /></td>
                          <td data-label={t('pushoverDelay')}><DurationInput label={t('pushoverDelay')} disabled={!canWrite} value={pol.pushover} onChange={v => update({ pushover: v })} t={t} /></td>
                          <td data-label={t('barkDelay')}><DurationInput label={t('barkDelay')} disabled={!canWrite} value={pol.bark} onChange={v => update({ bark: v })} t={t} /></td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            </SettingsCard>

            <div className="settings-pair">
              <SettingsCard
                title={t('feishuApp')}
                aside={<Signal tone={configured.feishu_app ? 'success' : ''}>{configured.feishu_app ? t('configured') : t('notConfigured')}</Signal>}
              >
                <div className="ws-form">
                  <label className="field">
                    <span>{t('feishuDomain')}</span>
                    <select disabled={!canWrite} value={d.feishu.domain} onChange={e => setDraft({ ...d, feishu: { ...d.feishu, domain: e.target.value } })}>
                      <option value="feishu">{t('feishuCn')}</option>
                      <option value="lark">{t('feishuLark')}</option>
                    </select>
                  </label>
                  <label className="field">
                    <span>{t('feishuCallback')}</span>
                    <select disabled={!canWrite} value={d.feishu.callback} onChange={e => setDraft({ ...d, feishu: { ...d.feishu, callback: e.target.value } })}>
                      <option value="websocket">{t('cbWebsocket')}</option>
                      <option value="http">{t('cbHttp')}</option>
                    </select>
                  </label>
                  <div className="form-grid">
                    {textField(t('feishuChatId'), d.feishu.chat_id, v => setDraft({ ...d, feishu: { ...d.feishu, chat_id: v } }), 'oc_...')}
                    <label className="field">
                      <span>{t('monthlyBudget')}</span>
                      <input
                        type="number"
                        min={100}
                        disabled={!canWrite}
                        value={d.feishu.monthly_budget}
                        onChange={e => setDraft({ ...d, feishu: { ...d.feishu, monthly_budget: Number(e.target.value) || 10000 } })}
                      />
                    </label>
                  </div>
                  {secretField(t('feishuAppId'), 'feishu_app_id', configured.feishu_app)}
                  {secretField(t('feishuAppSecret'), 'feishu_app_secret', configured.feishu_app)}
                  {d.feishu.callback === 'http' && (
                    <>
                      {secretField(t('verificationToken'), 'feishu_verification_token', configured.feishu_callback_encryption)}
                      {secretField(t('encryptKey'), 'feishu_encrypt_key', configured.feishu_callback_encryption)}
                    </>
                  )}
                </div>
              </SettingsCard>

              <SettingsCard title={t('otherChannels')}>
                <div className="ws-form">
                  {secretField(t('feishuGroupBot') + ' URL', 'feishu_webhook_url', configured.feishu_group_bot, 'https://open.feishu.cn/open-apis/bot/v2/hook/...')}
                  {secretField(t('feishuGroupBot') + ' · ' + t('signingSecret'), 'feishu_webhook_secret', configured.feishu_group_bot_secret)}
                  {secretField(t('slackWebhook'), 'slack_webhook_url', configured.slack_webhook, 'https://hooks.slack.com/services/...')}
                  {secretField(t('signedWebhook') + ' URL', 'notification_webhook_url', configured.notification_webhook, 'https://ops.example.com/beacon/alerts')}
                  {secretField(t('signedWebhook') + ' · ' + t('signingSecret'), 'notification_webhook_secret', configured.notification_webhook)}
                  {secretField(t('pushoverUserKey'), 'pushover_user_key', configured.pushover)}
                  {secretField(t('pushoverApiToken'), 'pushover_token', configured.pushover)}
                  {secretField(t('bark') + ' URL', 'bark_url', configured.bark)}
                </div>
              </SettingsCard>
            </div>

            <SettingsCard
              title={t('agentWakeups')}
              flush
              aside={canWrite && (
                <button
                  type="button"
                  className="button btn-sm"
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
            >
              {(d.agents || []).length ? (
                <div className="table-scroll">
                  <table className="resource-table">
                    <thead>
                      <tr>
                        <th scope="col">{t('name')}</th>
                        <th scope="col">{t('kind')}</th>
                        <th scope="col">{t('target')}</th>
                        <th scope="col">{t('severity')}</th>
                        {canWrite && <th scope="col" className="cell-actions">{t('actions')}</th>}
                      </tr>
                    </thead>
                    <tbody>
                      {d.agents.map((hk, idx) => (
                        <tr key={hk.name}>
                          <td className="cell-head"><strong>{hk.name}</strong></td>
                          <td className="cell-nowrap" data-label={t('kind')}>{hk.kind === 'github' ? t('hookKindGithub') : t('hookKindWebhook')}</td>
                          <td className="cell-text cell-break" data-label={t('target')}><code>{hk.kind === 'github' ? `${hk.repository} · ${hk.workflow}` : hk.url}</code></td>
                          <td className="cell-nowrap" data-label={t('severity')}>{(hk.severities || []).map(severityText).join(', ')}</td>
                          {canWrite && (
                            <td className="cell-actions">
                              <div className="row-btns">
                                <button
                                  type="button"
                                  className="button btn-sm"
                                  onClick={() => setHookModal({
                                    editIndex: idx,
                                    hook: { ...hk },
                                    secret: hookSecrets[hk.name]?.secret || '',
                                    headers: hookSecrets[hk.name]?.headers || '',
                                  })}
                                >
                                  {t('edit')}
                                </button>
                                <button
                                  type="button"
                                  className="button btn-sm danger"
                                  disabled={busy}
                                  onClick={() => {
                                    const nextHooks = d.agents.filter((_, i) => i !== idx)
                                    setDraft({ ...d, agents: nextHooks })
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
              ) : <div className="panel-pad"><Empty icon="bot">{t('wakeEmpty')}</Empty></div>}
            </SettingsCard>

            <div className="settings-pair">
              <SettingsCard title={t('alertLinks')}>
                <div className="ws-form">
                  {textField(t('grafanaUrl'), d.links.grafana_service, v => setDraft({ ...d, links: { ...d.links, grafana_service: v } }), 'https://grafana.example.com/d/service?var-service={service}')}
                  {textField(t('runbookUrl'), d.links.runbook, v => setDraft({ ...d, links: { ...d.links, runbook: v } }), 'https://wiki.example.com/runbooks/{service}')}
                </div>
              </SettingsCard>
              <SettingsCard title={t('livenessPing')} help={t('livenessHelp')}>
                <div className="ws-form">
                  {secretField(t('pingUrl'), 'healthchecks_bridge_url', configured.healthchecks, 'https://hc-ping.com/...')}
                </div>
              </SettingsCard>
            </div>
          </SettingsSection>

          <SettingsSection id="ssh" title={t('settingsSsh')}>
            <SettingsCard>
              <div className="ws-form">
                <div className="form-grid">
                  {textField(t('sshPublicAddress'), d.ssh.public_address, v => setDraft({ ...d, ssh: { ...d.ssh, public_address: v } }), 'ssh.example.com:17002', 'text', t('sshPublicAddressHelp'))}
                  {durationField('ssh-keep', t('sshRetention'), d.ssh.keep, v => setDraft({ ...d, ssh: { ...d.ssh, keep: v } }), t('sshRetentionHelp'))}
                </div>
                {listField('ssh-sources', t('sshSourceCidrs'), d.ssh.source_addresses, v => setDraft({ ...d, ssh: { ...d.ssh, source_addresses: v } }), '203.0.113.0/24', { rows: 2, hint: t('sshSourceCidrsHelp') })}
              </div>
            </SettingsCard>
            {env.view.ssh_identity?.host_public_key && (
              <SettingsCard
                title={t('trustBeaconLocal')}
                help={saved.ssh.public_address
                  ? t('trustBeaconLocalHelp').replace('{address}', saved.ssh.public_address)
                  : t('sshAddressMissingHere')}
              >
                <CopyBlock
                  title={saved.ssh.public_address ? '~/.ssh/known_hosts' : t('hostKey')}
                  label={env.view.ssh_identity.host_key_fingerprint}
                  code={saved.ssh.public_address
                    ? knownHostsLine(saved.ssh.public_address, env.view.ssh_identity.host_public_key)
                    : env.view.ssh_identity.host_public_key}
                  copyLabel={t('copy')}
                  copiedLabel={t('copied')}
                />
              </SettingsCard>
            )}
            {env.view.ssh_identity?.ca_public_key && (
              <SettingsCard title={t('trustBeaconMachines')} help={t('trustBeaconMachinesHelp')}>
                <CopyBlock
                  title="TrustedUserCAKeys"
                  label={env.view.ssh_identity.ca_key_fingerprint}
                  code={env.view.ssh_identity.ca_public_key}
                  copyLabel={t('copy')}
                  copiedLabel={t('copied')}
                />
              </SettingsCard>
            )}
          </SettingsSection>

          <SettingsSection id="storage" title={t('settingsStorage')}>
            <div className="settings-pair">
              <SettingsCard title={t('metricsStorage')}>
                <div className="ws-form">
                  {textField(t('vmUrl'), d.victoriametrics.url, v => setDraft({ ...d, victoriametrics: { ...d.victoriametrics, url: v } }), 'http://127.0.0.1:8428', 'url')}
                  {textField(t('vmUsername'), d.victoriametrics.username, v => setDraft({ ...d, victoriametrics: { ...d.victoriametrics, username: v } }))}
                  {secretField(t('vmPassword'), 'victoriametrics_password', configured.victoriametrics_password)}
                </div>
              </SettingsCard>
              <SettingsCard title={t('recordingStorage')}>
                <div className="ws-form">
                  <label className="field">
                    <span>{t('kind')}</span>
                    <select disabled={!canWrite} value={d.ssh.recordings} onChange={e => setDraft({ ...d, ssh: { ...d.ssh, recordings: e.target.value } })}>
                      <option value="dir">{t('localStorage')}</option>
                      <option value="s3">{t('s3Storage')}</option>
                    </select>
                  </label>
                  {d.ssh.recordings === 's3' && (
                    <>
                      {textField(t('httpsEndpoint'), d.ssh.recordings_s3.endpoint, v => setDraft({ ...d, ssh: { ...d.ssh, recordings_s3: { ...d.ssh.recordings_s3, endpoint: v } } }), 'https://s3.example.com', 'url')}
                      <div className="form-grid">
                        {textField(t('region'), d.ssh.recordings_s3.region, v => setDraft({ ...d, ssh: { ...d.ssh, recordings_s3: { ...d.ssh.recordings_s3, region: v } } }))}
                        {textField(t('s3Bucket'), d.ssh.recordings_s3.bucket, v => setDraft({ ...d, ssh: { ...d.ssh, recordings_s3: { ...d.ssh.recordings_s3, bucket: v } } }))}
                      </div>
                      {secretField(t('s3AccessKeyId'), 's3_access_key_id', configured.s3_access_key)}
                      {secretField(t('s3SecretAccessKey'), 's3_secret_access_key', configured.s3_access_key)}
                    </>
                  )}
                </div>
              </SettingsCard>
            </div>
            <SettingsCard title={t('retention')}>
              <div className="ws-form">
                <div className="form-grid">
                  {durationField('audit-retention', t('auditRetention'), d.storage.audit.retention, v => setDraft({ ...d, storage: { ...d.storage, audit: { ...d.storage.audit, retention: v } } }), t('auditRetentionHelp'))}
                  {durationField('checkpoint', t('checkpointInterval'), d.storage.audit.checkpoint_interval, v => setDraft({ ...d, storage: { ...d.storage, audit: { ...d.storage.audit, checkpoint_interval: v } } }), t('checkpointIntervalHelp'))}
                </div>
                <div className="form-grid">
                  {durationField('incident-retention', t('incidentRetention'), d.storage.incident_retention, v => setDraft({ ...d, storage: { ...d.storage, incident_retention: v } }))}
                  {durationField('changes-retention', t('changesRetention'), d.changes.keep, v => setDraft({ ...d, changes: { keep: v } }))}
                </div>
              </div>
            </SettingsCard>
          </SettingsSection>

          <SettingsSection id="security" title={t('settingsSecurity')}>
            <SettingsCard>
              <div className="ws-form">
                {listField('proxies', t('trustedProxies'), d.trusted_proxies, v => setDraft({ ...d, trusted_proxies: v }), '10.0.0.0/8', { hint: t('trustedProxiesHelp') })}
                {listField('allowed-hosts', t('allowedHosts'), d.credentials.allowed_hosts, v => setDraft({ ...d, credentials: { ...d.credentials, allowed_hosts: v } }), 'api.example.com', { rows: 2, hint: t('allowedHostsHelp') })}
                <div className="field">
                  <label className="choice">
                    <input
                      type="checkbox"
                      disabled={!canWrite}
                      checked={d.oauth.client_id_documents !== false}
                      onChange={e => setDraft({ ...d, oauth: { ...d.oauth, client_id_documents: e.target.checked } })}
                    />
                    <span>{t('oauthClientDocs')}</span>
                  </label>
                  {fieldHelp(t('oauthClientDocsHelp'))}
                </div>
              </div>
            </SettingsCard>
            <SettingsCard
              title={t('ruleEngineToken')}
              help={t('rulesTokenHelp')}
              aside={env.isOwner && (
                <button type="button" className="button btn-sm" disabled={busy} onClick={rotateRules}>
                  <Icon name="refresh-cw" size="xs" />
                  <span>{t('rotateRulesToken')}</span>
                </button>
              )}
            >
              <div>
                <Signal tone={configured.rules_token ? 'success' : ''}>{configured.rules_token ? t('configured') : t('notConfigured')}</Signal>
              </div>
            </SettingsCard>
          </SettingsSection>

          <SettingsSection id="probing" title={t('settingsProbing')}>
            <ProbingSettings csrf={csrf} t={t} />
          </SettingsSection>

          {canWrite && dirty && (
            <div className="settings-savebar" role="region" aria-label={t('unsavedChanges')}>
              <span>{t('unsavedChanges')}</span>
              <div className="row-btns">
                <button type="button" className="button" disabled={busy} onClick={discard}>{t('discardChanges')}</button>
                <button type="button" className="button primary" disabled={busy} onClick={() => void saveAll()}>
                  <Icon name="check" size="xs" />
                  <span>{t('save')}</span>
                </button>
              </div>
            </div>
          )}
        </div>
      </div>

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
              const nextAgents = [...(d.agents || [])]
              if (hookModal.editIndex >= 0) nextAgents[hookModal.editIndex] = hk
              else nextAgents.push(hk)
              const nextHookSec = { ...hookSecrets }
              if (hookModal.secret.trim() || hookModal.headers.trim()) {
                nextHookSec[hk.name] = {
                  secret: hookModal.secret.trim() || undefined,
                  headers: hookModal.headers.trim() || undefined,
                }
              }
              setDraft({ ...d, agents: nextAgents })
              setHookSecrets(nextHookSec)
              setHookModal(null)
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
                  onChange={e => setHookModal({ ...hookModal, hook: { ...hookModal.hook, kind: e.target.value as 'webhook' | 'github' } })}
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
                  <span>{t('githubToken')}</span>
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
                  <span>{severityText(sev)}</span>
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
            <p className="field-help">{t('wakeDoneHelp')}</p>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setHookModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary">{t('done')}</button>
            </div>
          </form>
        )}
      </Modal>
      {confirmDialog}

      <Modal open={!!rotatedToken} title={t('ruleEngineToken')} wide onClose={() => setRotatedToken('')}>
        <div className="ws-form">
          <p className="field-help">{t('rulesTokenHelp')}</p>
          <CopyBlock title="rules_token" code={rotatedToken} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <div className="modal-actions">
            <button type="button" className="button primary" onClick={() => setRotatedToken('')}>{t('close')}</button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
