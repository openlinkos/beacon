// The monitor form (/monitors/new, /monitors/:id/edit): the type first, then what to check, how often
// and from where, what counts as up, who is told, and the type's own settings, in sections. Saving sends
// the whole monitor (POST /monitors, or PUT /monitors/{id} with the version it was read at); the API's
// config.invalid says which field is wrong, in words.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { EmptyState, Field, PageHeader, SkeletonRows, Tag, copyText, toast } from '../../ui'
import {
  gamePorts, gameWords, kafkaMechanisms, monitorTypes, providerWords, regionWords, servicePorts, serviceTypes, severities, severityWords, snmpAuthProtocols, snmpPrivProtocols,
  typeWords, useDockerHosts, useLocations,
} from './shared'
import type {
  BrowserSettings, DockerHost, GRPCSettings, HTTPSettings, KafkaSettings, MongoSettings, Monitor, MonitorItem, MonitorList, MonitorTag, MonitorType, MQTTSettings, RabbitMQSettings,
  RADIUSSettings, ServiceType, SNMPSettings, SQLSettings, TagView,
} from './shared'

type Channel = { id: string; name: string; type: string; default: boolean; disabled: boolean }

const typeIcons: Record<MonitorType, string> = {
  http: 'globe', browser: 'monitor', tcp: 'plug', ping: 'radio', tailscale: 'radar', dns: 'search', push: 'upload', postgres: 'database', mysql: 'cylinder', sqlserver: 'server',
  mongodb: 'leaf', redis: 'database-zap', mqtt: 'radio-tower', rabbitmq: 'inbox', kafka: 'workflow', smtp: 'mail', grpc: 'heart-pulse',
  docker: 'container', snmp: 'network', radius: 'key-round', game: 'gamepad', registry: 'layers', git: 'git-commit', rdap: 'calendar-clock',
  group: 'group',
}

const targetHelp: Partial<Record<MonitorType, string>> = {
  http: 'https://example.com/healthz',
  browser: 'https://shop.example.com/',
  tcp: 'example.com:443',
  ping: 'example.com',
  tailscale: 'nas',
  dns: 'example.com',
  postgres: 'db.example.com',
  mysql: 'db.example.com',
  sqlserver: 'sql.example.com',
  mongodb: 'mongo.example.com',
  redis: 'cache.example.com',
  mqtt: 'broker.example.com',
  rabbitmq: 'https://rabbit.example.com:15672',
  kafka: 'kafka.example.com:9092',
  smtp: 'mail.example.com:587',
  grpc: 'grpc.example.com:443',
  docker: 'web',
  snmp: 'switch.example.com',
  radius: 'radius.example.com',
  game: 'play.example.com',
  registry: 'https://registry.example.com',
  git: 'https://git.example.com/team/repo.git',
  rdap: 'example.com',
}

function isService(type: MonitorType): type is ServiceType {
  return (serviceTypes as MonitorType[]).includes(type)
}

// usesTLS says whether the monitor's check speaks TLS, and so has a certificate to warn of.
function usesTLS(m: Monitor, dockerHosts: DockerHost[] = []): boolean {
  if (m.type === 'http' || m.type === 'tcp') return true
  if (m.type === 'docker') return !!dockerHosts.find(h => h.name === m.docker?.host)?.tls
  if (m.type === 'grpc') return !m.grpc?.plaintext
  if (m.type === 'rabbitmq') return [m.target ?? '', ...(m.rabbitmq?.nodes ?? [])].some(u => u.startsWith('https://'))
  if (!isService(m.type)) return false
  const s = m[m.type] as { tls?: boolean; starttls?: boolean } | undefined
  return !!(s?.tls || s?.starttls)
}

// servicePort is the port a service monitor's probe uses when the target names none.
function servicePort(m: Monitor): number | undefined {
  if (!isService(m.type)) return undefined
  const s = m[m.type] as { tls?: boolean } | undefined
  return servicePorts[m.type][s?.tls ? 1 : 0]
}

const operators = ['==', '!=', '<', '<=', '>', '>=', 'contains']
const dnsTypes = ['A', 'AAAA', 'CNAME', 'MX', 'NS', 'TXT', 'SRV', 'PTR', 'CAA', 'SOA']

function blank(type: MonitorType): Monitor {
  return { id: '', name: '', type, interval: type === 'push' ? 300 : 60, retries: 1, severity: 'critical' }
}

export function MonitorFormPage({ id }: { id?: string }) {
  const { t } = useI18n()
  const list = useResource<MonitorList>('/monitors')
  const existing = id ? list.data?.monitors.find(m => m.id === id) : undefined
  if (id && list.loading) return <SkeletonRows rows={10} />
  if (id && list.data && !existing) {
    return <EmptyState icon="search" title={t('There is no monitor called {name}.', { name: id })}>{t('It may have been removed.')}</EmptyState>
  }
  return <MonitorForm key={id ?? 'new'} existing={existing} version={list.data?.version ?? 0} monitors={list.data?.monitors ?? []} />
}

function strip(m: MonitorItem): Monitor {
  const { state: _state, push_path: _p, has_push_token: _h, ...rest } = m
  return rest
}

