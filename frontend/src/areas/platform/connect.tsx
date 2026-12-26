// The two ways a program connects to Beacon, a page each: MCP (/mcp: Claude Code, Codex and other
// clients, and the tools they get) and the REST API (/api: its address, how to authenticate, and the
// routes the tools stand for). Who the caller is and what Beacon offers come from GET /api/v1/me; the
// tools are listed here, by the areas MCP groups them in (internal/api/tools.go has the same names,
// which a test keeps in step).
import { useState } from 'react'
import { Icon } from '../../icons'
import { msg, useI18n } from '../../lib/i18n'
import { fullURL, href, Link } from '../../lib/router'
import { useMe } from '../../lib/session'
import type { Me } from '../../lib/session'
import { EmptyState, PageHeader } from '../../ui'
import { scopeText } from '../../lib/words'
import { CopyLine, SettingsGroup, SettingsPage } from './parts'

type Access = 'read' | 'write' | 'destructive'
type Feature = keyof Me['features']
type Tool = { name: string; rest: string; access: Access; scopes?: string[]; feature?: Feature; summary: string }
type Area = { id: string; title: string; icon: string; tools: Tool[] }

const machine = (name: string, rest: string, access: Access, summary: string, scopes = ['machines:ssh']): Tool =>
  ({ name, rest, access, scopes, feature: 'ssh', summary })

