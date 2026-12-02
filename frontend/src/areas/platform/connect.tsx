// The two ways a program connects to Beacon, a page each: MCP (/mcp: Claude Code, Codex and other
// clients, and the tools they get) and the REST API (/api: its address, how to authenticate, and the
// routes the tools stand for). Who the caller is and what Beacon offers come from GET /api/v1/me; the
// tools are listed here, by the areas MCP groups them in (internal/api/tools.go has the same names,
// which a test keeps in step).
import { useState } from 'react'
import { Icon } from '../../icons'
import { msg, useI18n } from '../../lib/i18n'
import { fullURL, href } from '../../lib/router'
import { useMe } from '../../lib/session'
import type { Me } from '../../lib/session'
import { copyText, EmptyState, Mono, PageHeader } from '../../ui'
import { scopeText } from '../../lib/words'

type Access = 'read' | 'write' | 'destructive'
type Feature = keyof Me['features']
type Tool = { name: string; rest: string; access: Access; scopes?: string[]; feature?: Feature; summary: string }
type Area = { id: string; title: string; icon: string; tools: Tool[] }

const machine = (name: string, rest: string, access: Access, summary: string, scopes = ['machines:ssh']): Tool =>
  ({ name, rest, access, scopes, feature: 'ssh', summary })

const areas: Area[] = [
  { id: 'identity', title: msg('Identity'), icon: 'users', tools: [
    { name: 'whoami', rest: 'GET /api/v1/me', access: 'read', summary: msg('Inspect caller identity, owner, preset, effective scopes, machines and credential expiry.') },
  ] },
  { id: 'alerts', title: msg('Alerts'), icon: 'triangle-alert', tools: [
    { name: 'list_alerts', rest: 'GET /api/v1/alerts', access: 'read', scopes: ['status:read'], summary: msg('List alert groups by state: firing, unacknowledged, silenced or resolved.') },
    { name: 'get_alert', rest: 'GET /api/v1/alerts/{id}', access: 'read', scopes: ['status:read'], summary: msg('Read one alert group with its evidence from every location, timeline, silences and outcomes.') },
    { name: 'ack_alert', rest: 'POST /api/v1/alerts/{id}/ack', access: 'write', scopes: ['alerts:write'], summary: msg('Acknowledge a firing alert group with an optional note.') },
    { name: 'add_note', rest: 'POST /api/v1/alerts/{id}/notes', access: 'write', scopes: ['alerts:write'], summary: msg("Post a note on an alert group (prefix 'public:' for public status pages).") },
    { name: 'silence_alert', rest: 'POST /api/v1/alerts/{id}/silence', access: 'write', scopes: ['alerts:write'], summary: msg('Silence a firing alert group for up to 24 hours with a reason.') },
    { name: 'expire_silence', rest: 'DELETE /api/v1/silences/{id}', access: 'destructive', scopes: ['alerts:write'], summary: msg('End an active silence immediately.') },
    { name: 'probe_now', rest: 'POST /api/v1/probe-now', access: 'write', scopes: ['alerts:write'], feature: 'probe_now', summary: msg('Trigger immediate multi-location checks for an alert, target or service.') },
  ] },
  { id: 'monitors', title: msg('Monitors'), icon: 'activity', tools: [
    { name: 'list_monitors', rest: 'GET /api/v1/monitors', access: 'read', scopes: ['status:read', 'config:write'], feature: 'config', summary: msg('List monitors with their state, failing locations and 24-hour uptime.') },
    { name: 'get_monitor', rest: 'GET /api/v1/monitors/{id}', access: 'read', scopes: ['status:read', 'config:write'], feature: 'config', summary: msg("Read one monitor's settings, latest checks, uptime, locations and events.") },
    { name: 'save_monitor', rest: 'PUT /api/v1/monitors/{id}', access: 'write', scopes: ['config:write'], feature: 'config', summary: msg('Add or change a monitor, checked and versioned.') },
    { name: 'delete_monitor', rest: 'DELETE /api/v1/monitors/{id}', access: 'destructive', scopes: ['config:write'], feature: 'config', summary: msg('Remove a monitor; its alerts resolve.') },
    { name: 'clear_monitor_stats', rest: 'DELETE /api/v1/monitors/{id}/stats', access: 'destructive', scopes: ['config:write'], feature: 'config', summary: msg("Clear a monitor's uptime, latest checks and changes of state kept by Beacon.") },
    { name: 'schedule_maintenance', rest: 'POST /api/v1/maintenance', access: 'write', scopes: ['maintenance:write'], summary: msg('Schedule a maintenance window and silence affected services.') },
    { name: 'end_maintenance', rest: 'DELETE /api/v1/maintenance/{id}', access: 'write', scopes: ['maintenance:write'], summary: msg('End an active maintenance window or cancel a scheduled one.') },
  ] },
  { id: 'machines', title: msg('Machines'), icon: 'server', tools: [
    machine('list_machines', 'GET /api/v1/machines', 'read', msg('List enrolled machines, reachability, connector status and SSH jump configuration.'), ['status:read', 'machines:ssh']),
    machine('run_command', 'POST /api/v1/machines/{name}/run', 'destructive', msg('Run a shell command on an enrolled machine with recorded session output.')),
    machine('get_job', 'GET /api/v1/jobs/{id}', 'read', msg("Follow a job on several machines: each one's output so far; stop it."), ['sessions:read', 'machines:ssh']),
    machine('read_file', 'GET /api/v1/machines/{name}/files/text', 'read', msg('Read numbered lines from a text file on a machine.')),
    machine('write_file', 'PUT /api/v1/machines/{name}/files/text', 'destructive', msg('Write a text file (up to 1 MiB) on a machine.')),
    machine('edit_file', 'PATCH /api/v1/machines/{name}/files/text', 'destructive', msg('Replace an exact string in a text file on a machine.')),
    machine('search_files', 'POST /api/v1/machines/{name}/search', 'read', msg('Search text files under an absolute directory on a machine.')),
    machine('save_machine', 'POST /api/v1/machines', 'write', msg('Add a machine, or change its accounts, groups, labels, note or critical flag.'), ['machines:write']),
    machine('remove_machine', 'DELETE /api/v1/machines/{name}', 'destructive', msg('Remove an enrolled machine while keeping recorded sessions.'), ['machines:write']),
  ] },
  { id: 'sessions', title: msg('Sessions'), icon: 'terminal', tools: [
    machine('list_sessions', 'GET /api/v1/sessions', 'read', msg('List recorded SSH and tool sessions within your machine scope.'), ['status:read', 'machines:ssh']),
    machine('get_session', 'GET /api/v1/sessions/{id}', 'read', msg('Read session transcript, command index and recording state.'), ['sessions:read', 'machines:ssh']),
  ] },
  { id: 'vault', title: msg('Vault'), icon: 'lock', tools: [
    { name: 'list_secrets', rest: 'GET /api/v1/vault/items', access: 'read', scopes: ['secrets:use'], feature: 'vault', summary: msg('List the vault items granted to the caller, without their secrets.') },
    { name: 'use_secret', rest: 'POST /api/v1/vault/items/{id}/use', access: 'write', scopes: ['secrets:use'], feature: 'vault', summary: msg("Send a granted API credential's request with its secret, which the caller never sees.") },
    { name: 'read_secret', rest: 'POST /api/v1/vault/items/{id}/reveal', access: 'write', scopes: ['secrets:use'], feature: 'vault', summary: msg("Read a vault item's secrets and current TOTP code under a read grant, recording the reason in audit.") },
  ] },
]