function MonitorForm({ existing, version, monitors }: { existing?: MonitorItem; version: number; monitors: MonitorItem[] }) {
  const { t } = useI18n()
  const initial = useMemo(() => (existing ? strip(existing) : blank('http')), [existing])
  const [m, setM] = useState<Monitor>(initial)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [pushPath, setPushPath] = useState('')
  const { locations } = useLocations()
  const { hosts: dockerHosts } = useDockerHosts(m.type === 'docker')
  const tags = useResource<{ tags: TagView[] }>('/tags')
  const channels = useResource<{ channels: Channel[] }>('/notification-channels')
  const changed = JSON.stringify(m) !== JSON.stringify(initial)
  const groups = monitors.filter(x => x.type === 'group' && x.id !== m.id)

  useEffect(() => {
    // A new monitor names the default channels unless chosen otherwise.
    if (!existing && channels.data && m.channels === undefined) {
      const defaults = channels.data.channels.filter(c => c.default && !c.disabled).map(c => c.id)
      if (defaults.length) setM(x => ({ ...x, channels: defaults }))
    }
  }, [channels.data, existing, m.channels])

  const set = <K extends keyof Monitor>(k: K, v: Monitor[K]) => setM(x => ({ ...x, [k]: v }))
  const fallbackName = existing ? '' : nameFrom(m)
  const setHTTP = (patch: Partial<NonNullable<Monitor['http']>>) => setM(x => ({ ...x, http: clean({ ...x.http, ...patch }) }))
  const probes = m.type !== 'push' && m.type !== 'group'

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const body = tidy({ ...m, name: m.name.trim() || fallbackName })
      const out = existing
        ? await api.put<{ monitor: { id: string } }>('/monitors/' + encodeURIComponent(existing.id), body, { query: { if_version: version } })
        : await api.post<{ monitor: { id: string }; push_token?: { secret: string } }>('/monitors', body)
      toast(existing ? t('Monitor {name} saved', { name: body.name }) : t('Monitor {name} added', { name: body.name }))
      const added = out as { monitor: { id: string }; push_token?: { secret: string } }
      if (!existing && added.push_token) {
        setPushPath('/api/v1/push/' + added.push_token.secret)
        return
      }
      navigate(href('/monitors/' + encodeURIComponent(out.monitor.id)))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'config.conflict') setProblem(t('Someone changed the monitors meanwhile. Reload the page and make your change again.'))
      else setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  if (pushPath) {
    return (
      <div className="page-stack mon-form-page">
        <PageHeader title={t('Monitor {name} added', { name: m.name })} />
        <section className="mon-card">
          <h2 className="mon-section-title">{t('Push address')}</h2>
          <p>{t('The job reports with GET or POST to this path on the gateway (port 17006). The token is shown only now.')}</p>
          <p><code className="mon-code">{pushPath}</code> <button type="button" className="button btn-sm" onClick={() => void copyText(pushPath, t('Copied'), true)}>{t('Copy')}</button></p>
          <p className="muted-text">{t('Add ?status=down&msg=… to report a failure, and &ping=… for how long the job took in milliseconds.')}</p>
          <button type="button" className="button primary" onClick={() => navigate(href('/monitors'))}>{t('Done')}</button>
        </section>
      </div>
    )
  }

  const cancel = () => navigate(href(existing ? '/monitors/' + encodeURIComponent(existing.id) : '/monitors'))
  return (
    <form className="page-stack mon-form-page" onSubmit={save}>
      <PageHeader title={existing ? t('Edit {name}', { name: existing.name }) : t('Add monitor')} />

      <Section title={t('Type')}>
        <div className="mon-types" role="radiogroup" aria-label={t('Type')}>
          {monitorTypes.map(ty => (
            <button
              key={ty}
              type="button"
              role="radio"
              aria-checked={m.type === ty}
              className="mon-type"
              disabled={!!existing && existing.type !== ty}
              onClick={() => setM(x => ({ ...blank(ty), ...keepCommon(x), type: ty }))}
            >
              <Icon name={typeIcons[ty]} size="sm" />
              <span>{t(typeWords[ty])}</span>
            </button>
          ))}
        </div>
      </Section>

      <Section title={t('What to check')}>
        <div className="form-row">
          <Field label={t('Name')} htmlFor="mon-name" help={fallbackName ? t('{name} when left empty.', { name: fallbackName }) : undefined}>
            <input id="mon-name" required={!fallbackName} maxLength={150} value={m.name} placeholder={fallbackName} onChange={e => set('name', e.target.value)} />
          </Field>
          {!existing && (
            <Field label={t('ID')} htmlFor="mon-id" help={t('Lower-case; from the name when left empty. It names the monitor in alerts and cannot be changed.')}>
              <input id="mon-id" value={m.id} spellCheck={false} autoComplete="off" onChange={e => set('id', e.target.value.toLowerCase())} />
            </Field>
          )}
        </div>
        {m.type !== 'push' && m.type !== 'group' && (
          <Field
            label={targetLabel(t, m.type)}
            htmlFor="mon-target"
            help={isService(m.type) ? t('Port {port} when left out.', { port: servicePort(m) ?? '' })
              : m.type === 'docker' ? t('Its name or ID, as docker ps shows it.')
              : m.type === 'tailscale' ? t('Its Tailscale address, MagicDNS name or host name, as tailscale status shows it.')
              : m.type === 'rabbitmq' ? t('The first node’s management API, which the management plugin serves on port 15672.')
              : m.type === 'game' ? (m.game?.protocol && gamePorts[m.game.protocol] ? t('Port {port} when left out.', { port: gamePorts[m.game.protocol] })
                : t('Port 25565, or the name’s SRV record, when left out.'))
              : undefined}
          >
            <input id="mon-target" required value={m.target ?? ''} placeholder={targetHelp[m.type]} spellCheck={false} onChange={e => set('target', e.target.value.trim())} />
          </Field>
        )}
        <Field label={t('Description')} htmlFor="mon-description">
          <textarea id="mon-description" rows={2} maxLength={2000} value={m.description ?? ''} onChange={e => set('description', e.target.value || undefined)} />
        </Field>
        {groups.length > 0 && (
          <Field label={t('Group')} htmlFor="mon-parent">
            <select id="mon-parent" value={m.parent ?? ''} onChange={e => set('parent', e.target.value || undefined)}>
              <option value="">{t('None')}</option>
              {groups.map(g => <option key={g.id} value={g.id}>{g.name}</option>)}
            </select>
          </Field>
        )}
      </Section>

      {m.type === 'http' && (
        <>
          <HTTPSection m={m} setHTTP={setHTTP} />
          <HTTPAuthSection m={m} setHTTP={setHTTP} />
          <ProxySection m={m} setHTTP={setHTTP} />
        </>
      )}
      {m.type === 'browser' && <BrowserSection value={m.browser} onChange={v => set('browser', clean(v))} />}
      {m.type === 'tcp' && (
        <Section title={t('TCP')}>
          <Check label={t('Over TLS')} checked={!!m.tcp?.tls} onChange={v => set('tcp', clean({ ...m.tcp, tls: v || undefined }))} />
          {m.tcp?.tls && <Check label={t('Accept any certificate')} checked={!!m.tcp?.ignore_tls} onChange={v => set('tcp', clean({ ...m.tcp, ignore_tls: v || undefined }))} />}
        </Section>
      )}
      {m.type === 'ping' && (
        <Section title={t('Ping')}>
          <Field label={t('Packets')} htmlFor="mon-packets">
            <input id="mon-packets" type="number" min={1} max={10} value={m.ping?.packets ?? ''} placeholder="3" onChange={e => set('ping', clean({ packets: num(e.target.value) }))} />
          </Field>
        </Section>
      )}
      {m.type === 'tailscale' && (
        <Section title={t(typeWords.tailscale)}>
          <p className="muted-text">{t('Each location you choose below pings the node through the Tailscale on its own host, as tailscale ping does: up on a pong. The response time is the pong’s, and each check says whether the path was direct or relayed through DERP.')}</p>
          <p className="muted-text">{t('The probe asks tailscaled’s local API on its socket, which any local user may use, or else runs the tailscale command; it needs no key of its own.')}</p>
        </Section>
      )}
      {m.type === 'dns' && (
        <Section title={t('DNS')}>
          <div className="form-row">
            <Field label={t('Record type')} htmlFor="mon-rr">
              <select id="mon-rr" value={m.dns?.record_type ?? 'A'} onChange={e => set('dns', clean({ ...m.dns, record_type: e.target.value === 'A' ? undefined : e.target.value }))}>
                {dnsTypes.map(x => <option key={x}>{x}</option>)}
              </select>
            </Field>
            <Field label={t('Resolver')} htmlFor="mon-resolver" help={t('Such as 1.1.1.1:53; the probe’s own when left empty.')}>
              <input id="mon-resolver" value={m.dns?.resolver ?? ''} spellCheck={false} onChange={e => set('dns', clean({ ...m.dns, resolver: e.target.value || undefined }))} />
            </Field>
          </div>
          <Field label={t('Expected answers')} htmlFor="mon-expected" help={t('One per line; any answer passes when left empty.')}>
            <textarea id="mon-expected" rows={2} value={(m.dns?.expected ?? []).join('\n')} onChange={e => set('dns', clean({ ...m.dns, expected: lines(e.target.value) }))} />
          </Field>
        </Section>
      )}
      {m.type === 'registry' && (
        <Section title={t('Container registry')}>
          <div className="form-row">
            <Field label={t('Repository')} htmlFor="mon-repo"><input id="mon-repo" required value={m.registry?.repository ?? ''} placeholder="library/nginx" onChange={e => set('registry', { ...m.registry, repository: e.target.value })} /></Field>
            <Field label={t('Tag or digest')} htmlFor="mon-ref"><input id="mon-ref" value={m.registry?.reference ?? ''} placeholder="latest" onChange={e => set('registry', { ...m.registry!, reference: e.target.value || undefined })} /></Field>
          </div>
          <Credentials value={m.registry} onChange={v => set('registry', { repository: m.registry?.repository ?? '', reference: m.registry?.reference, ...v })} />
        </Section>
      )}
      {m.type === 'git' && (
        <Section title={t('Git repository')}>
          <Credentials value={m.git} onChange={v => set('git', clean(v))} />
        </Section>
      )}
      {m.type === 'rdap' && (
        <Section title={t('Domain expiry')}>
          <Field label={t('RDAP server')} htmlFor="mon-rdap" help={t('The registry’s own, from the IANA list, when left empty.')}>
            <input id="mon-rdap" value={m.rdap?.server ?? ''} placeholder="https://rdap.example.com" onChange={e => set('rdap', clean({ server: e.target.value || undefined }))} />
          </Field>
        </Section>
      )}
      {(m.type === 'postgres' || m.type === 'mysql' || m.type === 'sqlserver') && (
        <SQLSection type={m.type} value={m[m.type]} onChange={v => set(m.type as 'postgres' | 'mysql' | 'sqlserver', clean(v))} />
      )}
      {m.type === 'rabbitmq' && <RabbitMQSection value={m.rabbitmq} https={usesTLS(m)} onChange={v => set('rabbitmq', clean(v))} />}
      {m.type === 'kafka' && <KafkaSection value={m.kafka} onChange={v => set('kafka', clean(v))} />}
      {m.type === 'snmp' && <SNMPSection value={m.snmp} onChange={v => set('snmp', clean(v))} />}
      {m.type === 'radius' && <RADIUSSection value={m.radius} onChange={v => set('radius', clean(v))} />}
      {m.type === 'game' && (
        <Section title={t(typeWords.game)}>
          <Field label={t('Game')} htmlFor="mon-game-protocol"
            help={t('Minecraft: Java edition’s server list ping, over TCP; Bedrock edition’s unconnected ping, over UDP. Source engine: the A2S_INFO query that Counter-Strike, Team Fortress 2, Garry’s Mod, Rust and many others answer, over UDP. id Tech 3: getstatus, over UDP. FiveM and RedM: the server’s info.json and players.json, over HTTP.')}>
            <select id="mon-game-protocol" required value={m.game?.protocol ?? ''} onChange={e => set('game', clean({ protocol: e.target.value || undefined }))}>
              <option value="">{t('Choose…')}</option>
              {Object.entries(gameWords).map(([k, w]) => <option key={k} value={k}>{t(w)}</option>)}
            </select>
          </Field>
          <p className="muted-text">{t('Up when the server answers with its status; the players online and the most it takes show on each check.')}</p>
        </Section>
      )}
      {(m.type === 'redis' || m.type === 'mqtt') && (
        <LoginSection type={m.type} value={m[m.type]} onChange={v => set(m.type as 'redis' | 'mqtt', clean(v))} />
      )}
      {m.type === 'mongodb' && <MongoSection value={m.mongodb} onChange={v => set('mongodb', clean(v))} />}
      {m.type === 'grpc' && <GRPCSection value={m.grpc} onChange={v => set('grpc', clean(v))} />}
      {m.type === 'docker' && <DockerSection value={m.docker} onChange={v => setM(x => ({ ...x, docker: clean(v), ip_version: v.host ? x.ip_version : undefined }))} />}
      {m.type === 'smtp' && (
        <Section title={t(typeWords.smtp)}>
          <Field label={t('Security')} htmlFor="mon-smtp-security">
            <select id="mon-smtp-security" value={m.smtp?.starttls ? 'starttls' : m.smtp?.tls ? 'tls' : 'none'}
              onChange={e => set('smtp', clean({ ...m.smtp, starttls: e.target.value === 'starttls' || undefined, tls: e.target.value === 'tls' || undefined }))}>
              <option value="none">{t('None')}</option>
              <option value="starttls">STARTTLS</option>
              <option value="tls">{t('TLS from the start (port 465)')}</option>
            </select>
          </Field>
          {(m.smtp?.tls || m.smtp?.starttls) && (
            <Check label={t('Accept any certificate')} checked={!!m.smtp?.ignore_tls} onChange={v => set('smtp', clean({ ...m.smtp, ignore_tls: v || undefined }))} />
          )}
          <p className="muted-text">{t('The probe reads the greeting and says EHLO; it sends no mail and never signs in.')}</p>
        </Section>
      )}

      <Section title={t('How often')}>
        <div className="form-row">
          <Field label={m.type === 'push' ? t('Expect a push every (seconds)') : t('Check every (seconds)')} htmlFor="mon-interval">
            <input id="mon-interval" type="number" min={20} required value={m.interval} onChange={e => set('interval', num(e.target.value) ?? 60)} />
          </Field>
          <Field label={t('Retries')} htmlFor="mon-retries" help={t('Failed checks in a row, beyond the first, before it is down.')}>
            <input id="mon-retries" type="number" min={0} max={10} value={m.retries} onChange={e => set('retries', num(e.target.value) ?? 0)} />
          </Field>
          {probes && (
            <Field label={t('Retry every (seconds)')} htmlFor="mon-retry">
              <input id="mon-retry" type="number" min={20} value={m.retry_interval ?? ''} placeholder={String(m.interval)} onChange={e => set('retry_interval', num(e.target.value))} />
            </Field>
          )}
          {probes && (
            <Field label={t('Timeout (seconds)')} htmlFor="mon-timeout">
              <input id="mon-timeout" type="number" min={1} max={120} value={m.timeout ?? ''} placeholder="20" onChange={e => set('timeout', num(e.target.value))} />
            </Field>
          )}
        </div>
      </Section>

      {probes && (
        <Section title={t('From where')}>
          <p className="muted-text">{m.type === 'docker' && !m.docker?.host
            ? t('Choose at least one location: those whose hosts run the container.')
            : m.type === 'browser'
              ? t('Choose at least one location: those whose probes were given a browser. A probe without one fails the check with the reason browser.')
              : m.type === 'tailscale'
                ? t('Choose at least one location: those whose hosts are in the tailnet. A probe without Tailscale fails the check with the reason tailscale.')
                : t('Every probe location when none is chosen. A monitor is down when at least two locations, and half of those reporting, agree, or when the only one reporting fails it.')}</p>
          <div className="mon-checks">
            {locations.map(l => (
              <Check
                key={l.id}
                label={l.name || l.id}
                hint={t(regionWords[l.region] ?? l.region)}
                checked={(m.locations ?? []).includes(l.id)}
                onChange={v => set('locations', toggle(m.locations, l.id, v))}
              />
            ))}
            {locations.length === 0 && <p className="muted-text">{t('No probe location is registered yet.')}</p>}
          </div>
          {(m.type !== 'docker' || !!m.docker?.host) && m.type !== 'dns' && m.type !== 'browser' && m.type !== 'tailscale' && (
            <Field label={t('IP version')} htmlFor="mon-ip" help={t('Which addresses of the target the probes connect to.')}>
              <select id="mon-ip" value={m.ip_version ?? ''} onChange={e => set('ip_version', e.target.value || undefined)}>
                <option value="">{t('IPv4, or IPv6 when there is no IPv4 address')}</option>
                <option value="ip4">{t('IPv4 only')}</option>
                <option value="ip6">{t('IPv6 only')}</option>
              </select>
            </Field>
          )}
        </Section>
      )}

      <Section title={t('Alerts')}>
        <div className="form-row">
          <Field label={t('Severity')} htmlFor="mon-severity">
            <select id="mon-severity" value={m.severity} onChange={e => set('severity', e.target.value)}>
              {severities.map(s => <option key={s} value={s}>{t(severityWords[s])}</option>)}
            </select>
          </Field>
          <Field label={t('Remind every (checks)')} htmlFor="mon-resend" help={t('While it stays down; never when left empty.')}>
            <input id="mon-resend" type="number" min={0} max={1000} value={m.resend_interval ?? ''} onChange={e => set('resend_interval', num(e.target.value))} />
          </Field>
          {usesTLS(m, dockerHosts) && (
            <Field label={t('Certificate warning (days)')} htmlFor="mon-cert" help={t('Warn this many days before the certificate expires.')}>
              <input id="mon-cert" type="number" min={0} max={365} value={m.cert_expiry_days ?? ''} placeholder="14" onChange={e => set('cert_expiry_days', num(e.target.value))} />
            </Field>
          )}
        </div>
        {m.type !== 'group' && (
          <Check label={t('Upside down: up when the check fails')} checked={!!m.upside_down} onChange={v => set('upside_down', v || undefined)} />
        )}
        <Field label={t('Notification channels')}>
          <div className="mon-checks">
            {(channels.data?.channels ?? []).map(c => {
              const kind = t(providerWords[c.type] ?? c.type) // a channel named after its kind says it once
              return <Check key={c.id} label={c.name} hint={kind !== c.name ? kind : undefined} checked={(m.channels ?? []).includes(c.id)} onChange={v => set('channels', toggle(m.channels, c.id, v))} />
            })}
            {channels.data && channels.data.channels.length === 0 && (
              <p className="muted-text">{t('No notification channel yet: alerts reach the people on call only.')}</p>
            )}
          </div>
        </Field>
      </Section>

      <Section title={t('Tags')}>
        <TagEditor value={m.tags ?? []} known={tags.data?.tags ?? []} onChange={v => set('tags', v.length ? v : undefined)} />
      </Section>

      <div className="mon-form-foot">
        {problem && <p className="operation-error mon-form-problem" role="alert">{problem}</p>}
        <button type="button" className="button" onClick={cancel} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" className="button primary" disabled={busy || (!!existing && !changed)}>{existing ? t('Save') : t('Add monitor')}</button>
      </div>
    </form>
  )
}

