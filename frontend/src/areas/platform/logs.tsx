// The operation log (GET /audit) and the sign-in log (GET /sign-ins): records, which unfold under their row, narrowed
// as every list of records is, by what stands over the list and is in the address. The server answers a page at a
// time, for the list and for its CSV alike. A row says what was done, by whom, to what and when; the ids of the entry
// are unfolded under it. An address of one entry (/audit/:seq, /sign-ins/:seq) opens the list at that entry, unfolded:
// on its day when the time shown leaves it out, and even where the list leaves it out.
import { useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { api, errorText, say } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { jobReason } from '../../lib/healing'
import { msg, useI18n } from '../../lib/i18n'
import { Link, setQuery, useQueryParam } from '../../lib/router'
import { roleName, useCan, useMe } from '../../lib/session'
import { scopeText, viaText } from '../../lib/words'
import {
  Choose, ClearFilters, DataTable, ExportCSV, Mark, Moment, NoRecords, Only, PAGE, PageHeader, Pager, SearchRecords, setFilter, TimeRange, toast, useAsked, useFilters, usePaged, useTimeRange, Who,
} from '../../ui'
import type { Choices, Column } from '../../ui'
import { WhoFilter } from '../access/filters'
import { device, useMethodName } from './account'
import { partText } from './changes'
import { entryWords } from './entries'
import type { AuditEntry } from './entries'
import { auditActions, auditText, timelineOf } from './timeline'

type Entry = { seq: number; time: string }
type Query = Record<string, string>

// find reads the entry seq of a log, which the API has no address for: an entry's number falls as its place in
// the log grows, so it is looked for as in a book, by halves, the first guess being its distance from the newest.
async function find<T extends Entry>(path: string, key: string, seq: number): Promise<T | undefined> {
  const read = async (offset: number, limit: number) => {
    const out = await api.get<Record<string, unknown>>(path, { query: { offset, limit } })
    return { rows: (out[key] as T[]) ?? [], total: Number(out.total ?? 0) }
  }
  const newest = await read(0, 1)
  if (!newest.rows.length || seq > newest.rows[0].seq) return undefined
  let low = 0, high = newest.total
  let at = Math.max(0, Math.min(newest.rows[0].seq - seq, high - 1) - 10)
  while (low < high) {
    const { rows } = await read(at, 50)
    const found = rows.find(e => e.seq === seq)
    if (found || !rows.length) return found
    if (rows[0].seq < seq) high = at
    else if (rows[rows.length - 1].seq > seq) low = at + rows.length
    else return undefined
    at = Math.max(low, Math.floor((low + high) / 2) - 25)
  }
  return undefined
}

// useLog reads a page of a log as query filters it, and puts the entry asked for in its place on the page that
// would hold it.
function useLog<T extends Entry>(path: string, key: string, query: Query, asked?: string) {
  const { t } = useI18n()
  const [found, setFound] = useState<{ entry: T; page: number; query: string } | null>(null)
  const list = usePaged<Record<string, unknown>>(path, query, 30_000)
  useEffect(() => {
    if (!asked) return
    let gone = false
    void (async () => {
      const entry = await find<T>(path, key, Number(asked))
      if (gone) return
      if (!entry) return toast(t('No such entry'), 'danger')
      const day = new Date(entry.time).setHours(0, 0, 0, 0), before = query.from && entry.time < query.from
      const on = before ? { ...query, from: new Date(day).toISOString(), to: new Date(new Date(day).setHours(24)).toISOString() } : query
      const newer = await api.get<{ total?: number }>(path, { query: { ...on, from: entry.time, limit: 1 } })
      if (gone) return
      const page = Math.floor(Math.max(0, (newer.total ?? 1) - 1) / PAGE) + 1
      setFound({ entry, page, query: JSON.stringify(on) })
      setQuery({ page: page > 1 ? String(page) : null, ...(before && { range: null, from: on.from, to: on.to }) })
    })().catch(err => { if (!gone) toast(errorText(err), 'danger') })
    return () => { gone = true }
  }, [asked]) // eslint-disable-line react-hooks/exhaustive-deps
  const read = list.data?.[key] as T[] | undefined
  const add = found && found.page === list.page && found.query === JSON.stringify(query) ? found.entry : null
  const rows = useMemo(() => {
    if (!read || !add || read.some(e => e.seq === add.seq)) return read
    return [...read, add].sort((a, b) => b.seq - a.seq)
  }, [read, add])
  const shown = !!add && !!rows
  const cut = list.data?.truncated === true, paged = list.total > PAGE || list.page > 1
  useEffect(() => { if (shown) document.querySelector(`tr[data-row="${asked}"]`)?.scrollIntoView({ block: 'center' }) }, [shown, asked])
  return {
    rows, loading: list.loading, error: list.error && errorText(list.error), rowKey: (e: T) => String(e.seq), unfolded: add ? String(add.seq) : undefined, pageSize: 0,
    footer: (cut || paged) && <>{cut && <span>{t('Older entries were not searched. Choose a shorter time.')}</span>}{paged && <Pager page={list.page} total={list.total} />}</>,
  }
}

// FilterBy is a value of an unfolded entry, in its words, that filters the list by it; pressed again, it stops.
function FilterBy({ name, value, code }: { name: string; value: string; code?: boolean }) {
  const { t } = useI18n()
  const on = useQueryParam(name) === value
  return (
    <button type="button" className="link-button" aria-pressed={on} title={on ? t('Clear filter') : t('Filter by {what}', { what: value })} onClick={() => setFilter({ [name]: on ? null : value })}>
      {code ? <code>{value}</code> : value}
    </button>
  )
}

function Fact({ name, children }: { name: string; children: ReactNode }) {
  return <div><dt>{name}</dt><dd>{children}</dd></div>
}

// ---- the operation log

// What is read elsewhere is not repeated here: sign-ins in the sign-in log, sessions on the bastion's pages, and
// the requests to a cluster on the cluster's page. Whoever asks for one of these actions still gets it.
const sessionActions = ['ssh_exec', 'ssh_shell', 'ssh_file', 'ssh_sftp', 'ssh_subsystem', 'ssh_forward', 'telnet_shell', 'telnet_exec', 'kube_exec', 'kube_attach', 'kube_port_forward', 'database_session']
const left = new Set(['console_sign_in', 'extension_connect', 'connection_token_use', 'kube_request', 'kube_stream', ...sessionActions.flatMap(a => [a, a + '_refused'])])
const elsewhere = [...left, 'console_sign_out'].join(',') // a sign-out is the end of a sign-in: listed when asked for

// The parts of the console an action belongs to, each with its mark; what is left is about people.
const parts: [RegExp, string, string][] = [
  [/^vault\./, 'lock', msg('Vault')], [/^(wake_agent|agent_hook_test|healing_)/, 'wand', msg('Self-healing')], [/^(agent_|oauth_|report_agent_run)/, 'bot', msg('Agents')], [/^(create_token|revoke_token|token_|enroll|push_token)/, 'key-round', msg('Tokens')],
  [/^(cluster_|kube_)/, 'container', msg('Clusters')], [/^database_/, 'database', msg('Databases')], [/^job_/, 'timer', msg('Jobs')], [/^access_rule_|^command_rules/, 'shield-check', msg('Access rules')],
  [/^(machine_|ssh_|telnet_|account_template|connection_token)/, 'server', msg('Machines')],
  [/^(ack|takeover|note|silence|expire_silence|add_note|raise_alert|end_alert|probe_now|notify_people|pushover|maintenance|end_maintenance|channel_|mail_|drill|monitor_)/, 'bell', msg('Alerts')],
  [/^(settings|config_|migrate|timeline_export|create_page_link|revoke_page_links)/, 'settings', msg('Settings')], [/^/, 'user', msg('People')],
]
const partOf = (action: string) => parts.find(([re]) => re.test(action))!

// useEntryWords says what an entry was done to and its detail, in the reader's words.
export function useEntryWords(): (e: AuditEntry) => { name: string; detail: string } {
  const { t, format } = useI18n()
  return e => entryWords(e, {
    t, duration: format.duration, bytes: bytesText, fault: say, why: r => jobReason(t, r, r), scope: s => scopeText(t, s), part: k => partText(t, k),
    role: r => ({ readonly: t('Read only'), custom: t('Custom') } as Record<string, string>)[r] ?? roleName(t, r),
    time: x => (/^[\d-]{10}$/.test(x) ? format.date(x + 'T00:00') : format.moment(x)),
  })
}

export function AuditPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const asked = useAsked('q', 'person', 'actor', 'action', 'target')
  const query = { ...asked, ...useTimeRange(), exclude: asked.action ? '' : elsewhere }
  const log = useLog<AuditEntry>('/audit', 'entries', query, selected)
  const { count, narrowed, clear } = useFilters(['range', 'from', 'to', 'person', 'actor', 'action', 'target'])
  const actions = useMemo((): Choices => parts.map(p => ({
    label: t(p[2]), options: auditActions.filter(a => partOf(a) === p && !left.has(a)).map((a): [string, string] => [a, auditText(t, a)]).sort((a, b) => a[1].localeCompare(b[1])),
  })), [t])
  const words = useEntryWords()
  const object = (e: AuditEntry) => { const { name } = words(e); return name === e.actor ? '' : name } // what someone did to their own account
  const chosen = (log.rows?.[0] && words(log.rows[0]).name) || asked.target // the object the list is narrowed to, by name
  const columns: Column<AuditEntry>[] = [
    { key: 'action', header: t('Action'), primary: true, render: e => <span className="log-action"><Mark icon={partOf(e.action)[1]} size="sm" /><span>{auditText(t, e.action) || <code>{e.action}</code>}</span></span> },
    { key: 'actor', header: t('Done by'), render: e => <Who name={e.actor} /> },
    { key: 'target', header: t('Object'), render: e => <span className="cell-clip log-clip" title={object(e)}>{object(e)}</span> },
    { key: 'detail', header: t('Detail'), className: 'cell-line', phone: false, render: e => <span title={words(e).detail}>{words(e).detail}</span> },
    { key: 'time', header: t('Time'), keep: true, render: e => <Moment at={e.time} /> },
  ]
  return (
    <div className="page-stack">
      <PageHeader title={t('Audit log')} actions={<ExportCSV path="/audit" query={query} />} />
      <DataTable {...log} label={t('Audit log')} columns={columns.map(c => ({ ...c, sortable: false }))} search={<SearchRecords label={t('Search the log')} />} filterRow={count}
        filters={<>
          <TimeRange />
          <WhoFilter />
          <Choose label={t('Action')} value={asked.action} choices={actions} onChange={v => setFilter({ action: v })} />
          {asked.target && <Only on onChange={() => setFilter({ target: null })}>{chosen.length > 40 ? chosen.slice(0, 40) + '…' : chosen}</Only>}
          <ClearFilters count={count} onClear={clear} />
        </>}
        expand={e => (
          <>
            <dl className="facts-line">
              <Fact name={t('Through')}>{viaText(t, e.via)}</Fact>
              <Fact name={t('Action')}><code>{e.action}</code></Fact>
              {e.target && <Fact name={t('Object')}><FilterBy name="target" value={e.target} code /></Fact>}
              {e.run && <Fact name={t('Agent run')}><Link href={timelineOf({ run: e.run, from: new Date(Date.parse(e.time) - 3600_000).toISOString() })}>{e.run}</Link></Fact>}
            </dl>
            {e.reason && <dl className="facts-line"><Fact name={t('Reason')}><span className="pre-wrap">{e.reason}</span></Fact></dl>}
            {words(e).detail && <dl className="facts-line"><Fact name={t('Detail')}><span className="pre-wrap">{words(e).detail}</span></Fact></dl>}
            {e.detail && e.detail !== words(e).detail && <pre className="mono-block">{e.detail}</pre>}
          </>
        )}
        empty={<NoRecords icon="file-text" what={t('No entries in this time')} narrowed={narrowed} onClear={clear} />}
      />
    </div>
  )
}