const prompts = [
  { name: 'triage_alert', title: msg('Triage firing alert'), description: msg('Collect evidence and timeline, correlate recent changes, inspect machines read-only and post findings.') },
  { name: 'verify_recovery', title: msg('Verify service recovery'), description: msg('Run multi-location on-demand checks bound to the incident episode and record verification notes.') },
]

// unavailable says why me may not use tool now, or ''.
function useUnavailable(): (tool: Tool) => string {
  const { t } = useI18n()
  const me = useMe()
  return tool => {
    if (tool.feature && !me.features[tool.feature]) {
      return ({
        ssh: t('SSH channel is disabled'),
        config: t('Monitoring configuration is unavailable'),
        probe_now: t('Probe gateway is disabled'),
        vault: t('The vault is unavailable'),
      } as Record<string, string>)[tool.feature] ?? t('Not available')
    }
    if (tool.feature === 'ssh' && me.kind === 'agent' && me.features.ssh_paused && tool.access !== 'read') return t('Agent SSH access is paused')
    if (tool.scopes?.length && !tool.scopes.some(s => me.scopes.includes(s))) {
      return t('Requires permission: {scopes}', { scopes: tool.scopes.map(s => scopeText(t, s)).join(' / ') })
    }
    return ''
  }
}

function CopyCode({ title, code }: { title: string; code: string }) {
  const { t } = useI18n()
  return (
    <div className="code-card">
      <div className="code-card-head">
        <div className="code-card-meta"><strong>{title}</strong></div>
        <button className="copy-btn" type="button" onClick={() => void copyText(code, t('Copied'))}>
          <Icon name="copy" size="xs" /><span>{t('Copy')}</span>
        </button>
      </div>
      <pre className="code-card-body" tabIndex={0}><code>{code}</code></pre>
    </div>
  )
}