type SetHTTP = (p: Partial<HTTPSettings>) => void

function HTTPSection({ m, setHTTP }: { m: Monitor; setHTTP: SetHTTP }) {
  const { t } = useI18n()
  const h = m.http ?? {}
  const setTLS = (p: Partial<NonNullable<HTTPSettings['tls_config']>>) => setHTTP({ tls_config: clean({ ...h.tls_config, ...p }) })
  const [mode, setMode] = useState<'none' | 'present' | 'absent' | 'json'>(h.json_query ? 'json' : h.keyword ? (h.keyword_absent ? 'absent' : 'present') : 'none')
  return (
    <Section title={t('HTTP request')}>
      <div className="form-row">
        <Field label={t('Method')} htmlFor="mon-method">
          <select id="mon-method" value={h.method ?? 'GET'} onChange={e => setHTTP({ method: e.target.value === 'GET' ? undefined : e.target.value })}>
            {['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'].map(x => <option key={x}>{x}</option>)}
          </select>
        </Field>
        <Field label={t('Accepted status codes')} htmlFor="mon-codes" help={t('Comma-separated, such as 200-299, 301.')}>
          <input id="mon-codes" value={(h.accepted_status ?? []).join(', ')} placeholder="200-299" onChange={e => setHTTP({ accepted_status: list(e.target.value) })} />
        </Field>
        <Field label={t('Maximum redirects')} htmlFor="mon-redirects">
          <input id="mon-redirects" type="number" min={0} max={20} value={h.max_redirects ?? ''} placeholder="10" onChange={e => setHTTP({ max_redirects: num(e.target.value) })} />
        </Field>
      </div>
      <Field label={t('The answer must')} htmlFor="mon-match">
        <select id="mon-match" value={mode} onChange={e => {
          const v = e.target.value as typeof mode
          setMode(v)
          if (v === 'none') setHTTP({ keyword: undefined, keyword_absent: undefined, keyword_regex: undefined, json_query: undefined })
          if (v === 'present' || v === 'absent') setHTTP({ json_query: undefined, keyword_absent: v === 'absent' || undefined })
          if (v === 'json') setHTTP({ keyword: undefined, keyword_absent: undefined, keyword_regex: undefined, json_query: h.json_query ?? { path: '', value: '' } })
        }}>
          <option value="none">{t('Only have an accepted status')}</option>
          <option value="present">{t('Contain a keyword')}</option>
          <option value="absent">{t('Not contain a keyword')}</option>
          <option value="json">{t('Match a JSON query')}</option>
        </select>
      </Field>
      {(mode === 'present' || mode === 'absent') && (
        <div className="form-row">
          <Field label={t('Keyword')} htmlFor="mon-keyword"><input id="mon-keyword" required value={h.keyword ?? ''} onChange={e => setHTTP({ keyword: e.target.value || undefined })} /></Field>
          <Check label={t('A regular expression')} checked={!!h.keyword_regex} onChange={v => setHTTP({ keyword_regex: v || undefined })} />
        </div>
      )}
      {mode === 'json' && (
        <div className="form-row">
          <Field label={t('Path')} htmlFor="mon-jpath" help={t('Such as status or data.items[0].state')}>
            <input id="mon-jpath" required value={h.json_query?.path ?? ''} spellCheck={false} onChange={e => setHTTP({ json_query: { ...h.json_query!, path: e.target.value } })} />
          </Field>
          <Field label={t('Operator')} htmlFor="mon-jop">
            <select id="mon-jop" value={h.json_query?.operator ?? '=='} onChange={e => setHTTP({ json_query: { ...h.json_query!, operator: e.target.value === '==' ? undefined : e.target.value } })}>
              {operators.map(o => <option key={o}>{o}</option>)}
            </select>
          </Field>
          <Field label={t('Value')} htmlFor="mon-jval">
            <input id="mon-jval" value={h.json_query?.value ?? ''} onChange={e => setHTTP({ json_query: { ...h.json_query!, value: e.target.value } })} />
          </Field>
        </div>
      )}
      <Field label={t('Headers')} htmlFor="mon-headers" help={t('One per line, as Name: value.')}>
        <textarea id="mon-headers" rows={2} spellCheck={false} value={Object.entries(h.headers ?? {}).map(([k, v]) => `${k}: ${v}`).join('\n')}
          onChange={e => setHTTP({ headers: headers(e.target.value) })} />
      </Field>
      {h.method && h.method !== 'GET' && h.method !== 'HEAD' && (
        <Field label={t('Body')} htmlFor="mon-body">
          <textarea id="mon-body" rows={3} spellCheck={false} value={h.body ?? ''} onChange={e => setHTTP({ body: e.target.value || undefined })} />
        </Field>
      )}
      <Check label={t('Accept any certificate')} checked={!!h.ignore_tls} onChange={v => setHTTP({ ignore_tls: v || undefined })} />
      <div className="form-row">
        <Field label={t('CA file')} htmlFor="mon-ca" help={t('The CA the server’s certificate must chain to, in place of the system’s: a file name in the probes’ secrets directory.')}>
          <input id="mon-ca" value={h.tls_config?.ca_file ?? ''} spellCheck={false} autoComplete="off" onChange={e => setTLS({ ca_file: e.target.value.trim() || undefined })} />
        </Field>
        <Field label={t('Server name')} htmlFor="mon-sni" help={t('The name the server’s certificate must carry, when it is not the URL’s host.')}>
          <input id="mon-sni" value={h.tls_config?.server_name ?? ''} placeholder="api.example.com" spellCheck={false} autoComplete="off"
            onChange={e => setTLS({ server_name: e.target.value.trim() || undefined })} />
        </Field>
      </div>
    </Section>
  )
}