// ---- the sign-in log

type SignIn = Entry & { username: string; agent?: string; kind: string; method: string; result: string; address?: string; user_agent?: string; detail?: string }

function useResultName(): (r: string) => { label: string; tone: string } {
  const { t } = useI18n()
  return r => ({
    success: { label: t('Succeeded'), tone: 'success' },
    wrong_password: { label: t('Wrong password'), tone: 'danger' },
    wrong_code: { label: t('Wrong code'), tone: 'danger' },
    wrong_key: { label: t('Key not accepted'), tone: 'danger' },
    locked: { label: t('Locked out'), tone: 'warning' },
    disabled: { label: t('Account disabled'), tone: 'warning' },
    refused: { label: t('Refused'), tone: 'danger' },
  } as Record<string, { label: string; tone: string }>)[r] ?? { label: r, tone: 'neutral' }
}

const results = ['success', 'wrong_password', 'wrong_code', 'wrong_key', 'locked', 'disabled', 'refused']

function useSignInKinds(): Record<string, string> {
  const { t } = useI18n()
  return { console: t('Console'), oauth: t('MCP client'), ssh: t('SSH'), extension: t('Browser extension') }
}

// useSignInQuery is what a list of sign-ins asks for: everyone's, or one person's (of), whose few are shown whole.
function useSignInQuery(of?: string) {
  const asked = useAsked('username', 'kind', 'result')
  return { ...asked, ...(of && { username: of }), ...useTimeRange(of ? '' : '7d') }
}