export function McpPage() {
  const { t } = useI18n()
  const me = useMe()
  const unavailable = useUnavailable()
  const [query, setQuery] = useState('')
  const [mineOnly, setMineOnly] = useState(false)
  const mcp = fullURL(me.links.mcp)

  const all = areas.flatMap(a => a.tools)
  const usable = all.filter(tool => !unavailable(tool)).length
  const role = ({ viewer: t('Viewer'), oncall: t('On call'), operator: t('Operator'), owner: t('Owner') } as Record<string, string>)[me.role ?? ''] ?? me.role ?? ''
  let summary
  if (me.kind === 'person') {
    summary = usable === all.length
      ? t('You ({role}) can use all {total} tools. An agent you connect never gets more than you have.', { role, total: all.length })
      : t('You ({role}) can use {count} of the {total} tools. An agent you connect never gets more than you have.', { role, count: usable, total: all.length })
  } else {
    summary = t('This sign-in can use {count} of the {total} tools.', { count: usable, total: all.length })
  }

  const q = query.trim().toLowerCase()
  const shown = areas
    .map(a => ({ ...a, tools: a.tools.filter(tool => (!mineOnly || !unavailable(tool)) && (!q || tool.name.includes(q) || t(tool.summary).toLowerCase().includes(q))) }))
    .filter(a => a.tools.length > 0)

  return (
    <div className="page-stack">
      <PageHeader title={t('MCP')} />

      <section className="panel">
        <div className="panel-head">
          <h2>{t('Connect a client')}</h2>
          <Mono>{mcp}</Mono>
        </div>
        <p className="field-help">{t('Add Beacon to the client, then sign in from it: your browser opens here and you allow it as one of your agents. No token to copy.')}</p>
        <div className="connect-grid">
          <CopyCode title="Claude Code" code={`claude mcp add --transport http --scope user beacon ${mcp}`} />
          <CopyCode title="Codex" code={`codex mcp add beacon --url ${mcp}`} />
          <CopyCode title={t('Other MCP clients')} code={mcp} />
        </div>
        <p className="field-help">
          {t('Each client you connect signs in as one of your agents: a new one, or the one whose name you enter in the browser. You can see them and revoke their sign-ins here:')}{' '}
          <a href={href('/agents')}>{t('Agents')}</a>
        </p>
        <p className="field-help">{t("A program that cannot sign in sends an agent's token in the Authorization header instead; each agent's tokens are on its page.")}</p>
      </section>

      <section className="access-section">
        <div className="section-heading"><h2>{t('Tools')}</h2></div>
        <p className="connect-summary">{summary}</p>
        <div className="toolbar-row connect-filters">
          <div className="search-input-wrap">
            <Icon name="search" size="xs" />
            <input type="search" value={query} onChange={e => setQuery(e.target.value)} placeholder={t('Search')} aria-label={t('Search')} />
          </div>
          <label className="toggle-pill">
            <input type="checkbox" checked={mineOnly} onChange={e => setMineOnly(e.target.checked)} />
            <span>{t('Available to me')}</span>
          </label>
        </div>
        {shown.length ? (
          <div className="area-list">
            {shown.map(area => (
              <article className="panel area-card" key={area.id}>
                <h3 className="area-title"><Icon name={area.icon} size="sm" /><span>{t(area.title)}</span></h3>
                <ul className="tool-grid">
                  {area.tools.map(tool => {
                    const why = unavailable(tool)
                    return (
                      <li key={tool.name} className={why ? 'tool-item is-off' : 'tool-item'}>
                        <div className="tool-line">
                          <code className="tool-name">{tool.name}</code>
                          {tool.access === 'write' && <span className="tool-tag" data-access="write">{t('Write')}</span>}
                          {tool.access === 'destructive' && <span className="tool-tag" data-access="destructive">{t('Destructive')}</span>}
                        </div>
                        <p>{t(tool.summary)}</p>
                        {why && <p className="tool-off"><Icon name="lock" size="xs" /><span>{why}</span></p>}
                      </li>
                    )
                  })}
                </ul>
              </article>
            ))}
          </div>
        ) : <EmptyState icon="search" title={t('No matching records')} />}
      </section>

      <section className="access-section">
        <div className="section-heading"><h2>{t('Prompts')}</h2></div>
        <ul className="tool-grid panel">
          {prompts.map(p => (
            <li key={p.name} className="tool-item">
              <div className="tool-line"><code className="tool-name">{p.name}</code><span>{t(p.title)}</span></div>
              <p>{t(p.description)}</p>
            </li>
          ))}
        </ul>
      </section>
    </div>
  )
}