type AuthMethod = 'none' | 'basic' | 'bearer' | 'oauth2' | 'ntlm'
type OAuth2Settings = NonNullable<HTTPSettings['oauth2']>
type NTLMSettings = NonNullable<HTTPSettings['ntlm']>
type TLSFiles = NonNullable<HTTPSettings['tls_config']>

// HTTPAuthSection is how an HTTP monitor signs in, grouped as Uptime Kuma groups it: one method, and a
// client certificate besides. Every secret is a file name in the probes' secrets directory.
function HTTPAuthSection({ m, setHTTP }: { m: Monitor; setHTTP: SetHTTP }) {
  const { t } = useI18n()
  const h = m.http ?? {}
  const o = h.oauth2
  const n = h.ntlm
  const [method, setMethod] = useState<AuthMethod>(n ? 'ntlm' : o ? 'oauth2' : h.basic_auth ? 'basic' : h.bearer_token_file ? 'bearer' : 'none')
  const [mtls, setMTLS] = useState(!!(h.tls_config?.cert_file || h.tls_config?.key_file))
  // the scopes and parameters as typed, so that a space or a line not yet finished stays
  const [scopes, setScopes] = useState((o?.scopes ?? []).join(' '))
  const [params, setParams] = useState(Object.entries(o?.endpoint_params ?? {}).map(([k, v]) => `${k}: ${v}`).join('\n'))
  const setOAuth = (p: Partial<OAuth2Settings>) => setHTTP({ oauth2: { client_id: '', token_url: '', ...o, ...p } })
  const setNTLM = (p: Partial<NTLMSettings>) => setHTTP({ ntlm: { username: '', ...n, ...p } })
  const setTLS = (p: Partial<TLSFiles>) => setHTTP({ tls_config: clean({ ...h.tls_config, ...p }) })
  return (
    <Section title={t('Authentication')}>
      <Field label={t('Sign in with')} htmlFor="mon-auth">
        <select id="mon-auth" value={method} onChange={e => {
          const v = e.target.value as AuthMethod
          setMethod(v)
          setScopes('')
          setParams('')
          setHTTP({
            basic_auth: undefined, bearer_token_file: undefined, oauth2: v === 'oauth2' ? { client_id: '', token_url: '' } : undefined,
            ntlm: v === 'ntlm' ? { username: '' } : undefined,
          })
        }}>
          <option value="none">{t('None')}</option>
          <option value="basic">{t('Basic authentication')}</option>
          <option value="bearer">{t('Bearer token')}</option>
          <option value="oauth2">{t('OAuth 2 client credentials')}</option>
          <option value="ntlm">{t('NTLM (Windows authentication)')}</option>
        </select>
      </Field>
      {method === 'basic' && (
        <div className="form-row">
          <Field label={t('User')} htmlFor="mon-buser">
            <input id="mon-buser" required value={h.basic_auth?.username ?? ''} autoComplete="off" onChange={e => setHTTP({ basic_auth: { ...h.basic_auth, username: e.target.value } })} />
          </Field>
          <SecretFile id="mon-bpass" value={h.basic_auth?.password_file} onChange={password_file => setHTTP({ basic_auth: { username: h.basic_auth?.username ?? '', password_file } })} />
        </div>
      )}
      {method === 'bearer' && (
        <Field label={t('Bearer token file')} htmlFor="mon-bearer" help={t('A file name in the probes’ secrets directory.')}>
          <input id="mon-bearer" required value={h.bearer_token_file ?? ''} spellCheck={false} autoComplete="off" onChange={e => setHTTP({ bearer_token_file: e.target.value.trim() || undefined })} />
        </Field>
      )}
      {method === 'oauth2' && (
        <>
          <Field label={t('Token URL')} htmlFor="mon-oauth-url" help={t('The probes get a token here, send it as the bearer token and keep it until shortly before it expires.')}>
            <input id="mon-oauth-url" required value={o?.token_url ?? ''} placeholder="https://auth.example.com/oauth/token" spellCheck={false} autoComplete="off"
              onChange={e => setOAuth({ token_url: e.target.value.trim() })} />
          </Field>
          <div className="form-row">
            <Field label={t('Client ID')} htmlFor="mon-oauth-id">
              <input id="mon-oauth-id" required value={o?.client_id ?? ''} spellCheck={false} autoComplete="off" onChange={e => setOAuth({ client_id: e.target.value.trim() })} />
            </Field>
            <Field label={t('Client secret file')} htmlFor="mon-oauth-secret"
              help={t('A file name in the probes’ secrets directory, never the secret. Leave it empty for a client known by its certificate alone.')}>
              <input id="mon-oauth-secret" value={o?.client_secret_file ?? ''} spellCheck={false} autoComplete="off"
                onChange={e => setOAuth({ client_secret_file: e.target.value.trim() || undefined })} />
            </Field>
          </div>
          <div className="form-row">
            <Field label={t('Scopes')} htmlFor="mon-oauth-scopes" help={t('Separated by spaces.')}>
              <input id="mon-oauth-scopes" value={scopes} spellCheck={false} autoComplete="off" onChange={e => {
                setScopes(e.target.value)
                const words = e.target.value.split(/\s+/).filter(Boolean)
                setOAuth({ scopes: words.length ? words : undefined })
              }} />
            </Field>
            <Field label={t('Extra parameters')} htmlFor="mon-oauth-params" help={t('One per line, as name: value, such as audience: https://api.example.com.')}>
              <textarea id="mon-oauth-params" rows={2} spellCheck={false} value={params} onChange={e => {
                setParams(e.target.value)
                setOAuth({ endpoint_params: headers(e.target.value) })
              }} />
            </Field>
          </div>
        </>
      )}
      {method === 'ntlm' && (
        <>
          <div className="form-row">
            <Field label={t('User')} htmlFor="mon-ntlm-user">
              <input id="mon-ntlm-user" required value={n?.username ?? ''} spellCheck={false} autoComplete="off" onChange={e => setNTLM({ username: e.target.value })} />
            </Field>
            <SecretFile id="mon-ntlm-pass" value={n?.password_file} onChange={password_file => setNTLM({ password_file })} />
          </div>
          <div className="form-row">
            <Field label={t('Windows domain')} htmlFor="mon-ntlm-domain" help={t('Such as EXAMPLE. Leave it empty when the user is written as {example}.', { example: 'DOMAIN\\user' })}>
              <input id="mon-ntlm-domain" value={n?.domain ?? ''} spellCheck={false} autoComplete="off" onChange={e => setNTLM({ domain: e.target.value.trim() || undefined })} />
            </Field>
            <Field label={t('Workstation')} htmlFor="mon-ntlm-ws" help={t('The name the probes give their machine; it may be left empty.')}>
              <input id="mon-ntlm-ws" value={n?.workstation ?? ''} spellCheck={false} autoComplete="off" onChange={e => setNTLM({ workstation: e.target.value.trim() || undefined })} />
            </Field>
          </div>
        </>
      )}
      <Check label={t('Present a client certificate (mutual TLS)')} checked={mtls} onChange={v => {
        setMTLS(v)
        if (!v) setTLS({ cert_file: undefined, key_file: undefined })
      }} />
      {mtls && (
        <div className="form-row">
          <Field label={t('Certificate file')} htmlFor="mon-cert-file" help={t('In PEM: a file name in the probes’ secrets directory.')}>
            <input id="mon-cert-file" required value={h.tls_config?.cert_file ?? ''} spellCheck={false} autoComplete="off" onChange={e => setTLS({ cert_file: e.target.value.trim() || undefined })} />
          </Field>
          <Field label={t('Key file')} htmlFor="mon-key" help={t('In PEM; it may be the certificate’s own file.')}>
            <input id="mon-key" required value={h.tls_config?.key_file ?? ''} spellCheck={false} autoComplete="off" onChange={e => setTLS({ key_file: e.target.value.trim() || undefined })} />
          </Field>
        </div>
      )}
    </Section>
  )
}