export function SignInsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  return (
    <div className="page-stack">
      <PageHeader title={t('Sign-ins')} actions={<ExportCSV path="/sign-ins" query={useSignInQuery()} />} />
      <SignInTable selected={selected} />
    </div>
  )
}

// SignInTable is the list of sign-ins: everyone's, for whoever looks after the accounts, or one person's (of), on that
// person's page. Another person reads their own.
export function SignInTable({ username: of, selected }: { username?: string; selected?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const who = useCan('accounts:write|audit:read') && me.kind !== 'agent' && !of
  const query = useSignInQuery(of)
  const log = useLog<SignIn>('/sign-ins', 'sign_ins', query, selected)
  const { count, narrowed, clear } = useFilters(['range', 'from', 'to', 'kind', 'result', ...(who ? ['username'] : [])])
  const methodName = useMethodName()
  const resultName = useResultName()
  const kinds = useSignInKinds()
  const columns: Column<SignIn>[] = [
    ...(who ? [{ key: 'username', header: t('Done by'), primary: true, render: s => <Who name={s.username + (s.agent ? ' / ' + s.agent : '')} /> } as Column<SignIn>] : []),
    { key: 'kind', header: t('To'), primary: !who, value: s => kinds[s.kind] ?? s.kind, render: s => <span className="nowrap">{kinds[s.kind] ?? s.kind}</span> },
    { key: 'method', header: t('Sign-in method'), value: s => methodName(s.method), render: s => <span className="nowrap">{methodName(s.method)}</span>, phone: false },
    { key: 'address', header: t('Source address'), render: s => s.address && <span className="mono-text nowrap">{s.address}</span> },
    { key: 'device', header: t('Device'), className: 'cell-line', value: s => s.user_agent ? device(s.user_agent) : '', phone: false },
    { key: 'result', header: t('Result'), keep: true, render: s => { const r = resultName(s.result); return <span className={'pill-status ' + r.tone}>{r.label}</span> } },
    { key: 'time', header: t('Time'), render: s => <Moment at={s.time} /> },
  ]
  return (
    <DataTable {...log} label={t('Sign-ins')} columns={columns.map(c => ({ ...c, sortable: false }))} search={false} filterRow={count}
      filters={<>
        <TimeRange standard={of ? '' : '7d'} />
        {who && <WhoFilter username />}
        <Choose label={t('To')} value={query.kind} choices={[{ options: Object.entries(kinds) }]} onChange={v => setFilter({ kind: v })} />
        <Choose label={t('Result')} value={query.result} choices={[{ options: results.map(r => [r, resultName(r).label]) }]} onChange={v => setFilter({ result: v })} />
        <ClearFilters count={count} onClear={clear} />
      </>}
      expand={s => (
        <dl className="facts-line">
          {who && <Fact name={t('Username')}><FilterBy name="username" value={s.username} /></Fact>}
          {s.detail && <Fact name={t('Detail')}>{s.detail}</Fact>}
          <Fact name={t('Browser')}><span className="pre-wrap">{s.user_agent || '—'}</span></Fact>
        </dl>
      )}
      empty={<NoRecords icon="log-in" standard={of ? '' : '7d'} what={t('No sign-ins in this time')} narrowed={narrowed} onClear={clear} />}
    />
  )
}