export function ApiPage() {
  const { t } = useI18n()
  const me = useMe()
  const base = fullURL('/api/v1')

  return (
    <div className="page-stack">
      <PageHeader
        title={t('API')}
        actions={<a className="button" href={me.links.openapi} target="_blank" rel="noopener"><Icon name="external-link" size="xs" /><span>{t('OpenAPI document')}</span></a>}
      />

      <section className="panel">
        <div className="connect-grid">
          <CopyCode title={t('Base URL')} code={base} />
          <CopyCode title={t('Example')} code={`curl -H "Authorization: Bearer $BEACON_TOKEN" ${base}/me`} />
        </div>
        <p className="field-help">
          {t('Every request sends a token in the Authorization header. An agent\'s token is on its page; other tokens are on the Tokens page:')}{' '}
          <a href={href('/agents')}>{t('Agents')}</a>
          <span aria-hidden="true"> · </span>
          <a href={href('/tokens')}>{t('Tokens')}</a>
        </p>
        <p className="field-help">{t('Errors come back as JSON with a message and a stable code; the codes are listed in the OpenAPI document.')}</p>
      </section>

      <section className="access-section">
        <div className="section-heading"><h2>{t('Endpoints')}</h2></div>
        <div className="area-list">
          {areas.map(area => (
            <article className="panel table-panel area-card" key={area.id}>
              <div className="panel-head"><h3 className="area-title"><Icon name={area.icon} size="sm" /><span>{t(area.title)}</span></h3></div>
              <div className="table-scroll">
                <table className="resource-table endpoint-table">
                  <tbody>
                    {area.tools.map(tool => {
                      const [method, path] = tool.rest.split(' ')
                      return (
                        <tr key={tool.name}>
                          <td className="endpoint-cell"><span className="http-method" data-method={method}>{method}</span><code>{path}</code></td>
                          <td>{t(tool.summary)}</td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            </article>
          ))}
        </div>
      </section>
    </div>
  )
}
