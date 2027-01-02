// The bastion's resources as the REST API answers them (internal/api/openapi.yaml).
import type { VaultLink } from '../vault/shared'

// Cluster is a Kubernetes cluster whose credential Beacon keeps (never shown: only its kind and that it
// is set). url is where kubectl reaches it through Beacon; use, whether the reader may use it now.
export type Cluster = {
  name: string
  server: string
  ca?: string
  insecure_skip_tls_verify?: boolean
  tls_server_name?: string
  credential: { kind?: 'token' | 'client_certificate'; set: boolean }
  link?: VaultLink // the vault item it comes from
  impersonate: boolean
  labels?: Record<string, string>
  groups?: string[]
  critical?: boolean
  note?: string
  url?: string
  use: boolean
  version: number
  added: string
  added_by?: string
  updated?: string
  updated_by?: string
}

// ClusterCheck is what checking a cluster found.
export type ClusterCheck = { cluster: string; reachable: boolean; authenticated: boolean; version?: string; user?: string; problem?: string; duration_ms: number }

// KubeRequest is a request through the Kubernetes proxy, as the audit log keeps it.
export type KubeRequest = {
  cluster: string; verb: string; method: string; path?: string; api_group?: string; resource?: string; subresource?: string
  namespace?: string; name?: string; status: number; duration_ms: number; run?: string; reason?: string; session?: string
  user_agent?: string; refused?: string; error?: string; body?: unknown; body_omitted?: string
}

// Database is a database server whose logins Beacon keeps (never shown: each account says only whether
// one is kept, when and by whom, and the vault item it comes from, if one). use: whether the reader may use it now, as an account whose use
// is set; forward, the ssh command that forwards a local port to it for the reader's own client.
export type DatabaseEngine = 'postgres' | 'mysql' | 'sqlserver' | 'mongodb' | 'redis'
export type DatabaseAccount = { name: string; note?: string; login_set: boolean; login_set_at?: string; login_set_by?: string; link?: VaultLink; use: boolean }
export type Database = {
  name: string
  engine: DatabaseEngine
  address: string
  via?: string // the machine Beacon reaches it through; none: from Beacon's host
  destination: string // where its logins are sent: address, and via
  tls: 'off' | 'require' | 'verify'
  ca?: string
  tls_server_name?: string
  default_database?: string // for Redis, a number
  auth_source?: string // MongoDB's: the database its users are defined in; none, admin
  accounts: DatabaseAccount[]
  labels?: Record<string, string>
  groups?: string[]
  critical?: boolean
  note?: string
  use: boolean
  forward?: string
  version: number
  added: string
  added_by?: string
  updated?: string
  updated_by?: string
}

// SQLResult is what one statement run through Beacon came to: its columns and rows (as text; null for
// NULL), or MongoDB's and Redis's reply as JSON (with Redis's reply's type), the rows it returned or
// affected, and the server's error. session is the connection's session.
export type SQLColumn = { name: string; type?: string }
// DatabaseCheck is what checking an account's login found (POST /databases/NAME/accounts/ACCOUNT/check):
// Beacon signed in with the login it keeps and signed out, or why it could not. Never the login.
export type DatabaseCheck = {
  check_id: string
  database: string
  account: string
  engine: DatabaseEngine
  via?: string
  tls: 'off' | 'require' | 'verify'
  status: 'ready' | 'no_login' | 'unreachable' | 'tls_failed' | 'login_refused' | 'protocol_error'
  server_version?: string
  problem?: string
  duration_ms: number
  checked_at: string
}

export type SQLResult = {
  database: string
  account: string
  database_name?: string
  columns?: SQLColumn[]
  rows?: (string | null)[][]
  reply?: unknown
  reply_type?: string
  row_count: number
  tag?: string
  truncated?: boolean
  error?: { code: string; state?: string; message: string }
  timed_out?: boolean
  duration_ms: number
  session: string
  command?: number
  next?: string
  note?: string
}

// AccountGrant is an account the reader (or a subject) may use a machine as, in every way Beacon offers.
type AccountGrant = { account: string }
export type MachineAccount = { name: string; note?: string }
// An account as a machine shows it: on a Telnet device, whether Beacon keeps its login (never the login)
// and the prompts it waits for when they are not the defaults.
export type MachineAccountView = MachineAccount & {
  login_set?: boolean; link?: VaultLink; login_prompt?: string; password_prompt?: string; shell_prompt?: string
  connectivity?: Connectivity // its last check of SSH
  connectivity_history?: ConnectivityRun[] // on the machine's own page: its checks in runs of the same outcome, oldest first
}
// A check of a machine's SSH as an account, and checks of one account in a row with the same outcome.
export type Connectivity = { status: string; checked_at: string; account?: string }
export type ConnectivityRun = { status: string; from: string; to: string; checks: number }
// A port behind a machine that is a database's: forwards to it have their SQL statements recorded.
export type MachineDatabase = { port: number; kind: string }
// What Beacon read of a forward to a database (on the forward's session, once it ended).
export type ForwardDatabase = { kind: string; user?: string; name?: string; statements: number; unrecorded?: string }