// ProxySection is the proxy an HTTP monitor's requests go through, and how the probes sign in to it.
function ProxySection({ m, setHTTP }: { m: Monitor; setHTTP: SetHTTP }) {
  const { t } = useI18n()
  const h = m.http ?? {}
  return (
    <Section title={t('Proxy')}>
      <Field label={t('Proxy URL')} htmlFor="mon-proxy"
        help={t('http://, https://, socks5:// or socks5h://, without a user or password. The probes go straight to the target when left empty.')}>
        <input id="mon-proxy" value={h.proxy_url ?? ''} placeholder="http://proxy.example.com:3128" spellCheck={false} autoComplete="off" onChange={e => {
          const v = e.target.value.trim()
          setHTTP({ proxy_url: v || undefined, proxy_auth: v ? h.proxy_auth : undefined })
        }} />
      </Field>
      {h.proxy_url && (
        <div className="form-row">
          <Field label={t('Proxy user')} htmlFor="mon-proxy-user" help={t('When the proxy asks the probes to sign in.')}>
            <input id="mon-proxy-user" value={h.proxy_auth?.username ?? ''} spellCheck={false} autoComplete="off" onChange={e => {
              const username = e.target.value.trim()
              setHTTP({ proxy_auth: username ? { ...h.proxy_auth, username } : undefined })
            }} />
          </Field>
          {h.proxy_auth && (
            <SecretFile id="mon-proxy-pass" value={h.proxy_auth.password_file} onChange={password_file => setHTTP({ proxy_auth: { ...h.proxy_auth!, password_file } })} />
          )}
        </div>
      )}
    </Section>
  )
}

function Credentials({ value, onChange }: { value?: { username?: string; password_file?: string }; onChange: (v: { username?: string; password_file?: string }) => void }) {
  const { t } = useI18n()
  return (
    <div className="form-row">
      <Field label={t('User')} htmlFor="mon-cuser"><input id="mon-cuser" autoComplete="off" value={value?.username ?? ''} onChange={e => onChange({ ...value, username: e.target.value || undefined })} /></Field>
      <Field label={t('Password file')} htmlFor="mon-cpass" help={t('A file name in the probes’ secrets directory, never the password.')}>
        <input id="mon-cpass" value={value?.password_file ?? ''} onChange={e => onChange({ ...value, password_file: e.target.value || undefined })} />
      </Field>
    </div>
  )
}

// TLSChecks are a service monitor's TLS switch and, with it, whether any certificate will do.
function TLSChecks({ value, onChange }: { value?: { tls?: boolean; ignore_tls?: boolean }; onChange: (v: { tls?: boolean; ignore_tls?: boolean }) => void }) {
  const { t } = useI18n()
  return (
    <>
      <Check label={t('Over TLS')} checked={!!value?.tls} onChange={v => onChange({ tls: v || undefined, ignore_tls: v ? value?.ignore_tls : undefined })} />
      {value?.tls && <Check label={t('Accept any certificate')} checked={!!value.ignore_tls} onChange={v => onChange({ ignore_tls: v || undefined })} />}
    </>
  )
}

function SecretFile({ id, label, value, onChange }: { id: string; label?: string; value?: string; onChange: (v?: string) => void }) {
  const { t } = useI18n()
  return (
    <Field label={label ?? t('Password file')} htmlFor={id} help={t('A file name in the probes’ secrets directory, never the password.')}>
      <input id={id} value={value ?? ''} spellCheck={false} autoComplete="off" onChange={e => onChange(e.target.value.trim() || undefined)} />
    </Field>
  )
}

// SQLSection is a PostgreSQL, MySQL or SQL Server monitor's sign-in and query.
function SQLSection({ type, value, onChange }: { type: 'postgres' | 'mysql' | 'sqlserver'; value?: SQLSettings; onChange: (v: SQLSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<SQLSettings>) => onChange({ ...v, ...p })
  return (
    <Section title={t(typeWords[type])}>
      <TLSChecks value={v} onChange={patch} />
      <div className="form-row">
        <Field label={t('User')} htmlFor="mon-sql-user" help={t('Leave empty to check only that the server answers; with a user, the probe signs in and runs the query.')}>
          <input id="mon-sql-user" value={v.username ?? ''} spellCheck={false} autoComplete="off" onChange={e => {
            const username = e.target.value.trim() || undefined
            onChange(username ? { ...v, username } : { tls: v.tls, ignore_tls: v.ignore_tls })
          }} />
        </Field>
        {v.username && (
          <Field label={t('Database name')} htmlFor="mon-sql-db">
            <input id="mon-sql-db" value={v.database ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ database: e.target.value.trim() || undefined })} />
          </Field>
        )}
        {v.username && <SecretFile id="mon-sql-pass" value={v.password_file} onChange={password_file => patch({ password_file })} />}
      </div>
      {v.username && (
        <div className="form-row">
          <Field label={t('Query to run')} htmlFor="mon-sql-query"
            help={type === 'postgres' ? t('Run after signing in; SELECT 1 when left empty.')
              : type === 'sqlserver' ? t('Run after signing in; signing in is enough when left empty.')
              : t('Run after signing in; a ping when left empty.')}>
            <input id="mon-sql-query" value={v.query ?? ''} placeholder="SELECT 1" spellCheck={false} onChange={e => patch({ query: e.target.value || undefined })} />
          </Field>
          <Field label={t('Expected first value')} htmlFor="mon-sql-expected" help={t('The first value of the first row; any answer passes when left empty.')}>
            <input id="mon-sql-expected" value={v.expected ?? ''} spellCheck={false} onChange={e => patch({ expected: e.target.value || undefined })} />
          </Field>
        </div>
      )}
    </Section>
  )
}

// viewports are the page sizes a browser monitor offers; another is typed in.
const viewports: { label: string; width?: number; height?: number }[] = [
  { label: '1280 × 720' }, { label: '1920 × 1080', width: 1920, height: 1080 }, { label: '1366 × 768', width: 1366, height: 768 },
  { label: '768 × 1024', width: 768, height: 1024 }, { label: '390 × 844', width: 390, height: 844 },
]

// BrowserSection is a browser monitor's statuses, keyword, certificate check and viewport.
function BrowserSection({ value, onChange }: { value?: BrowserSettings; onChange: (v: BrowserSettings) => void }) {
  const { t } = useI18n()
  const b = value ?? {}
  const patch = (p: Partial<BrowserSettings>) => onChange({ ...b, ...p })
  const [mode, setMode] = useState<'none' | 'present' | 'absent'>(b.keyword ? (b.keyword_absent ? 'absent' : 'present') : 'none')
  const preset = viewports.findIndex(v => v.width === b.viewport_width && v.height === b.viewport_height)
  return (
    <Section title={t(typeWords.browser)}>
      <p className="muted-text">{t('Each location you choose below loads the page in the Chromium its probe was given (beacon-probe -browser), scripts and all. The response time is the time the page takes to load.')}</p>
      <div className="form-row">
        <Field label={t('Accepted status codes')} htmlFor="mon-browser-codes" help={t('Of the page itself, comma-separated, such as 200-299, 301.')}>
          <input id="mon-browser-codes" value={(b.accepted_status ?? []).join(', ')} placeholder="200-299" onChange={e => patch({ accepted_status: list(e.target.value) })} />
        </Field>
        <Field label={t('Viewport')} htmlFor="mon-browser-viewport">
          <select id="mon-browser-viewport" value={preset >= 0 ? String(preset) : 'other'}
            onChange={e => {
              if (e.target.value === 'other') patch({ viewport_width: b.viewport_width ?? 1280, viewport_height: b.viewport_height ?? 720 })
              else patch({ viewport_width: viewports[Number(e.target.value)].width, viewport_height: viewports[Number(e.target.value)].height })
            }}>
            {viewports.map((v, i) => <option key={v.label} value={String(i)}>{v.label}</option>)}
            <option value="other">{t('Another size')}</option>
          </select>
        </Field>
      </div>
      {preset < 0 && (
        <div className="form-row">
          <Field label={t('Width (pixels)')} htmlFor="mon-browser-width">
            <input id="mon-browser-width" type="number" min={200} max={1920} required value={b.viewport_width ?? ''} onChange={e => patch({ viewport_width: num(e.target.value) })} />
          </Field>
          <Field label={t('Height (pixels)')} htmlFor="mon-browser-height">
            <input id="mon-browser-height" type="number" min={200} max={1080} required value={b.viewport_height ?? ''} onChange={e => patch({ viewport_height: num(e.target.value) })} />
          </Field>
        </div>
      )}
      <Field label={t('The page’s text must')} htmlFor="mon-browser-match" help={t('Its text once its scripts ran, as a person sees it.')}>
        <select id="mon-browser-match" value={mode} onChange={e => {
          const v = e.target.value as typeof mode
          setMode(v)
          if (v === 'none') patch({ keyword: undefined, keyword_absent: undefined, keyword_regex: undefined })
          else patch({ keyword_absent: v === 'absent' || undefined })
        }}>
          <option value="none">{t('Only load with an accepted status')}</option>
          <option value="present">{t('Contain a keyword')}</option>
          <option value="absent">{t('Not contain a keyword')}</option>
        </select>
      </Field>
      {mode !== 'none' && (
        <div className="form-row">
          <Field label={t('Keyword')} htmlFor="mon-browser-keyword"><input id="mon-browser-keyword" required value={b.keyword ?? ''} onChange={e => patch({ keyword: e.target.value || undefined })} /></Field>
          <Check label={t('A regular expression')} checked={!!b.keyword_regex} onChange={v => patch({ keyword_regex: v || undefined })} />
        </div>
      )}
      <Check label={t('Accept any certificate')} checked={!!b.ignore_tls} onChange={v => patch({ ignore_tls: v || undefined })} />
      <p className="muted-text">{t('When a check fails, the probe keeps a screenshot of what the browser saw, shown on the monitor’s page and in the alert’s evidence.')}</p>
    </Section>
  )
}