const areas: Area[] = [
  { id: 'identity', title: msg('Identity'), icon: 'users', tools: [
    { name: 'whoami', rest: 'GET /api/v1/me', access: 'read', summary: msg('Inspect caller identity, owner, preset, effective scopes, machines and credential expiry.') },
    { name: 'request_input', rest: 'POST /api/v1/inputs', access: 'write', summary: msg('Ask a person to fill in a value the agent should not see, for a call it prepared.') },
  ] },
  { id: 'overview', title: msg('Overview'), icon: 'layout-dashboard', tools: [
    { name: 'get_overview', rest: 'GET /api/v1/overview', access: 'read', summary: msg('Read outages, uptime against the period before, changes, sessions and what expires soon.') },
    { name: 'get_setup', rest: 'GET /api/v1/setup', access: 'read', summary: msg('Read what this Beacon still needs, and how to do each step.') },
  ] },
  { id: 'alerts', title: msg('Alerts'), icon: 'triangle-alert', tools: [
    { name: 'list_alerts', rest: 'GET /api/v1/alerts', access: 'read', scopes: ['status:read'], summary: msg('List alert groups by state: firing, unacknowledged, silenced or resolved.') },
    { name: 'get_alert', rest: 'GET /api/v1/alerts/{id}', access: 'read', scopes: ['status:read'], summary: msg('Read one alert group with its evidence from every location, timeline, silences and outcomes.') },
    { name: 'ack_alert', rest: 'POST /api/v1/alerts/{id}/ack', access: 'write', scopes: ['alerts:write'], summary: msg('Acknowledge a firing alert group with an optional note.') },
    { name: 'raise_alert', rest: 'POST /api/v1/alerts', access: 'write', scopes: ['alerts:write', 'alerts:raise'], summary: msg('Raise an alert about what no monitor watches, or end one it raised.') },
    { name: 'add_note', rest: 'POST /api/v1/alerts/{id}/notes', access: 'write', scopes: ['alerts:write', 'alerts:raise'], summary: msg("Post a note on an alert group (prefix 'public:' for public status pages).") },
    { name: 'silence_alert', rest: 'POST /api/v1/alerts/{id}/silence', access: 'write', scopes: ['alerts:write'], summary: msg('Silence a firing alert group for up to 24 hours with a reason.') },
    { name: 'expire_silence', rest: 'DELETE /api/v1/silences/{id}', access: 'destructive', scopes: ['alerts:write'], summary: msg('End an active silence immediately.') },
    { name: 'probe_now', rest: 'POST /api/v1/probe-now', access: 'write', scopes: ['alerts:write'], feature: 'probe_now', summary: msg('Trigger immediate multi-location checks for an alert, target or service.') },
  ] },
  { id: 'monitors', title: msg('Monitors'), icon: 'activity', tools: [
    { name: 'list_monitors', rest: 'GET /api/v1/monitors', access: 'read', scopes: ['status:read', 'config:write'], feature: 'config', summary: msg('List monitors with their state, failing locations and 24-hour uptime.') },
    { name: 'get_monitor', rest: 'GET /api/v1/monitors/{id}', access: 'read', scopes: ['status:read', 'config:write'], feature: 'config', summary: msg("Read one monitor's settings, latest checks, uptime, locations and events.") },
    { name: 'save_monitor', rest: 'PUT /api/v1/monitors/{id}', access: 'write', scopes: ['config:write'], feature: 'config', summary: msg('Add or change a monitor, checked and versioned.') },
    { name: 'delete_monitor', rest: 'DELETE /api/v1/monitors/{id}', access: 'destructive', scopes: ['config:write'], feature: 'config', summary: msg('Remove a monitor and resolve its alerts.') },
    { name: 'schedule_maintenance', rest: 'POST /api/v1/maintenance', access: 'write', scopes: ['maintenance:write'], summary: msg('Schedule a maintenance window, or end one early or call it off (end).') },
  ] },
  { id: 'machines', title: msg('Machines'), icon: 'server', tools: [
    machine('list_machines', 'GET /api/v1/machines', 'read', msg('List enrolled machines, reachability, connector status and SSH jump configuration.'), ['status:read', 'machines:ssh']),
    machine('run_command', 'POST /api/v1/machines/{name}/run', 'destructive', msg('Run a shell command on an enrolled machine with recorded session output.')),
    machine('get_job', 'GET /api/v1/jobs/{id}', 'read', msg("Follow or stop a job on several machines, with each one's output so far."), ['sessions:read', 'machines:ssh']),
    machine('run_job', 'POST /api/v1/alerts/{id}/jobs', 'destructive', msg("Run one of your owner's saved jobs, for an alert or on its own.")),
    machine('read_file', 'GET /api/v1/machines/{name}/files/text', 'read', msg('Read numbered lines from a text file on a machine.')),
    machine('write_file', 'PUT /api/v1/machines/{name}/files/text', 'destructive', msg('Write a text file (up to 1 MiB) on a machine.')),
    machine('edit_file', 'PATCH /api/v1/machines/{name}/files/text', 'destructive', msg('Replace an exact string in a text file on a machine.')),
    machine('search_files', 'POST /api/v1/machines/{name}/search', 'read', msg('Search text files under an absolute directory on a machine.')),
    machine('save_machine', 'POST /api/v1/machines', 'write', msg('Add a machine, or change its accounts, groups, labels, note or critical flag.'), ['machines:write']),
    machine('remove_machine', 'DELETE /api/v1/machines/{name}', 'destructive', msg('Remove an enrolled machine while keeping recorded sessions.'), ['machines:write']),
  ] },
  { id: 'sessions', title: msg('Sessions'), icon: 'terminal', tools: [
    machine('list_sessions', 'GET /api/v1/sessions', 'read', msg('List recorded SSH and tool sessions within your machine scope.'), ['status:read', 'machines:ssh']),
    machine('get_session', 'GET /api/v1/sessions/{id}', 'read', msg("Read a session's transcript and recording state, one command's output in pages, or a file's diff."), ['sessions:read', 'machines:ssh']),
    machine('get_timeline', 'GET /api/v1/timeline', 'read', msg('Read what happened in a window, by machine, cluster, actor, agent run or alert.'), ['status:read', 'sessions:read', 'machines:ssh', 'kubernetes:access']),
  ] },
  { id: 'vault', title: msg('Vault'), icon: 'lock', tools: [
    { name: 'list_secrets', rest: 'GET /api/v1/vault/items', access: 'read', scopes: ['secrets:use'], feature: 'vault', summary: msg('List the vault items granted to the caller, without their secrets.') },
    { name: 'use_secret', rest: 'POST /api/v1/vault/items/{id}/use', access: 'write', scopes: ['secrets:use'], feature: 'vault', summary: msg("Send a granted API credential's request with its secret, which the caller never sees.") },
    { name: 'read_secret', rest: 'POST /api/v1/vault/items/{id}/reveal', access: 'write', scopes: ['secrets:use'], feature: 'vault', summary: msg("Read a vault item's secrets and current TOTP code under a read grant, recording the reason in audit.") },
    { name: 'save_secret', rest: 'POST /api/v1/vault/items', access: 'write', scopes: ['secrets:use'], feature: 'vault', summary: msg('Add a vault item, or change one, under an edit grant.') },
    { name: 'delete_secret', rest: 'DELETE /api/v1/vault/items/{id}', access: 'destructive', scopes: ['secrets:use'], feature: 'vault', summary: msg('Move a vault item to the trash under an edit grant.') },
  ] },
  { id: 'api', title: msg('API'), icon: 'braces', tools: [
    { name: 'search_api', rest: 'GET /api/v1/openapi.yaml', access: 'read', summary: msg('Find an operation of the REST API, with what it takes.') },
    { name: 'call_api', rest: 'GET /api/v1/openapi.yaml', access: 'destructive', summary: msg('Make a request to the REST API, with the caller’s own permissions.') },
  ] },
]