type LastSession = { id: string; started: string; actor: string; kind: string; live: boolean }

// Collector is a machine's collector (beacon-probe): its state and what it last said of the machine.
export type Collector = {
  state: 'none' | 'installing' | 'reporting' | 'silent'
  version?: string
  last_seen?: string | null
  cpu?: number | null
  memory?: number | null
  load1?: number | null
  disk?: number | null
  installed?: string
  pending?: 'install' | 'remove'
  job?: string
  interval_seconds?: number
}

export type Machine = {
  name: string
  collector?: Collector // left out for a Telnet device
  metadata_version: number
  address: string // where its gateway connects to, for a machine behind one
  gateway?: string // the machine Beacon reaches it through
  destination?: string // of a Telnet device: where its login is sent, address and gateway
  gateway_for?: string[] // the machines that go through it
  // telnet: a network device with a shell and no files: no host key, no setup, no file manager; Beacon
  // signs in with the login it keeps for the account (login_set), or a person types it at its prompt
  protocol: 'ssh' | 'telnet'
  user: string
  host_key_fingerprint: string
  critical?: boolean
  note?: string
  added: string
  added_by?: string
  accounts: MachineAccountView[]
  platform: string
  labels: Record<string, string>
  groups: string[]
  databases?: MachineDatabase[]
  reachable: boolean
  access: AccountGrant[]
  connector?: boolean
  connected?: boolean
  connected_since?: string
  last_session?: LastSession
  favourite?: boolean // the person starred it
  // its last check of SSH, by Beacon every few minutes or by Check SSH: its default account's (each
  // account has its own); none until it is first checked
  connectivity?: Connectivity
}

export type MachineList = { machines: Machine[]; ssh_config?: string; known_hosts?: string }


// GET /api/v1/ssh: whether the SSH channel is on and whether the pause switch is thrown.
export type SSHState = { enabled: boolean; paused?: boolean; paused_since?: string; address?: string }

export type MachineDetail = {
  machine: Machine
  ssh_config?: string
  known_hosts?: string
  setup?: string
  connector?: { script: string; host_key_pending?: boolean }
  group_paths: Record<string, string>
}

export type MachineGroup = { id: string; name: string; parent?: string; note?: string; path: string; machines: number; created: string; created_by?: string; version: number }

export type Subject = { kind: 'person' | 'group' | 'everyone' | 'agent' | 'token'; name?: string }
type LabelSelector = { key: string; value?: string }
export type MachineSelector = { all?: boolean; names?: string[]; groups?: string[]; labels?: LabelSelector[] }

export type AccessRule = {
  id: string
  name: string
  description?: string
  subjects: Subject[]
  machines: MachineSelector
  clusters?: MachineSelector // Kubernetes clusters, which the subjects use with kubectl
  databases?: MachineSelector // databases Beacon keeps the logins of, which the subjects use through Beacon
  database_accounts?: string[] // none: every account of the databases
  accounts?: string[]
  valid_from?: string
  valid_until?: string
  enabled: boolean
  state: 'active' | 'scheduled' | 'expired' | 'disabled'
  direct: boolean
  origin?: string
  machine_until?: Record<string, string>
  version: number
  created: string
  created_by?: string
  updated?: string
  updated_by?: string
}

export type Reacher = { subject: string; name: string; kind: 'person' | 'agent' | 'token'; owner?: boolean; access: AccountGrant[]; rules: string[] }