// GRPCSection is a gRPC monitor's service, TLS and metadata.
function GRPCSection({ value, onChange }: { value?: GRPCSettings; onChange: (v: GRPCSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<GRPCSettings>) => onChange({ ...v, ...p })
  return (
    <Section title={t(typeWords.grpc)}>
      <Field label={t('Service name')} htmlFor="mon-grpc-service"
        help={t('As the server registers it with its health service, such as shop.Orders; the whole server when left empty.')}>
        <input id="mon-grpc-service" value={v.service ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ service: e.target.value.trim() || undefined })} />
      </Field>
      <Check label={t('Without TLS (h2c)')} checked={!!v.plaintext} onChange={on => patch({ plaintext: on || undefined, ignore_tls: on ? undefined : v.ignore_tls })} />
      {!v.plaintext && <Check label={t('Accept any certificate')} checked={!!v.ignore_tls} onChange={on => patch({ ignore_tls: on || undefined })} />}
      <Field label={t('Metadata')} htmlFor="mon-grpc-metadata" help={t('One per line, as key: value, the key in lower case. Sent with the call.')}>
        <textarea id="mon-grpc-metadata" rows={2} spellCheck={false} value={Object.entries(v.metadata ?? {}).map(([k, x]) => `${k}: ${x}`).join('\n')}
          onChange={e => patch({ metadata: lowerKeys(headers(e.target.value)) })} />
      </Field>
      <p className="muted-text">{t('The probe calls grpc.health.v1.Health/Check and wants SERVING.')}</p>
    </Section>
  )
}

// DockerSection chooses the Engine a docker monitor asks: a Docker host's, from every location that
// checks it, or the one on each location's own host.
function DockerSection({ value, onChange }: { value?: { host?: string }; onChange: (v: { host?: string }) => void }) {
  const { t } = useI18n()
  const { hosts, loading } = useDockerHosts()
  const host = value?.host ?? ''
  const known = hosts.some(h => h.name === host)
  return (
    <Section title={t(typeWords.docker)}>
      <Field label={t('Docker host')} htmlFor="mon-docker-host"
        help={<>{t('An Engine on TCP that every location you choose asks, perhaps over TLS.')} <a href={href('/docker-hosts')}>{t('Docker hosts')}</a></>}>
        <select id="mon-docker-host" value={host} onChange={e => onChange({ host: e.target.value || undefined })}>
          <option value="">{t('The Engine on each location’s own host')}</option>
          {hosts.map(h => <option key={h.name} value={h.name}>{h.name} ({h.address})</option>)}
          {host && !known && !loading && <option value={host}>{host}</option>}
        </select>
      </Field>
      {host
        ? <p className="muted-text">{t('Each location that checks it asks this Engine whether the container runs and, when it has a health check, whether it is healthy.')}</p>
        : (
          <>
            <p className="muted-text">{t('Each location you choose below asks the Docker Engine on its own host whether the container runs and, when it has a health check, whether it is healthy.')}</p>
            <p className="muted-text">{t('The probe needs read access to the Docker socket. Rather than the socket itself, give it a socket proxy that allows only container inspection, and name the proxy with beacon-probe -docker-host.')}</p>
          </>
        )}
    </Section>
  )
}

// LoginSection is a Redis or MQTT monitor's TLS and credentials.
function LoginSection({ type, value, onChange }: { type: 'redis' | 'mqtt'; value?: MQTTSettings; onChange: (v: MQTTSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<MQTTSettings>) => onChange({ ...v, ...p })
  const check = v.json_query ? 'json' : v.keyword !== undefined ? 'keyword' : 'any'
  return (
    <Section title={t(typeWords[type])}>
      <TLSChecks value={v} onChange={patch} />
      <div className="form-row">
        <Field label={t('User')} htmlFor="mon-login-user"
          help={type === 'redis' ? t('An ACL user; the default user when left empty.') : t('Anonymous when left empty.')}>
          <input id="mon-login-user" value={v.username ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ username: e.target.value.trim() || undefined })} />
        </Field>
        <SecretFile id="mon-login-pass" value={v.password_file} onChange={password_file => patch({ password_file })} />
      </div>
      {type === 'mqtt' && (
        <>
          <Field label={t('Topic')} htmlFor="mon-mqtt-topic" help={t('Subscribe and wait for a message within the timeout (a retained one comes at once). Empty: the connection alone.')}>
            <input id="mon-mqtt-topic" value={v.topic ?? ''} spellCheck={false} placeholder="home/lights/#"
              onChange={e => patch(e.target.value.trim() ? { topic: e.target.value.trim() } : { topic: undefined, keyword: undefined, json_query: undefined })} />
          </Field>
          {v.topic && (
            <>
              <Field label={t('The message')} htmlFor="mon-mqtt-check">
                <select id="mon-mqtt-check" value={check} onChange={e => {
                  const c = e.target.value
                  patch({ keyword: c === 'keyword' ? (v.keyword ?? '') : undefined, json_query: c === 'json' ? (v.json_query ?? { path: '', value: '' }) : undefined })
                }}>
                  <option value="any">{t('Any message')}</option>
                  <option value="keyword">{t('Contains a keyword')}</option>
                  <option value="json">{t('Passes a JSON query')}</option>
                </select>
              </Field>
              {check === 'keyword' && (
                <Field label={t('Keyword')} htmlFor="mon-mqtt-keyword">
                  <input id="mon-mqtt-keyword" required value={v.keyword ?? ''} onChange={e => patch({ keyword: e.target.value })} />
                </Field>
              )}
              {check === 'json' && v.json_query && (
                <div className="form-row">
                  <Field label={t('Path')} htmlFor="mon-mqtt-jpath" help={t('Such as status or data.items[0].state')}>
                    <input id="mon-mqtt-jpath" required value={v.json_query.path} spellCheck={false} onChange={e => patch({ json_query: { ...v.json_query!, path: e.target.value } })} />
                  </Field>
                  <Field label={t('Operator')} htmlFor="mon-mqtt-jop">
                    <select id="mon-mqtt-jop" value={v.json_query.operator ?? '=='} onChange={e => patch({ json_query: { ...v.json_query!, operator: e.target.value === '==' ? undefined : e.target.value } })}>
                      {operators.map(o => <option key={o}>{o}</option>)}
                    </select>
                  </Field>
                  <Field label={t('Value')} htmlFor="mon-mqtt-jval">
                    <input id="mon-mqtt-jval" value={v.json_query.value} onChange={e => patch({ json_query: { ...v.json_query!, value: e.target.value } })} />
                  </Field>
                </div>
              )}
            </>
          )}
        </>
      )}
    </Section>
  )
}

// RabbitMQSection is a RabbitMQ monitor's further nodes and the management API user.
function RabbitMQSection({ value, https, onChange }: { value?: RabbitMQSettings; https: boolean; onChange: (v: RabbitMQSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<RabbitMQSettings>) => onChange({ ...v, ...p })
  return (
    <Section title={t(typeWords.rabbitmq)}>
      <Field label={t('Other nodes')} htmlFor="mon-rabbit-nodes" help={t('Their management URLs, one per line, asked in turn while those before them fail.')}>
        <textarea id="mon-rabbit-nodes" rows={2} spellCheck={false} placeholder="https://rabbit-2.example.com:15672" value={(v.nodes ?? []).join('\n')}
          onChange={e => patch({ nodes: lines(e.target.value) })} />
      </Field>
      <div className="form-row">
        <Field label={t('User')} htmlFor="mon-rabbit-user" help={t('A user with the monitoring tag.')}>
          <input id="mon-rabbit-user" required value={v.username ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ username: e.target.value.trim() || undefined })} />
        </Field>
        <SecretFile id="mon-rabbit-pass" value={v.password_file} onChange={password_file => patch({ password_file })} />
      </div>
      {https && <Check label={t('Accept any certificate')} checked={!!v.ignore_tls} onChange={on => patch({ ignore_tls: on || undefined })} />}
      <p className="muted-text">{t('The probe asks each node’s health checks for alarms in the cluster and on the node, and is up when a node answers ok to both.')}</p>
    </Section>
  )
}