const prompts = [
  { name: 'triage_alert', title: msg('Triage firing alert'), description: msg('Collect evidence, correlate recent changes, inspect machines read-only and post findings.') },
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

// CopyRow is something to copy, by its name.
function CopyRow({ name, text }: { name: string; text: string }) {
  return <div className="setting-row"><span className="setting-label">{name}</span><CopyLine text={text} /></div>
}

function areaTitle(t: (s: string) => string, area: Area) {
  return <><Icon name={area.icon} size="sm" /><span>{t(area.title)}</span></>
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
  const role = ({ viewer: t('Viewer'), auditor: t('Auditor'), oncall: t('User'), operator: t('Operator'), owner: t('Owner') } as Record<string, string>)[me.role ?? ''] ?? me.role ?? ''
  let summary
  if (me.kind === 'person') {
    summary = usable === all.length
      ? t('You ({role}) can use all {total} tools.', { role, total: all.length })
      : t('You ({role}) can use {count} of the {total} tools.', { role, count: usable, total: all.length })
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

      <SettingsPage>
        <SettingsGroup title={t('Connect a client')}>
          <p className="setting-line">{t('Add Beacon to the client, then sign in from it.')}</p>
          <CopyRow name="Claude Code" text={`claude mcp add --transport http --scope user beacon ${mcp}`} />
          <CopyRow name="Codex" text={`codex mcp add beacon --url ${mcp}`} />
          <CopyRow name={t('Other MCP clients')} text={mcp} />
          <p className="setting-line">
            {t('A client that cannot sign in uses an agent’s token.')}{' '}
            <Link href={href('/agents')}>{t('Agents')}</Link>
          </p>
        </SettingsGroup>

        <header className="settings-part">
          <h2>{t('Tools')}</h2>
          <span>{summary}</span>
          <div className="settings-part-tools">
            <label className="choice">
              <input type="checkbox" checked={mineOnly} onChange={e => setMineOnly(e.target.checked)} />
              <span>{t('Available to me')}</span>
            </label>
            <div className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input type="search" value={query} onChange={e => setQuery(e.target.value)} placeholder={t('Search')} aria-label={t('Search')} />
            </div>
          </div>
        </header>
        {shown.length ? shown.map(area => (
          <SettingsGroup key={area.id} title={areaTitle(t, area)}>
            <ul className="tool-rows">
              {area.tools.map(tool => {
                const why = unavailable(tool)
                return (
                  <li key={tool.name} data-off={why ? 'true' : undefined}>
                    <code>{tool.name}</code>
                    <span>{t(tool.summary)}{why && <small><Icon name="lock" size="xs" />{why}</small>}</span>
                    {tool.access !== 'read' && <span className="tag">{tool.access === 'write' ? t('Write') : t('Destructive')}</span>}
                  </li>
                )
              })}
            </ul>
          </SettingsGroup>
        )) : <EmptyState icon="search" title={t('No matching records')} />}

        <SettingsGroup title={t('Prompts')}>
          <ul className="tool-rows">
            {prompts.map(p => <li key={p.name}><code>{p.name}</code><span><strong>{t(p.title)}</strong> {t(p.description)}</span></li>)}
          </ul>
        </SettingsGroup>
      </SettingsPage>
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

      <SettingsPage>
        <SettingsGroup title={t('Address')}>
          <CopyRow name={t('Base URL')} text={base} />
          <CopyRow name={t('Example')} text={`curl -H "Authorization: Bearer $BEACON_TOKEN" ${base}/me`} />
          <p className="setting-line">
            {t('Send a token in the Authorization header.')}{' '}
            <Link href={href('/agents')}>{t('Agents')}</Link>
            <span aria-hidden="true"> · </span>
            <Link href={href('/tokens')}>{t('Tokens')}</Link>
          </p>
        </SettingsGroup>

        <header className="settings-part"><h2>{t('Endpoints')}</h2></header>
        {areas.filter(area => area.id !== 'api').map(area => (
          <SettingsGroup key={area.id} title={areaTitle(t, area)}>
            <ul className="tool-rows" data-routes="true">
              {area.tools.map(tool => {
                const [method, path] = tool.rest.split(' ')
                return <li key={tool.name}><code><b>{method}</b>{path}</code><span>{t(tool.summary)}</span></li>
              })}
            </ul>
          </SettingsGroup>
        ))}
      </SettingsPage>
    </div>
  )
}