export type Session = {
  id: string
  agent: string
  principal?: string
  via: string
  machine: string
  gateway?: string // the machine Beacon reached the machine through
  account?: string
  kind: string
  command?: string
  started: string
  ended?: string
  exit?: number
  commands?: number // how many were run in it; none without any
  address?: string // where the client connected to Beacon from
  recording_available?: boolean // it has a replay
  bytes_in: number
  bytes_out: number
  recording?: string
  recording_state?: string
  transcript_state?: string
  stopped?: string
  stopped_by?: string
  stop_reason?: string
  risk?: string
  job?: string
  pty?: boolean // it has a terminal: only such a session can be shared
  database?: ForwardDatabase // a forward to a database's port
  protocol?: 'telnet' // a session on a Telnet device; none for SSH
  signed_in_as?: string // on a Telnet device: the device's user Beacon signed in as
  cluster?: string // a session in a Kubernetes pod (machine is then cluster:NAME): the cluster, its namespace, pod and container
  namespace?: string
  pod?: string
  container?: string
  live: boolean
  page?: string
  participants?: SessionParticipant[] // who joined it through a share, each time they joined
}

// SessionParticipant is someone who joined a session through a share, on its record.
export type SessionParticipant = { name: string; principal: string; share: string; mode: ShareMode; joined: string; left?: string }

// ShareMode is what a share lets someone do: watch, or watch and type.
export type ShareMode = 'watch' | 'type'

// SessionShare is a share of a live session: with a person, or a link any signed-in person may use.
// capped says why that person would only watch though the share lets them type; code, a link's secret,
// comes once, when the link is made.
export type SessionShare = {
  id: string
  session: string
  machine: string
  account?: string
  owner: string
  person?: string
  link?: boolean
  mode: ShareMode
  by: string
  created: string
  expires: string
  capped?: string
  code?: string
  url?: string
}

// Participant is someone in a shared session now.
export type Participant = { id: string; name: string; share: string; mode: ShareMode; joined: string; capped?: string }

export type SessionCommand = {
  command: string; offset: number; exit?: number; started: string; ms: number; risk?: string; by?: string
  kind?: string; database?: string; database_user?: string; prepared?: boolean // kind sql: a statement sent through a forward
  within?: string // the command it was entered inside, such as sudo -i
  record?: number // its command record, whose output /commands/{seq}/output reads
}

export type Transcript = Session & {
  stdin?: string
  stdout?: string
  stderr?: string
  commands?: (SessionCommand & { output?: string })[]
  recording_available?: boolean
}

// CommandRecord is one line entered in a terminal, one command run by itself or by a job, or one statement sent to a
// database. Its session is open (live), over (ended) or no longer kept (gone), and its recording can be played or not.
// One that runs still has no number yet.
export type CommandRecord = {
  seq: number
  running?: boolean
  time: string // when it started
  session: string
  offset: number
  actor: string
  person?: string
  agent?: string
  via: string
  kind: string
  machine: string
  account?: string
  command: string
  within?: string // the command it was entered inside, such as sudo -i; none at the machine's own shell
  session_state?: 'live' | 'ended' | 'gone'
  recording_available?: boolean
  exit?: number
  duration_ms?: number
  risk?: string
  rule?: string
  database?: string // kind sql: the database, the user and whether it was prepared
  database_user?: string
  prepared?: boolean
  rows?: number // kind sql on a database Beacon keeps the login of: its rows (MongoDB's documents), its reply's type (Redis's), or its error
  reply?: string
  error?: string
  secrets?: { item: string; name?: string; field?: string; as: string }[] // the vault's, which it was given
  run?: string // the agent run it was for, and why, as its agent said
  reason?: string
}

export type TransferRecord = {
  seq: number
  time: string
  session: string
  actor: string
  via: string
  machine: string
  account?: string
  operation: string
  path: string
  to?: string
  mode?: string // the permissions it was given, in octal; an upload has them too
  owner?: string // and the owner and group (uid:gid), the size and the modification time
  new_size?: number
  modified?: string
  size: number
  result: 'ok' | 'failed' | 'denied'
  error?: string
  protocol: string
  // a file written: what it was and became, and whether a diff of it is kept (or why not)
  sha256_before?: string
  sha256_after?: string
  new_file?: boolean
  diff?: boolean
  diff_omitted?: 'secret' | 'binary' | 'too_large' | 'unknown'
  session_state?: 'live' | 'ended' | 'gone'
  run?: string // the agent run it was for, as its agent said
}

export type JobResult = {
  machine: string
  account?: string
  state: string
  exit_code?: number
  session?: string
  started?: string
  ended?: string
  duration_ms?: number
  output?: string
  truncated?: boolean
  error?: string
  code?: string
}

export type Job = {
  id: string
  command: string
  cwd?: string
  timeout: number
  actor: string
  via: string
  background?: boolean
  schedule?: string // the saved job whose run it is
  trigger?: { alert: string; episode?: string; rule?: string; rule_name?: string; delivery?: string } // the alert it ran for, and the healing rule that ran it
  file?: { name: string; size: number; sha256: string; path: string } // a file sent to the machines instead of a command
  state: 'running' | 'done' | 'stopped' | 'interrupted'
  created: string
  ended?: string
  stopped_by?: string
  results: JobResult[]
}