// KafkaSection is a Kafka monitor's further brokers, TLS, sign-in, topic and record.
function KafkaSection({ value, onChange }: { value?: KafkaSettings; onChange: (v: KafkaSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<KafkaSettings>) => onChange({ ...v, ...p })
  return (
    <Section title={t(typeWords.kafka)}>
      <Field label={t('Other brokers')} htmlFor="mon-kafka-brokers" help={t('One per line, as host:port, asked in turn while those before them fail.')}>
        <textarea id="mon-kafka-brokers" rows={2} spellCheck={false} placeholder="kafka-2.example.com:9092" value={(v.brokers ?? []).join('\n')}
          onChange={e => patch({ brokers: lines(e.target.value) })} />
      </Field>
      <TLSChecks value={v} onChange={patch} />
      <div className="form-row">
        <Field label={t('User')} htmlFor="mon-kafka-user" help={t('Signs in with SASL; no sign-in when left empty.')}>
          <input id="mon-kafka-user" value={v.username ?? ''} spellCheck={false} autoComplete="off"
            onChange={e => {
              const username = e.target.value.trim() || undefined
              patch(username ? { username } : { username, password_file: undefined, mechanism: undefined })
            }} />
        </Field>
        {v.username && (
          <Field label={t('Mechanism')} htmlFor="mon-kafka-mechanism" help={t('As the brokers’ listener is set: sasl.enabled.mechanisms.')}>
            <select id="mon-kafka-mechanism" value={v.mechanism ?? ''} onChange={e => patch({ mechanism: e.target.value || undefined })}>
              {Object.entries(kafkaMechanisms).map(([k, w]) => <option key={k} value={k}>{w}</option>)}
            </select>
          </Field>
        )}
        {v.username && <SecretFile id="mon-kafka-pass" value={v.password_file} onChange={password_file => patch({ password_file })} />}
      </div>
      <Field label={t('Topic')} htmlFor="mon-kafka-topic" help={t('Must exist with a leader for every partition; the check never creates it. Any answer from a broker passes when left empty.')}>
        <input id="mon-kafka-topic" value={v.topic ?? ''} spellCheck={false} autoComplete="off"
          onChange={e => {
            const topic = e.target.value.trim() || undefined
            patch(topic ? { topic } : { topic, produce: undefined, message: undefined })
          }} />
      </Field>
      {v.topic && (
        <Check label={t('Also write a record to the topic')} hint={t('To its first partition, whose leader must take it.')} checked={!!v.produce}
          onChange={on => patch({ produce: on || undefined, message: on ? v.message : undefined })} />
      )}
      {v.topic && v.produce && (
        <Field label={t('Message')} htmlFor="mon-kafka-message" help={t('The record’s value; beacon-probe when left empty.')}>
          <input id="mon-kafka-message" value={v.message ?? ''} spellCheck={false} onChange={e => patch({ message: e.target.value || undefined })} />
        </Field>
      )}
    </Section>
  )
}

// SNMPSection is an SNMP monitor's version, community or v3 user, OID and condition.
function SNMPSection({ value, onChange }: { value?: SNMPSettings; onChange: (v: SNMPSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<SNMPSettings>) => onChange({ ...v, ...p })
  const v3 = v.version === '3'
  const setVersion = (version: string) => patch(version === '3'
    ? { version, community_file: undefined }
    : {
        version: version === '2c' ? undefined : version, username: undefined, auth_protocol: undefined, auth_password_file: undefined,
        priv_protocol: undefined, priv_password_file: undefined, context_name: undefined,
      })
  return (
    <Section title={t(typeWords.snmp)}>
      <div className="form-row">
        <Field label={t('Version')} htmlFor="mon-snmp-version">
          <select id="mon-snmp-version" value={v.version ?? '2c'} onChange={e => setVersion(e.target.value)}>
            <option value="2c">v2c</option>
            <option value="1">v1</option>
            <option value="3">v3</option>
          </select>
        </Field>
        {!v3 && (
          <Field label={t('Community file')} htmlFor="mon-snmp-community" help={t('A file name in the probes’ secrets directory holding the community; public when left empty.')}>
            <input id="mon-snmp-community" value={v.community_file ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ community_file: e.target.value.trim() || undefined })} />
          </Field>
        )}
        {v3 && (
          <Field label={t('User')} htmlFor="mon-snmp-user">
            <input id="mon-snmp-user" required maxLength={32} value={v.username ?? ''} spellCheck={false} autoComplete="off"
              onChange={e => patch({ username: e.target.value.trim() || undefined })} />
          </Field>
        )}
      </div>
      {v3 && (
        <>
          <div className="form-row">
            <Field label={t('Authentication protocol')} htmlFor="mon-snmp-auth" help={t('None is noAuthNoPriv; with a protocol, each message is signed with the user’s key.')}>
              <select id="mon-snmp-auth" value={v.auth_protocol ?? ''}
                onChange={e => patch(e.target.value
                  ? { auth_protocol: e.target.value }
                  : { auth_protocol: undefined, auth_password_file: undefined, priv_protocol: undefined, priv_password_file: undefined })}>
                <option value="">{t('None')}</option>
                {snmpAuthProtocols.map(p => <option key={p} value={p}>{p}</option>)}
              </select>
            </Field>
            {v.auth_protocol && (
              <SecretFile id="mon-snmp-auth-pass" label={t('Authentication password file')} value={v.auth_password_file}
                onChange={auth_password_file => patch({ auth_password_file })} />
            )}
          </div>
          {v.auth_protocol && (
            <div className="form-row">
              <Field label={t('Privacy protocol')} htmlFor="mon-snmp-priv" help={t('With a protocol, each message is also encrypted (authPriv). AES is AES-128.')}>
                <select id="mon-snmp-priv" value={v.priv_protocol ?? ''}
                  onChange={e => patch(e.target.value ? { priv_protocol: e.target.value } : { priv_protocol: undefined, priv_password_file: undefined })}>
                  <option value="">{t('None')}</option>
                  {snmpPrivProtocols.map(p => <option key={p} value={p}>{p}</option>)}
                </select>
              </Field>
              {v.priv_protocol && (
                <SecretFile id="mon-snmp-priv-pass" label={t('Privacy password file')} value={v.priv_password_file}
                  onChange={priv_password_file => patch({ priv_password_file })} />
              )}
            </div>
          )}
          <Field label={t('Context name')} htmlFor="mon-snmp-context" help={t('The agent’s default context when left empty.')}>
            <input id="mon-snmp-context" maxLength={32} value={v.context_name ?? ''} spellCheck={false} autoComplete="off"
              onChange={e => patch({ context_name: e.target.value.trim() || undefined })} />
          </Field>
        </>
      )}
      <Field label={t('OID')} htmlFor="mon-snmp-oid" help={t('In numbers, such as 1.3.6.1.2.1.1.3.0 for the uptime.')}>
        <input id="mon-snmp-oid" required value={v.oid ?? ''} placeholder="1.3.6.1.2.1.1.3.0" spellCheck={false} autoComplete="off" onChange={e => patch({ oid: e.target.value.trim() || undefined })} />
      </Field>
      <div className="form-row">
        <Field label={t('Condition')} htmlFor="mon-snmp-op">
          <select id="mon-snmp-op" value={v.operator ?? ''} onChange={e => patch({ operator: e.target.value || undefined, expected: e.target.value ? v.expected : undefined })}>
            <option value="">{t('Any value')}</option>
            {operators.map(o => <option key={o} value={o}>{o}</option>)}
          </select>
        </Field>
        {v.operator && (
          <Field label={t('Expected value')} htmlFor="mon-snmp-expected" help={t('Compared as numbers when both are numbers.')}>
            <input id="mon-snmp-expected" value={v.expected ?? ''} spellCheck={false} onChange={e => patch({ expected: e.target.value || undefined })} />
          </Field>
        )}
      </div>
      <p className="muted-text">
        {v3
          ? t('A wrong privacy password garbles the request, which most agents drop, so it shows as a timeout.')
          : t('An agent drops a request with a community it does not know, so a wrong community shows as a timeout.')}
      </p>
    </Section>
  )
}

