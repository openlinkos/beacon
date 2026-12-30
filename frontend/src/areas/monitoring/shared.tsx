// What the monitoring pages share: the REST shapes they read (internal/api/openapi.yaml), the words and tones of
// the states, the marks of the kinds of monitor and channel, small pieces (a status pill, chips, a tag list) and
// the probe locations.
import type { ReactNode } from 'react'
import { Icon } from '../../icons'
import { apiURL, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { Mark, Tag, toast } from '../../ui'
import type { BeatStatus, Tone } from '../../ui'
import { checked } from './checked'
import type { Checked } from './checked'
import type { MachineBinding } from './machine-binding'

// ownAddress is the address Beacon says machines use, or else the one this page came from.
export const ownAddress = (said?: string) => said || window.location.origin

// onlyHere is whether an address names the machine it is used on, so that no other reaches Beacon by it.
export function onlyHere(address: string): boolean {
  try {
    const host = new URL(address).hostname
    return host === 'localhost' || host.endsWith('.localhost') || host === '[::1]' || host.startsWith('127.')
  } catch {
    return false
  }
}

export type MonitorType = 'http' | 'browser' | 'tcp' | 'ping' | 'tailscale' | 'dns' | 'push' | 'postgres' | 'mysql' | 'sqlserver' | 'mongodb' | 'redis' | 'mqtt'
  | 'rabbitmq' | 'kafka' | 'smtp' | 'grpc' | 'docker' | 'snmp' | 'radius' | 'game' | 'registry' | 'git' | 'rdap' | 'group'

// A browser monitor loads its page in the Chromium each probe was given: the statuses that pass, a
// keyword in the page's text once its scripts ran, and the viewport.
export type BrowserSettings = {
  accepted_status?: string[]; keyword?: string; keyword_absent?: boolean; keyword_regex?: boolean; ignore_tls?: boolean
  viewport_width?: number; viewport_height?: number
}

// Screenshot is what a location's browser saw of a browser monitor's page at its latest failed or passed
// check; its image is read at screenshotSrc.
export type Screenshot = {
  monitor: string; location: string; kind: 'failure' | 'success'; at: string; reason?: string; http_status?: number; size: number; url: string
}

// The types that speak a service's own protocol to a host, on its usual port unless the target names
// another, and their settings.
export type ServiceType = 'postgres' | 'mysql' | 'sqlserver' | 'mongodb' | 'redis' | 'mqtt' | 'kafka' | 'smtp' | 'snmp' | 'radius'
export type SQLSettings = { tls?: boolean; ignore_tls?: boolean; username?: string; database?: string; password_file?: string; query?: string; expected?: string }
export type LoginSettings = { tls?: boolean; ignore_tls?: boolean; username?: string; password_file?: string }
export type MQTTSettings = LoginSettings & { topic?: string; keyword?: string; json_query?: JSONQuerySettings }
export type JSONQuerySettings = { path: string; operator?: string; value: string }
export type MongoSettings = {
  tls?: boolean; ignore_tls?: boolean; require_primary?: boolean; username?: string; password_file?: string; auth_source?: string
  database?: string; command?: string; json_query?: JSONQuerySettings
}
export type SMTPSettings = { tls?: boolean; starttls?: boolean; ignore_tls?: boolean }
export const serviceTypes: ServiceType[] = ['postgres', 'mysql', 'sqlserver', 'mongodb', 'redis', 'mqtt', 'kafka', 'smtp', 'snmp', 'radius']

// RabbitMQ asks each node's management API, the target first; Kafka asks the brokers, the target first.
export type RabbitMQSettings = { nodes?: string[]; username?: string; password_file?: string; ignore_tls?: boolean }
export type KafkaSettings = {
  brokers?: string[]; topic?: string; tls?: boolean; ignore_tls?: boolean; username?: string; password_file?: string; mechanism?: string
  produce?: boolean; message?: string
}
// SNMP gets one OID (v3 as a user, at the security level its protocols give); RADIUS signs a user in; a
// game server answers its status query.
export type SNMPSettings = {
  version?: string; community_file?: string; oid?: string; operator?: string; expected?: string
  username?: string; auth_protocol?: string; auth_password_file?: string; priv_protocol?: string; priv_password_file?: string; context_name?: string
}
// The SNMP v3 protocols, as the probe names them.
export const snmpAuthProtocols = ['MD5', 'SHA', 'SHA224', 'SHA256', 'SHA384', 'SHA512']
export const snmpPrivProtocols = ['DES', 'AES']
export const kafkaMechanisms: Record<string, string> = { '': 'PLAIN', 'scram-sha-256': 'SCRAM-SHA-256', 'scram-sha-512': 'SCRAM-SHA-512' }
export type RADIUSSettings = {
  username?: string; password_file?: string; secret_file?: string; nas_identifier?: string; called_station_id?: string; calling_station_id?: string
}
export type GameSettings = { protocol?: string }

// A gRPC monitor asks the standard health service, over TLS unless plaintext (h2c).
export type GRPCSettings = { service?: string; plaintext?: boolean; ignore_tls?: boolean; metadata?: Record<string, string> }

// servicePorts are the ports a service monitor's probe uses when the target names none: plain, then
// over TLS.
export const servicePorts: Record<ServiceType, [number, number]> = {
  postgres: [5432, 5432], mysql: [3306, 3306], sqlserver: [1433, 1433], mongodb: [27017, 27017], redis: [6379, 6379], mqtt: [1883, 8883],
  kafka: [9092, 9092], smtp: [25, 465], snmp: [161, 161], radius: [1812, 1812],
}
export type Status = 'up' | 'down' | 'pending' | 'degraded' | 'maintenance' | 'paused' | 'unknown'

export type MonitorTag = { name: string; value?: string }
export type TagView = { name: string; color: string; monitors: number }

export type HTTPSettings = {
  method?: string
  headers?: Record<string, string>
  body?: string
  accepted_status?: string[]
  keyword?: string
  keyword_absent?: boolean
  keyword_regex?: boolean
  json_query?: { path: string; operator?: string; value: string }
  basic_auth?: { username: string; password_file?: string }
  bearer_token_file?: string
  max_redirects?: number
  ignore_tls?: boolean
  require_tls?: boolean
  proxy_url?: string
  proxy_auth?: { username: string; password_file?: string }
  tls_config?: { ca_file?: string; cert_file?: string; key_file?: string; server_name?: string }
  oauth2?: { client_id: string; client_secret_file?: string; token_url: string; scopes?: string[]; endpoint_params?: Record<string, string> }
  ntlm?: { username: string; password_file?: string; domain?: string; workstation?: string }
}

export type Monitor = {
  id: string
  name: string
  type: MonitorType
  target?: string
  description?: string
  parent?: string
  interval: number
  timeout?: number
  retries: number
  retry_interval?: number
  resend_interval?: number
  locations?: string[]
  regions?: string[]
  tags?: MonitorTag[]
  channels?: string[]
  paused?: boolean
  upside_down?: boolean
  cert_expiry_days?: number
  severity: string
  failure_domain?: string
  labels?: Record<string, string>
  machine?: MachineBinding // the enrolled machine it runs on
  ip_version?: string
  http?: HTTPSettings
  tcp?: { tls?: boolean; ignore_tls?: boolean; query_response?: { expect?: string; send?: string }[] }
  ping?: { packets?: number }
  dns?: { record_type?: string; resolver?: string; expected?: string[] }
  registry?: { repository: string; reference?: string; username?: string; password_file?: string }
  git?: { username?: string; password_file?: string }
  rdap?: { server?: string }
  postgres?: SQLSettings
  mysql?: SQLSettings
  mongodb?: MongoSettings
  redis?: LoginSettings
  mqtt?: MQTTSettings
  smtp?: SMTPSettings
  grpc?: GRPCSettings
  sqlserver?: SQLSettings
  rabbitmq?: RabbitMQSettings
  kafka?: KafkaSettings
  snmp?: SNMPSettings
  radius?: RADIUSSettings
  game?: GameSettings
  browser?: BrowserSettings
  docker?: { host?: string }
}

// gameWords name the game query protocols.
export const gameWords: Record<string, string> = {
  minecraft: msg('Minecraft (Java edition)'), bedrock: msg('Minecraft (Bedrock edition)'), source: msg('Source engine (A2S_INFO)'),
  quake3: msg('id Tech 3 (Quake III, Call of Duty, Urban Terror)'), fivem: msg('FiveM and RedM'),
}

// gamePorts are the ports a game monitor's probe uses when the target names none.
export const gamePorts: Record<string, number> = { source: 27015, bedrock: 19132, quake3: 27960, fivem: 30120 }

// serviceSummary says, in a few words, how a service, gRPC or Docker monitor checks: over TLS, as whom,
// what it wants.
export function serviceSummary(t: (s: string, v?: Record<string, string | number>) => string, m: Monitor): string[] {
  const out: string[] = []
  if (m.type === 'grpc') {
    const g = m.grpc ?? {}
    out.push(g.plaintext ? 'h2c' : g.ignore_tls ? t('TLS, any certificate') : 'TLS')
    if (g.service) out.push(g.service)
    const keys = Object.keys(g.metadata ?? {})
    if (keys.length) out.push(t('metadata {keys}', { keys: keys.join(', ') }))
    return out
  }
  if (m.type === 'docker') return [m.docker?.host ? t('on Docker host {name}', { name: m.docker.host }) : t('on each location’s own host')]
  if (m.type === 'browser') {
    const b = m.browser ?? {}
    if (b.keyword) out.push(b.keyword_absent ? t('without {keyword}', { keyword: b.keyword }) : t('with {keyword}', { keyword: b.keyword }))
    out.push(`${b.viewport_width ?? 1280}×${b.viewport_height ?? 720}`)
    return out
  }
  if (m.type === 'game') return m.game?.protocol ? [t(gameWords[m.game.protocol] ?? m.game.protocol)] : out
  if (m.type === 'rabbitmq') {
    const r = m.rabbitmq ?? {}
    if (r.username) out.push(t('as {user}', { user: r.username }))
    if (r.nodes?.length) out.push(t('{count} more nodes', { count: r.nodes.length }))
    return out
  }
  if (m.type === 'snmp') {
    const s = m.snmp ?? {}
    out.push(s.version === '1' ? 'SNMP v1' : s.version === '3' ? 'SNMP v3' : 'SNMP v2c')
    if (s.version === '3') {
      if (s.username) out.push(t('as {user}', { user: s.username }))
      out.push(s.priv_protocol ? `${s.auth_protocol} + ${s.priv_protocol}` : s.auth_protocol ?? 'noAuthNoPriv')
    }
    if (s.oid) out.push(s.oid)
    if (s.operator) out.push(`${s.operator} ${s.expected ?? ''}`.trim())
    return out
  }
  if (m.type === 'kafka') {
    const k = m.kafka ?? {}
    if (k.tls) out.push(k.ignore_tls ? t('TLS, any certificate') : 'TLS')
    if (k.username) out.push(t('as {user}', { user: k.username }))
    if (k.username && k.mechanism) out.push(kafkaMechanisms[k.mechanism] ?? k.mechanism)
    if (k.topic) out.push(k.produce ? t('writes to {topic}', { topic: k.topic }) : t('topic {topic}', { topic: k.topic }))
    if (k.brokers?.length) out.push(t('{count} more brokers', { count: k.brokers.length }))
    return out
  }
  const s = m[m.type as ServiceType] as (SQLSettings & LoginSettings & MongoSettings & SMTPSettings) | undefined
  if (!s || !serviceTypes.includes(m.type as ServiceType)) return out
  if (s.starttls) out.push('STARTTLS')
  else if (s.tls) out.push(s.ignore_tls ? t('TLS, any certificate') : 'TLS')
  if (s.username) out.push(s.database ? t('as {user} on {database}', { user: s.username, database: s.database }) : t('as {user}', { user: s.username }))
  if (s.query) out.push(s.query)
  if (s.command) out.push(s.command)
  if (m.type === 'mongodb' && s.json_query) out.push(`${s.json_query.path} ${s.json_query.operator ?? '=='} ${s.json_query.value}`)
  if (s.expected) out.push(t('expects {value}', { value: s.expected }))
  if (s.require_primary) out.push(t('primary only'))
  return out
}

export type Beat = {
  at: string; status: string; ok: boolean; location?: string; latency_ms?: number; reason?: string; message?: string; players?: { online: number; max: number }; path?: 'direct' | 'relayed'
}

type MonitorState = {
  status: Status
  since?: string
  reason?: string
  seen?: string
  expected?: string
  failing?: string[]
  last_check?: string
  latency_ms?: number
  uptime_24h?: number
  cert_days_left?: number
  domain_days_left?: number
  beats?: Beat[]
}

export type MonitorItem = Monitor & { state: MonitorState; push_url?: string; push_path?: string; has_push_token?: boolean }

export type Maintenance = {
  id: string
  title: string
  description?: string
  services: string[]
  starts_at: string
  ends_at: string
  created_by: string
  via: string
  created: string
  ended?: string
  cancelled?: boolean
  by_agent?: boolean
  quiet?: { services: string[]; from: string; to: string } // of an agent's change: what a person planned of it
  version: number
  schedule?: {
    strategy: string
    interval_days?: number
    weekdays?: number[]
    days_of_month?: number[]
    start_time?: string
    cron?: string
    minutes?: number
    timezone?: string
  }
}

export type MonitorList = {
  monitors: MonitorItem[]
  counts: Record<string, number>
  total: number
  version: number
  maintenance: Maintenance[]
  alerting?: { ready: boolean; not_ready?: string[]; firing: Record<string, number>; acknowledged: number }
}

export type MonitorEvent = {
  at: string
  status: string
  previous?: string
  reason?: string
  seen?: string
  expected?: string
  locations?: string[]
  duration_seconds?: number
  monitor?: string
  name?: string
}

export type Location = {
  id: string
  name: string
  region: string
  network?: string
  standby?: boolean
  probe?: { timeout?: string; retries?: number }
}

// DockerHost is a Docker Engine on TCP that docker monitors may name (GET /config/docker_hosts); its TLS
// files are names in the probes' secrets directory.
export type DockerHost = {
  name: string; address: string; tls?: boolean; ignore_tls?: boolean; ca_file?: string; cert_file?: string; key_file?: string; server_name?: string
}

export function useDockerHosts(on = true) {
  const r = useResource<{ version: number; docker_hosts?: DockerHost[] }>(on ? '/config/docker_hosts' : null)
  return { ...r, hosts: r.data?.docker_hosts ?? [] }
}

// The states, in the order the console lists them (Uptime Kuma's: what needs a person first, paused
// last), with their words and tones.
export const statuses: Status[] = ['down', 'degraded', 'pending', 'unknown', 'up', 'maintenance', 'paused']

// byState orders monitors as the list shows them: by state in that order, then by name.
export function byState(a: { name: string; state: { status: string } }, b: { name: string; state: { status: string } }): number {
  const rank = (s: string) => {
    const i = statuses.indexOf(s as Status)
    return i < 0 ? statuses.length : i
  }
  return rank(a.state.status) - rank(b.state.status) || a.name.localeCompare(b.name, undefined, { sensitivity: 'base' })
}

const statusWords: Record<Status, string> = {
  up: msg('Up'),
  down: msg('Down'),
  pending: msg('Pending'),
  degraded: msg('Degraded'),
  maintenance: msg('Under maintenance'),
  paused: msg('Paused'),
  unknown: msg('Unknown'),
}

const statusTones: Record<Status, Tone> = {
  up: 'success', down: 'danger', pending: 'warning', degraded: 'warning', maintenance: 'info', paused: 'neutral', unknown: 'neutral',
}

export const statusIcons: Record<Status, string> = {
  up: 'check-circle', down: 'circle-alert', pending: 'clock', degraded: 'triangle-alert', maintenance: 'wrench', paused: 'pause', unknown: 'minus',
}

export function statusWord(s: string): string {
  return statusWords[s as Status] ?? s
}

export function statusTone(s: string): Tone {
  return statusTones[s as Status] ?? 'neutral'
}

// StatusPill shows a state in its colour, with its icon and word: never colour alone.
export function StatusPill({ status, children }: { status: string; children?: ReactNode }) {
  const { t } = useI18n()
  return (
    <span className="mon-pill" data-tone={statusTone(status)}>
      <Icon name={statusIcons[status as Status] ?? 'minus'} size="xs" />
      <span>{children ?? t(statusWord(status))}</span>
    </span>
  )
}

// beatStatus is the heartbeat bar's word for a check.
export function beatStatus(b: Beat): BeatStatus {
  switch (b.status) {
    case 'up':
    case 'down':
    case 'pending':
    case 'maintenance':
      return b.status
    case 'degraded':
      return 'pending'
    case 'paused': // the change to paused passes, but is no check
    case 'unknown':
      return 'unknown'
  }
  return b.ok ? 'up' : 'unknown'
}

// regionWords name the regions of probe locations.
export const regionWords: Record<string, string> = { overseas: msg('Overseas'), mainland: msg('Mainland') }

// ownLocation is Beacon's own probe location, on the server it runs on.
export const ownLocation = 'beacon'

// placeText is where a probe location is, beside its name: its region, which nobody chose for Beacon's own.
export const placeText = (t: (text: string) => string, id: string, region: string) => id === ownLocation ? t('Built-in') : t(regionWords[region] ?? region)

export const typeWords: Record<MonitorType, string> = {
  http: msg('HTTP(s)'),
  browser: msg('Browser (Chromium)'),
  tcp: msg('TCP port'),
  ping: msg('Ping'),
  tailscale: msg('Tailscale ping'),
  dns: msg('DNS'),
  push: msg('Push'),
  postgres: msg('PostgreSQL'),
  mysql: msg('MySQL / MariaDB'),
  sqlserver: msg('Microsoft SQL Server'),
  mongodb: msg('MongoDB'),
  redis: msg('Redis'),
  mqtt: msg('MQTT'),
  rabbitmq: msg('RabbitMQ'),
  kafka: msg('Kafka'),
  smtp: msg('SMTP'),
  grpc: msg('gRPC health'),
  docker: msg('Docker container'),
  snmp: msg('SNMP'),
  radius: msg('RADIUS'),
  game: msg('Game server'),
  registry: msg('Container registry'),
  git: msg('Git repository'),
  rdap: msg('Domain expiry'),
  group: msg('Group'),
}

export const monitorTypes = Object.keys(typeWords) as MonitorType[]

// typeMarks are the icon and the colour of a monitor's type, on its row and its page.
export const typeMarks: Record<MonitorType, { icon: string; hue: number }> = {
  http: { icon: 'globe', hue: 252 }, browser: { icon: 'monitor', hue: 252 }, tcp: { icon: 'plug', hue: 200 }, ping: { icon: 'radio', hue: 165 },
  tailscale: { icon: 'radar', hue: 275 }, dns: { icon: 'search', hue: 200 }, push: { icon: 'upload', hue: 330 },
  postgres: { icon: 'database', hue: 245 }, mysql: { icon: 'cylinder', hue: 215 }, sqlserver: { icon: 'server', hue: 25 }, mongodb: { icon: 'leaf', hue: 150 }, redis: { icon: 'database-zap', hue: 25 },
  mqtt: { icon: 'radio-tower', hue: 300 }, rabbitmq: { icon: 'inbox', hue: 45 }, kafka: { icon: 'workflow', hue: 275 }, smtp: { icon: 'mail', hue: 45 }, grpc: { icon: 'heart-pulse', hue: 185 },
  docker: { icon: 'container', hue: 235 }, snmp: { icon: 'network', hue: 185 }, radius: { icon: 'key-round', hue: 300 }, game: { icon: 'gamepad', hue: 320 },
  registry: { icon: 'layers', hue: 235 }, git: { icon: 'git-commit', hue: 35 }, rdap: { icon: 'calendar-clock', hue: 75 }, group: { icon: 'folder', hue: 82 },
}

// reasonWords say a failure's reason (probe_failure_info{reason}) in words.
const reasonWords: Record<string, string> = {
  dns: msg('DNS lookup failed'),
  connect: msg('Connection failed'),
  timeout: msg('Timed out'),
  tls: msg('TLS handshake failed'),
  not_ssl: msg('Not served over TLS'),
  http_status: msg('Unexpected HTTP status'),
  body: msg('Keyword not found'),
  keyword: msg('Keyword check failed'),
  json_query: msg('JSON query did not match'),
  no_push: msg('No push received'),
  failed: msg('The job reported a failure'),
  push_down: msg('The job reported a failure'),
  upside_down: msg('Upside down: the check passed'),
  no_reply: msg('No echo reply'),
  dns_answer: msg('Unexpected DNS answer'),
  auth: msg('Authentication failed'),
  banner: msg('Unexpected reply'),
  manifest: msg('Manifest not found'),
  protocol: msg('Protocol error'),
  redirects: msg('Too many redirects'),
  config: msg('Check misconfigured'),
  certificate: msg('Certificate expiring'),
  domain: msg('Domain expiring'),
  not_serving: msg('Not serving'),
  not_found: msg('Container not found'),
  not_running: msg('Container not running'),
  unhealthy: msg('Container unhealthy'),
  proxy: msg('Proxy failed'),
  oauth2: msg('No OAuth 2 token'),
  alarm: msg('Resource alarm in effect'),
  topic: msg('Topic unavailable'),
  no_such_object: msg('No such OID'),
  value: msg('Value did not match'),
  browser: msg('No browser at the probe'),
  tailscale: msg('No Tailscale at the probe'),
}

// Facts are what a failed check saw and what its monitor expects, where the reason alone hides them.
export type Facts = { seen?: string; expected?: string }

// factWords say a reason with its facts: with both, with what was seen alone, with what was expected alone.
const factWords: Record<string, [both: string, seen: string, expected: string]> = {
  http_status: [msg('HTTP {seen}, expected {expected}'), msg('HTTP {seen}'), ''],
  body: ['', msg('Keyword “{seen}” found'), msg('Keyword “{expected}” not found')],
  keyword: ['', msg('Keyword “{seen}” found'), msg('Keyword “{expected}” not found')],
  dns_answer: [msg('DNS answered {seen}, expected {expected}'), msg('DNS answered {seen}'), msg('Unexpected DNS answer, expected {expected}')],
  json_query: [msg('JSON query gave {seen}, expected {expected}'), msg('JSON query gave {seen}'), msg('JSON query did not match, expected {expected}')],
  value: [msg('Value {seen}, expected {expected}'), msg('Value {seen}'), msg('Value did not match, expected {expected}')],
  tls: ['', msg('Certificate expired on {seen}'), ''],
}

// reasonText says a reason in words, with what was seen and expected where they say more (as Beacon's
// messages do: monitor.Why); a gRPC status's (grpc_unavailable) names the status.
export function reasonText(t: (s: string, v?: Record<string, string | number>) => string, reason?: string, facts?: Facts): string {
  if (!reason) return ''
  const { seen = '', expected = '' } = facts ?? {}
  const said = factWords[reason]?.[seen && expected ? 0 : seen ? 1 : 2]
  if (said && (seen || expected)) return t(said, { seen, expected })
  const w = reasonWords[reason]
  if (!w && reason.startsWith('grpc_')) return t('gRPC status {status}', { status: reason.slice(5).toUpperCase() })
  return w ? t(w) : reason
}

// afterDoubleClick does fn once the second click of a double click is over: until then what an action changed
// under the pointer (Pause, now Resume) takes no click.
export function afterDoubleClick(fn: () => void) {
  window.setTimeout(fn, 500)
}

// useChecked says what a check on demand found, with the tone it has; useCheckedToast says it in a toast.
export function useChecked() {
  const { t } = useI18n()
  const { locations } = useLocations()
  return (out: Checked, upsideDown?: boolean) => checked(t, out,
    r => reasonText(t, r.reason, r.http_status && r.reason === 'http_status' ? { seen: String(r.http_status) } : r), l => locationName(locations, l), upsideDown)
}

export function useCheckedToast() {
  const said = useChecked()
  return (out: Checked, upsideDown?: boolean) => toast(...said(out, upsideDown))
}

// providerWords name the kinds of notification channel, as the channels' page and a monitor's form say them.
export const providerWords: Record<string, string> = {
  webhook: msg('Webhook (signed JSON)'),
  slack: msg('Slack'),
  discord: msg('Discord'),
  telegram: msg('Telegram'),
  teams: msg('Microsoft Teams'),
  email: msg('E-mail (SMTP)'),
  feishu_app: msg('Feishu app'), feishu: msg('Feishu group bot'),
  dingtalk: msg('DingTalk'),
  wecom: msg('WeCom'),
  pushover: msg('Pushover'),
  bark: msg('Bark'),
  ntfy: msg('ntfy'),
  gotify: msg('Gotify'),
  matrix: msg('Matrix'),
  google_chat: msg('Google Chat'),
  mattermost: msg('Mattermost'),
  rocket_chat: msg('Rocket.Chat'),
  pagerduty: msg('PagerDuty'),
  opsgenie: msg('Opsgenie'),
  signal: msg('Signal (signal-cli-rest-api)'),
  pushbullet: msg('Pushbullet'),
  twilio: msg('Twilio SMS'),
  serverchan: msg('ServerChan'),
  pushplus: msg('PushPlus'),
  pushdeer: msg('PushDeer'),
  home_assistant: msg('Home Assistant'),
  splunk_oncall: msg('Splunk On-Call (VictorOps)'),
  line: msg('LINE'),
  zulip: msg('Zulip'),
  webex: msg('Webex'),
  flock: msg('Flock'),
  kook: msg('KOOK'),
  pushsafer: msg('Pushsafer'),
  gorush: msg('gorush'),
  threema: msg('Threema'),
  grafana_oncall: msg('Grafana OnCall'),
  goalert: msg('GoAlert'),
  pagertree: msg('PagerTree'),
  signl4: msg('SIGNL4'),
  squadcast: msg('Squadcast'),
  alerta: msg('Alerta'),
  stackfield: msg('Stackfield'),
  bitrix24: msg('Bitrix24'),
  mailgun: msg('Mailgun'),
  sendgrid: msg('SendGrid'),
  resend: msg('Resend'),
  brevo: msg('Brevo'),
  techulus_push: msg('Techulus Push'),
  apprise_api: msg('Apprise API'),
  onebot: msg('OneBot (QQ)'),
  whapi: msg('Whapi.Cloud (WhatsApp)'),
  waha: msg('WAHA (WhatsApp HTTP API)'),
  keep: msg('Keep'),
  sevenio: msg('seven.io SMS'),
  '46elks': msg('46elks SMS'),
  octopush: msg('Octopush SMS'),
  smsc: msg('SMSC'),
  smseagle: msg('SMSEagle'),
}

// fieldWords label a provider's fields by name; a provider's own word for one, keyed type.name, comes first.
const fieldWords: Record<string, string> = {
  url: msg('URL'),
  signing_secret: msg('Signing secret'),
  'webhook.version': msg('Payload version'),
  webhook_url: msg('Webhook URL'),
  bot_token: msg('Bot token'),
  chat_id: msg('Chat ID'),
  actions: msg('Actions from the chat'),
  'slack.app_token': msg('App-level token'),
  api_url: msg('API address'),
  host: msg('SMTP server'),
  port: msg('Port'),
  security: msg('Security'),
  username: msg('Username'),
  password: msg('Password'),
  from: msg('Sender'),
  to: msg('Recipients'),
  sign_secret: msg('Signing secret'),
  user_key: msg('User key'),
  app_token: msg('Application token'),
  priority: msg('Priority'),
  device_url: msg('Device URL'),
  server_url: msg('Server address'),
  topic: msg('Topic'),
  token: msg('Access token'),
  homeserver_url: msg('Homeserver address'),
  room_id: msg('Room ID'),
  access_token: msg('Access token'),
  channel: msg('Channel'),
  routing_key: msg('Integration key'),
  region: msg('Region'),
  api_key: msg('API key'),
  number: msg('Sender number'),
  recipients: msg('Recipients'),
  account_sid: msg('Account SID'),
  auth_token: msg('Auth token'),
  send_key: msg('SendKey'),
  push_key: msg('Push key'),
  service: msg('Notify action'),
  rest_url: msg('REST endpoint URL'),
  channel_access_token: msg('Channel access token'),
  'twilio.from': msg('Sender number'),
  'twilio.to': msg('Recipient number'),
  'line.to': msg('Recipient'),
  integration_url: msg('Integration URL'),
  environment: msg('Environment'),
  private_key: msg('Private key'),
  device: msg('Device'),
  device_tokens: msg('Device tokens'),
  platform: msg('Platform'),
  site_url: msg('Site address'),
  bot_email: msg('Bot email'),
  channel_id: msg('Channel ID'),
  secret: msg('API secret'),
  'gorush.topic': msg('Bundle ID'),
  'threema.from': msg('Gateway ID'),
  'threema.to': msg('Recipient’s Threema ID'),
  domain: msg('Sending domain'),
  api_login: msg('Account email'),
  sender: msg('Sender name'),
  sms_type: msg('SMS type'),
  login: msg('Login name'),
  dialog_id: msg('Chat ID'),
  config_key: msg('Configuration key'),
  urls: msg('Apprise URLs'),
  tag: msg('Tags'),
  message_type: msg('Message type'),
  target_id: msg('Recipient'),
  session: msg('Session'),
  'sevenio.from': msg('Sender'),
  '46elks.from': msg('Sender'),
  '46elks.to': msg('Recipient number'),
  '46elks.username': msg('API username'),
  '46elks.password': msg('API password'),
  'whapi.to': msg('Recipient'),
  'feishu_app.domain': msg('Feishu edition'),
  'feishu_app.chat_id': msg('Alert chat ID'),
  app_id: msg('App ID'),
  app_secret: msg('App secret'),
  retry: msg('Repeats every'),
  expire: msg('Stops after'),
}

export const channelFieldWord = (type: string, name: string) => fieldWords[type + '.' + name] ?? fieldWords[name] ?? name

// channelGroups sort the kinds of notification channel, as Uptime Kuma groups its own, each with its icon; a kind
// the server offers that is in none of them comes under Other. Whoever reads Chinese finds Mainland China's first.
export const channelGroups: { label: string; icon: string; kinds: string[] }[] = [
  { label: msg('Webhook'), icon: 'braces', kinds: ['webhook'] },
  { label: msg('Email services'), icon: 'mail', kinds: ['email', 'mailgun', 'sendgrid', 'resend', 'brevo'] },
  { label: msg('Team chat'), icon: 'users', kinds: ['slack', 'discord', 'teams', 'google_chat', 'mattermost', 'rocket_chat', 'zulip', 'webex', 'flock', 'stackfield', 'bitrix24', 'matrix'] },
  { label: msg('Messengers'), icon: 'send', kinds: ['telegram', 'signal', 'line', 'threema', 'kook', 'onebot', 'whapi', 'waha'] },
  { label: msg('Mainland China'), icon: 'users', kinds: ['feishu', 'feishu_app', 'dingtalk', 'wecom', 'serverchan', 'pushplus', 'pushdeer'] },
  { label: msg('Push notifications'), icon: 'bell', kinds: ['pushover', 'pushbullet', 'pushsafer', 'bark', 'ntfy', 'gotify', 'gorush', 'techulus_push', 'apprise_api', 'home_assistant'] },
  { label: msg('Incident management'), icon: 'life-buoy', kinds: ['pagerduty', 'opsgenie', 'splunk_oncall', 'grafana_oncall', 'goalert', 'pagertree', 'signl4', 'squadcast', 'alerta', 'keep'] },
  { label: msg('SMS'), icon: 'phone', kinds: ['twilio', 'sevenio', '46elks', 'octopush', 'smsc', 'smseagle'] },
]

// The hues people know the best known kinds by.
const channelHues: Record<string, number> = {
  slack: 330, discord: 275, teams: 285, google_chat: 150, telegram: 230, feishu: 250, feishu_app: 250, feishu_bot: 250, pushover_rule: 235, bark_rule: 25, dingtalk: 245, wecom: 215, line: 150,
  matrix: 165, pushover: 235, bark: 25, ntfy: 165, pagerduty: 150, opsgenie: 255, twilio: 20, home_assistant: 215, grafana_oncall: 45,
}

const channelIcons: Record<string, string> = { serverchan: 'bell', pushplus: 'bell', pushdeer: 'bell', home_assistant: 'home', feishu_app: 'users', feishu_bot: 'users' }

// ChannelMark is the icon and the colour of a kind of notification channel.
export function ChannelMark({ type }: { type: string }) {
  const icon = channelIcons[type] ?? channelGroups.find(g => g.kinds.includes(type))?.icon ?? 'bell'
  return <Mark icon={icon} hue={channelHues[type]} size="sm" quiet />
}

export function percent(fmt: { percent: (f: number, d?: number) => string }, v?: number | null): string {
  return v === undefined || v === null ? '–' : fmt.percent(v, v >= 0.9999 || v === 0 ? 0 : 2)
}

export function ms(fmt: { number: (n: number, o?: Intl.NumberFormatOptions) => string }, v?: number | null): string {
  return v === undefined || v === null ? '–' : v < 1 ? '<1 ms' : fmt.number(Math.round(v)) + ' ms'
}

// Chips is a row of choices, one current, that live in the address or in state. The first is the one with
// nothing chosen: another pressed again goes back to it.
export function Chips<T extends string>({ value, options, onChange, label }: {
  value: T
  options: { value: T; label: string; count?: number }[]
  onChange: (v: T) => void
  label: string
}) {
  return (
    <div className="mon-chips" role="group" aria-label={label}>
      {options.map(o => (
        <button
          key={o.value}
          type="button"
          className={'facet-chip' + (o.value === value ? ' is-active' : '')}
          aria-pressed={o.value === value}
          onClick={() => onChange(o.value === value ? options[0].value : o.value)}
        >
          <span>{o.label}</span>
          {o.count !== undefined && <span className="facet-count">{o.count}</span>}
        </button>
      ))}
    </div>
  )
}

// RowName is an object's name in its row: its mark, its name with what stands beside it, and under it what tells
// it from the others.
export function RowName({ mark, name, sub, children }: { mark: ReactNode; name: ReactNode; sub?: ReactNode; children?: ReactNode }) {
  return (
    <span className="mon-row-name">
      {mark}
      <span className="mon-row-text">
        <span className="mon-row-title"><strong>{name}</strong>{children}</span>
        {sub && <small>{sub}</small>}
      </span>
    </span>
  )
}

// Tags shows a monitor's tags in their colours.
export function Tags({ tags, colours }: { tags?: MonitorTag[]; colours?: Map<string, string> }) {
  if (!tags?.length) return null
  return (
    <span className="tag-list">
      {tags.map(tg => <Tag key={tg.name + (tg.value ?? '')} name={tg.name} value={tg.value} color={colours?.get(tg.name)} />)}
    </span>
  )
}

// screenshotSrc is where the console reads a screenshot's image, with the session's cookie; the time
// it was taken in the address, so that a newer one is never an older one from the cache.
function screenshotSrc(s: Screenshot): string {
  return apiURL('/monitors/' + encodeURIComponent(s.monitor) + '/screenshots/' + encodeURIComponent(s.location) + '/' + s.kind, { at: Date.parse(s.at) || 0 })
}

// Screenshots shows what the locations' browsers saw of a page: each failure first, the newest first, a
// thumbnail that opens the image whole.
export function Screenshots({ shots, locations }: { shots: Screenshot[]; locations: Location[] }) {
  const { t, format } = useI18n()
  const sorted = [...shots].sort((a, b) => (a.kind === b.kind ? Date.parse(b.at) - Date.parse(a.at) : a.kind === 'failure' ? -1 : 1))
  return (
    <ul className="mon-shots">
      {sorted.map(s => {
        const where = locationName(locations, s.location)
        const what = s.kind === 'failure'
          ? t('Failed: {reason}', { reason: reasonText(t, s.reason) + (s.http_status ? ' (HTTP ' + s.http_status + ')' : '') })
          : t('Passed')
        return (
          <li key={s.location + s.kind}>
            <figure className="mon-shot" data-kind={s.kind}>
              <a href={screenshotSrc(s)} target="_blank" rel="noopener noreferrer" aria-label={t('Open the screenshot from {location} whole', { location: where })}>
                <img src={screenshotSrc(s)} loading="lazy" alt={t('What the browser at {location} saw: {what}', { location: where, what })} />
              </a>
              <figcaption>
                <strong>{where}</strong>
                <span className="mon-pill" data-tone={s.kind === 'failure' ? 'danger' : 'success'}>{what}</span>
                <time className="muted-text" dateTime={s.at}>{format.dateTime(s.at)}</time>
              </figcaption>
            </figure>
          </li>
        )
      })}
    </ul>
  )
}

// useLocations reads the probe locations, for names and pickers.
export function useLocations() {
  const r = useResource<{ version: number; locations?: Location[] }>('/config/locations')
  return { ...r, locations: r.data?.locations ?? [] }
}

export function locationName(locations: Location[], id: string): string {
  return locations.find(l => l.id === id)?.name || id
}

export const severities = ['critical', 'warning', 'info'] as const
export const severityWords: Record<string, string> = { critical: msg('Critical'), warning: msg('Warning'), info: msg('Info') }

function severityTone(s: string): string {
  return s === 'critical' ? 'danger' : s === 'warning' ? 'warning' : 'neutral'
}

export function SeverityPill({ severity }: { severity: string }) {
  const { t } = useI18n()
  return <span className={'pill-status ' + severityTone(severity)}>{t(severityWords[severity] ?? severity)}</span>
}