// JobOutcome is how a run went, or goes: its state, and how many of its machines did not end well.
export type JobOutcome = { state: string; machines: number; failed: number }

export type ScheduleRun = { at: string; job?: string; state: 'started' | 'refused' | 'skipped'; error?: string }

// JobSchedule is a saved job: a command with its machines, run by hand (neither cron nor every) or on a
// schedule. enabled is whether the schedule starts it.
export type JobSchedule = {
  id: string
  name: string
  command: string
  machines?: string[]
  groups?: string[]
  account?: string
  cwd?: string
  timeout?: number
  cron?: string
  every?: number
  time_zone?: string
  enabled: boolean
  creator: string
  creator_name: string
  next_run?: string
  running?: boolean
  last_result?: JobOutcome // of its last run; none when that was refused or skipped
  runs?: ScheduleRun[]
  version: number
  created: string
  updated?: string
  updated_by?: string
}

export type FileEntry = { name: string; type: 'file' | 'dir' | 'link' | 'other'; size: number; mode: string; modified?: string }
export type Listing = { machine: string; account: string; path: string; entries: FileEntry[]; session: string; count?: number; more?: boolean }

export function subjectKey(s: Subject): string {
  if (s.kind === 'everyone') return 'everyone'
  return (s.kind === 'person' ? 'user' : s.kind) + ':' + (s.name ?? '')
}

export function enc(s: string): string {
  return encodeURIComponent(s)
}

type Translate = (key: string, vars?: Record<string, string | number>) => string

// labelsText writes labels as k=v, comma-separated, and labelsOf reads them back.
export const labelsText = (l?: Record<string, string>) => Object.entries(l ?? {}).map(([k, v]) => k + '=' + v).join(', ')
export function labelsOf(s: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of s.split(',')) {
    const [k, v] = part.split('=')
    if (k?.trim() && v?.trim()) out[k.trim()] = v.trim()
  }
  return out
}

// isTelnet reports whether a machine is a Telnet device.
export const isTelnet = (m?: { protocol?: string }) => m?.protocol === 'telnet'

// protocolText names a machine's protocol.
export function protocolText(protocol?: string): string {
  return protocol === 'telnet' ? 'Telnet' : 'SSH'
}

// databaseText names a kind of database.
export function databaseText(kind: string): string {
  return ({ postgres: 'PostgreSQL', mysql: 'MySQL', sqlserver: 'SQL Server', mongodb: 'MongoDB', redis: 'Redis' } as Record<string, string>)[kind] ?? kind
}

// milliseconds writes a short duration in the reader's language: under a millisecond, <1 ms.
export function milliseconds(number: (n: number, options?: Intl.NumberFormatOptions) => string, ms: number): string {
  const unit: Intl.NumberFormatOptions = { style: 'unit', unit: 'millisecond', unitDisplay: 'narrow' }
  return ms < 1 ? '<' + number(1, unit) : number(ms, unit)
}

// unrecordedText says in words why Beacon stopped reading a forward's database protocol.
export function unrecordedText(t: Translate, why: string): string {
  return ({
    encrypted: t('the connection is encrypted (TLS)'), compressed: t('the connection is compressed'),
    unknown_protocol: t('the bytes were not the protocol expected'), too_large: t('a message was over 1 MiB'),
    dropped: t('Beacon fell behind the connection'),
  } as Record<string, string>)[why] ?? why
}

// ruleTitle is how the console names an access rule: a subject's own machine access and the rule for
// everyone that Beacon made are named in the reader's language; others by the name given them.
export function ruleTitle(t: Translate, r: AccessRule): string {
  const s = r.subjects[0]
  if (r.direct && s) return t('{subject}: own machine access', { subject: s.name ?? '' })
  if (r.id === 'everyone-machines' && r.name === 'Everyone: all machines') return t('Everyone: all machines')
  return r.name
}

// ruleName names the access rule id as ruleTitle does, from the rule r when it is at hand; else from the
// id, which says whose own machine access a subject's is (direct:agent:NAME).
export function ruleName(t: Translate, id: string, r?: AccessRule): string {
  if (r) return ruleTitle(t, r)
  const own = /^direct:(?:user|agent|token):(.+)$/.exec(id)
  return own ? t('{subject}: own machine access', { subject: own[1] }) : id
}