// MongoSection is a MongoDB monitor's TLS, sign-in, command and JSON query.
function MongoSection({ value, onChange }: { value?: MongoSettings; onChange: (v: MongoSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<MongoSettings>) => onChange({ ...v, ...p })
  const q = v.json_query
  return (
    <Section title={t(typeWords.mongodb)}>
      <TLSChecks value={v} onChange={patch} />
      <Check label={t('Up only while it is the writable primary')} checked={!!v.require_primary} onChange={on => patch({ require_primary: on || undefined })} />
      <div className="form-row">
        <Field label={t('User')} htmlFor="mon-mongo-user" help={t('Signs in with SCRAM-SHA-256, or SCRAM-SHA-1 where the server offers only that; no sign-in when left empty.')}>
          <input id="mon-mongo-user" value={v.username ?? ''} spellCheck={false} autoComplete="off"
            onChange={e => {
              const username = e.target.value.trim() || undefined
              patch(username ? { username } : { username, password_file: undefined, auth_source: undefined })
            }} />
        </Field>
        {v.username && <SecretFile id="mon-mongo-pass" value={v.password_file} onChange={password_file => patch({ password_file })} />}
        {v.username && (
          <Field label={t('Authentication database')} htmlFor="mon-mongo-authsource" help={t('Where the user is defined; admin when left empty.')}>
            <input id="mon-mongo-authsource" value={v.auth_source ?? ''} placeholder="admin" spellCheck={false} autoComplete="off"
              onChange={e => patch({ auth_source: e.target.value.trim() || undefined })} />
          </Field>
        )}
      </div>
      <Field label={t('Command')} htmlFor="mon-mongo-command"
        help={t('A JSON object whose first key is the command’s name, run after signing in; it must answer ok: 1. hello alone when left empty.')}>
        <textarea id="mon-mongo-command" rows={2} spellCheck={false} placeholder='{"serverStatus": 1}' value={v.command ?? ''}
          onChange={e => {
            const command = e.target.value.trim() ? e.target.value : undefined
            patch(command ? { command } : { command, database: undefined })
          }} />
      </Field>
      {v.command && (
        <Field label={t('Database name')} htmlFor="mon-mongo-db" help={t('Where the command runs; admin when left empty.')}>
          <input id="mon-mongo-db" value={v.database ?? ''} placeholder="admin" spellCheck={false} autoComplete="off" onChange={e => patch({ database: e.target.value.trim() || undefined })} />
        </Field>
      )}
      <Check label={t('Check a value in the reply')} hint={t('With a JSON query of the command’s reply, or of hello’s without a command.')} checked={!!q}
        onChange={on => patch({ json_query: on ? (q ?? { path: '', value: '' }) : undefined })} />
      {q && (
        <div className="form-row">
          <Field label={t('Path')} htmlFor="mon-mongo-jpath" help={t('Such as connections.current or repl.hosts[0]')}>
            <input id="mon-mongo-jpath" required value={q.path} spellCheck={false} onChange={e => patch({ json_query: { ...q, path: e.target.value } })} />
          </Field>
          <Field label={t('Operator')} htmlFor="mon-mongo-jop">
            <select id="mon-mongo-jop" value={q.operator ?? '=='} onChange={e => patch({ json_query: { ...q, operator: e.target.value === '==' ? undefined : e.target.value } })}>
              {operators.map(o => <option key={o}>{o}</option>)}
            </select>
          </Field>
          <Field label={t('Value')} htmlFor="mon-mongo-jval">
            <input id="mon-mongo-jval" value={q.value} onChange={e => patch({ json_query: { ...q, value: e.target.value } })} />
          </Field>
        </div>
      )}
    </Section>
  )
}

// RADIUSSection is a RADIUS monitor's user, password, shared secret and NAS identifier.
function RADIUSSection({ value, onChange }: { value?: RADIUSSettings; onChange: (v: RADIUSSettings) => void }) {
  const { t } = useI18n()
  const v = value ?? {}
  const patch = (p: Partial<RADIUSSettings>) => onChange({ ...v, ...p })
  return (
    <Section title={t(typeWords.radius)}>
      <div className="form-row">
        <Field label={t('User')} htmlFor="mon-radius-user">
          <input id="mon-radius-user" required value={v.username ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ username: e.target.value.trim() || undefined })} />
        </Field>
        <SecretFile id="mon-radius-pass" value={v.password_file} onChange={password_file => patch({ password_file })} />
      </div>
      <div className="form-row">
        <Field label={t('Shared secret file')} htmlFor="mon-radius-secret" help={t('A file name in the probes’ secrets directory, never the secret.')}>
          <input id="mon-radius-secret" required value={v.secret_file ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ secret_file: e.target.value.trim() || undefined })} />
        </Field>
        <Field label={t('NAS identifier')} htmlFor="mon-radius-nas" help={t('How the probe names itself to the server; beacon-probe when left empty.')}>
          <input id="mon-radius-nas" value={v.nas_identifier ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ nas_identifier: e.target.value.trim() || undefined })} />
        </Field>
      </div>
      <div className="form-row">
        <Field label={t('Called-Station-Id')} htmlFor="mon-radius-called" help={t('Sent when given, for a server whose policies ask for it.')}>
          <input id="mon-radius-called" value={v.called_station_id ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ called_station_id: e.target.value.trim() || undefined })} />
        </Field>
        <Field label={t('Calling-Station-Id')} htmlFor="mon-radius-calling" help={t('Sent when given, for a server whose policies ask for it.')}>
          <input id="mon-radius-calling" value={v.calling_station_id ?? ''} spellCheck={false} autoComplete="off" onChange={e => patch({ calling_station_id: e.target.value.trim() || undefined })} />
        </Field>
      </div>
      <p className="muted-text">{t('The probe sends an Access-Request with the password (PAP) and wants Access-Accept. The server must know each probe location’s address as a client with this secret.')}</p>
    </Section>
  )
}

function TagEditor({ value, known, onChange }: { value: MonitorTag[]; known: TagView[]; onChange: (v: MonitorTag[]) => void }) {
  const { t } = useI18n()
  const [name, setName] = useState('')
  const [val, setVal] = useState('')
  const colours = new Map(known.map(k => [k.name, k.color]))
  const add = () => {
    const n = name.trim()
    if (!n || value.some(x => x.name === n && (x.value ?? '') === val.trim())) return
    onChange([...value, { name: n, value: val.trim() || undefined }])
    setName('')
    setVal('')
  }
  return (
    <div className="mon-tags">
      <span className="tag-list">
        {value.map((x, i) => (
          <Tag key={i} name={x.name} value={x.value} color={colours.get(x.name)} removeLabel={t('Remove tag {name}', { name: x.name })}
            onRemove={() => onChange(value.filter((_, j) => j !== i))} />
        ))}
        {value.length === 0 && <span className="muted-text">{t('No tags')}</span>}
      </span>
      <div className="mon-tag-add">
        <input list="mon-known-tags" value={name} placeholder={t('Tag')} aria-label={t('Tag')} onChange={e => setName(e.target.value)}
          onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } }} />
        <datalist id="mon-known-tags">{known.map(k => <option key={k.name} value={k.name} />)}</datalist>
        <input value={val} placeholder={t('Value (optional)')} aria-label={t('Value (optional)')} onChange={e => setVal(e.target.value)}
          onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } }} />
        <button type="button" className="button btn-sm" onClick={add} disabled={!name.trim()}>{t('Add tag')}</button>
      </div>
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <fieldset className="mon-card mon-form-section">
      <legend className="mon-section-title">{title}</legend>
      {children}
    </fieldset>
  )
}

export function Check({ label, hint, checked, onChange }: { label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className="checkbox-row">
      <input type="checkbox" checked={checked} onChange={e => onChange(e.target.checked)} />
      <span>{label}</span>
      {hint && <small className="muted-text">{hint}</small>}
    </label>
  )
}

function targetLabel(t: (s: string) => string, type: MonitorType): string {
  switch (type) {
    case 'rdap': return t('Domain')
    case 'docker': return t('Container')
    case 'tcp': case 'grpc': case 'game': return t('Host and port')
    case 'ping': case 'dns': return t('Host name')
    case 'tailscale': return t('Node')
  }
  return isService(type) ? t('Host and port') : t('URL')
}

// nameFrom is a new monitor's name when none is given: the host of its URL, or its target.
function nameFrom(m: Monitor): string {
  const target = (m.target ?? '').trim()
  if (!target || m.type === 'push' || m.type === 'group') return ''
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(target)) {
    try {
      return new URL(target).hostname || target
    } catch {
      return target
    }
  }
  return target.slice(0, 150)
}

function keepCommon(x: Monitor): Partial<Monitor> {
  return { id: x.id, name: x.name, description: x.description, locations: x.locations, tags: x.tags, channels: x.channels, severity: x.severity, parent: x.parent }
}

function num(s: string): number | undefined {
  if (s.trim() === '') return undefined
  const n = Number(s)
  return Number.isFinite(n) ? n : undefined
}

function lines(s: string): string[] | undefined {
  const out = s.split('\n').map(x => x.trim()).filter(Boolean)
  return out.length ? out : undefined
}

function list(s: string): string[] | undefined {
  const out = s.split(',').map(x => x.trim()).filter(Boolean)
  return out.length ? out : undefined
}

function headers(s: string): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  for (const line of s.split('\n')) {
    const at = line.indexOf(':')
    if (at > 0) out[line.slice(0, at).trim()] = line.slice(at + 1).trim()
  }
  return Object.keys(out).length ? out : undefined
}

// lowerKeys puts gRPC metadata keys in lower case, as HTTP/2 sends them.
function lowerKeys(o?: Record<string, string>): Record<string, string> | undefined {
  return o && Object.fromEntries(Object.entries(o).map(([k, v]) => [k.toLowerCase(), v]))
}

function toggle(list: string[] | undefined, id: string, on: boolean): string[] | undefined {
  const out = (list ?? []).filter(x => x !== id)
  if (on) out.push(id)
  return out.length ? out : undefined
}

// clean drops the keys whose value is undefined, and gives undefined for an object left empty.
function clean<T extends object>(o: T): T | undefined {
  const out = Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined)) as T
  return Object.keys(out).length ? out : undefined
}

// tidy sends what the type uses, without the empty parts.
function tidy(m: Monitor): Monitor {
  const out: Monitor = { ...m }
  for (const k of ['http', 'browser', 'tcp', 'ping', 'dns', 'registry', 'git', 'rdap', 'grpc', 'rabbitmq', 'game', 'docker', ...serviceTypes] as const) {
    if (k !== m.type) delete out[k]
  }
  if (m.type === 'push' || m.type === 'group') delete out.target
  if (m.type === 'push' || m.type === 'group' || (m.type === 'docker' && !m.docker?.host) || m.type === 'dns' || m.type === 'browser' || m.type === 'tailscale') delete out.ip_version
  return out
}
