// Command records and file transfers across sessions, as JumpServer's: who did what, where, when, with what result.
// A list is searched and filtered on the server, a page at a time, and exported as CSV as it is filtered; what narrows
// it stands over it and is in the address. A row unfolds (?record=SEQ unfolds one): under it is the whole command
// with its output, or what a file became, and then only what the row does not say. A command's replay is a press on
// its row away: it opens the session's page over the list, at the command's moment of the film, and going back finds
// the list as it was. The page of a machine or a database shows its own commands (CommandTable).
import { Fragment } from 'react'
import type { ReactNode } from 'react'
import { Icon } from '../../icons'
import { errorText, say } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { useI18n } from '../../lib/i18n'
import type { I18n } from '../../lib/i18n'
import { href, Link, navigate, useQueryParam } from '../../lib/router'
import { viaText } from '../../lib/words'
import {
  Choose, ClearFilters, DataTable, ExportCSV, FilterBy, Moment, NoRecords, Only, openRow, PAGE, PageHeader, Pager, SearchRecords, setFilter, TimeRange, useAsked, useFilters, usePaged, useTimeRange, Who,
} from '../../ui'
import type { Column } from '../../ui'
import { CommandOutput } from './command-output'
import { FileDiff } from './file-diff'
import { RunFilter, TargetFilter, useTargets, WhoFilter } from './filters'
import { Target, useEngines } from './marks'
import { SessionPage } from './sessions'
import { enc } from './types'
import type { CommandRecord, TransferRecord } from './types'

// ---- the way to a session

// sessionAt is a session's page over the page it is opened from (from: its path), or over the list of sessions.
export const sessionAt = (from: string, id: string) => href(from + '/sessions/' + enc(id))

// Opens is a link that opens an object's page over the one it is on, which it goes back to.
export function Opens({ to, className, label, children }: { to: string; className?: string; label?: string; children: ReactNode }) {
  return (
    <Link href={to} className={className} aria-label={label} onClick={e => {
      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return // a tab of its own
      e.preventDefault()
      openRow('open', () => navigate(to))
    }}>{children}</Link>
  )
}

const isOpen = (c: CommandRecord) => !!c.running || c.session_state === 'live'

// Replay is the way from a command to its film, at its moment, or, while its session is open, to the terminal as it
// happens. A record without either has no button.
function Replay({ c, from }: { c: CommandRecord; from: string }) {
  const { t } = useI18n()
  const to = sessionAt(from, c.session)
  if (c.recording_available && !isOpen(c)) return <Opens to={to + '?tab=replay#t=' + c.offset} className="button btn-sm stays" label={t('Replay of {command}', { command: c.command })}><Icon name="play" size="xs" /><span>{t('Replay')}</span></Opens>
  if (isOpen(c) && c.kind !== 'sql') return <Opens to={to} className="button btn-sm stays"><Icon name="eye" size="xs" /><span>{t('Watch')}</span></Opens>
  return null
}

// SessionFact is a record's session among its facts: the way to it, or that it is no longer there.
function SessionFact({ id, state, from }: { id: string; state?: CommandRecord['session_state']; from: string }) {
  const { t } = useI18n()
  return <div><dt>{t('Session')}</dt><dd>{state === 'gone' ? t('Deleted') : <Opens to={sessionAt(from, id)} className="mono-text">{id}</Opens>}</dd></div>
}

// ---- commands

const commandFilters = ['range', 'from', 'to', 'person', 'actor', 'machine', 'account', 'kind', 'result', 'run', 'alert']

// useCommandQuery is what the list asks for. What jobs ran is in their run history and what Beacon ran for a page of
// its own is no one's command: both are left out unless the kind is asked for by name. Of one agent run, or of an
// alert's, the list has what their jobs ran too.
function useCommandQuery(machine?: string) {
  const asked = useAsked('q', 'person', 'actor', 'machine', 'account', 'kind', 'result', 'run', 'alert')
  return { ...asked, ...(machine && { machine }), ...useTimeRange(), exclude: asked.kind ? '' : asked.run || asked.alert ? 'beacon' : 'job,beacon' }
}

export function CommandRecordsPage({ session }: { session?: string }) {
  const { t } = useI18n()
  return (
    <div className="page-stack">
      <PageHeader title={t('Command records')} actions={<ExportCSV path="/commands" query={useCommandQuery()} />} />
      <CommandTable />
      {session && <SessionPage key={session} id={session} onClose={() => navigate(href('/commands'))} />}
    </div>
  )
}

// firstLine is a command's first line, with a sign that more follow.
function firstLine(s: string): string {
  const [first, ...more] = s.trim().split('\n')
  return more.length ? first + ' …' : first
}

// CommandTable is the list of commands: every machine's, or one's (of) on its page, whose path is from.
export function CommandTable({ machine: of, from = '/commands' }: { machine?: string; from?: string }) {
  const { t } = useI18n()
  const query = useCommandQuery(of)
  const { kind, account } = query
  const open = useQueryParam('record')
  const list = usePaged<{ commands: CommandRecord[]; running?: CommandRecord[] }>('/commands', query)
  const rows = list.data && [...(list.data.running ?? []), ...list.data.commands]
  const engines = useEngines(rows)
  const { targets, accounts } = useTargets()
  const { count, narrowed, clear } = useFilters(of ? commandFilters.filter(f => f !== 'machine') : commandFilters)
  const names = accounts.get(query.machine) ?? [...new Set([...accounts.values()].flat())]
  const kinds: [string, string][] = [['shell', t('Terminal')], ['exec', t('One command')], ['sql', 'SQL'], ['kube_exec', 'Pod'], ['job', t('Jobs')]]
  const columns: Column<CommandRecord>[] = [
    {
      key: 'command', header: t('Command'), primary: true, className: 'record-cell',
      render: c => <span className="record-text"><code title={c.command}>{firstLine(c.command)}</code>{c.within && <span className="record-within" title={t('Entered in {command}', { command: c.within })}>{c.within}</span>}</span>,
    },
    { key: 'actor', header: t('Done by'), render: c => <Who name={c.actor} kind={c.agent ? 'agent' : 'person'} /> },
    ...(of ? [] : [{ key: 'machine', header: t('Machine'), render: c => <Target machine={c.machine} engines={engines} /> } as Column<CommandRecord>]),
    { key: 'account', header: t('Account'), value: c => c.account },
    {
      key: 'exit', header: t('Exit'), align: 'end', render: c => c.running ? <span className="pill-status success now">{t('Running')}</span>
        : c.exit !== undefined ? <span className={'exit ' + (c.exit === 0 ? 'ok' : 'bad')}>{c.exit}</span>
          : c.error ? <span className="exit bad">{t('Failed')}</span> : '',
    },
    { key: 'time', header: t('Time'), render: c => <Moment at={c.time} /> },
    { key: 'replay', header: t('Replay'), align: 'end', keep: true, render: c => <Replay c={c} from={from} /> },
  ]
  return (
    <DataTable label={t('Command records')} rows={rows} loading={list.loading} error={list.error && errorText(list.error)} columns={columns.map(c => ({ ...c, sortable: false }))}
      rowKey={c => c.running ? c.session + '@' + c.offset : String(c.seq)} pageSize={0} search={<SearchRecords label={t('Search commands')} />} filterRow={count}
      filters={<>
        <TimeRange />
        <WhoFilter />
        {!of && <TargetFilter targets={targets} />}
        <Choose label={t('Account')} value={account} choices={[{ options: [...names].sort().map(a => [a, a]) }]} onChange={v => setFilter({ account: v })} />
        {!of?.startsWith('database:') && <Choose label={t('Kind')} value={kind} choices={[{ options: kinds }]} onChange={v => setFilter({ kind: v })} />}
        <Only on={query.result === 'failed'} onChange={on => setFilter({ result: on ? 'failed' : null })}>{t('Failed only')}</Only>
        <RunFilter />
        <ClearFilters count={count} onClear={clear} />
      </>}
      expand={c => <CommandDetail c={c} from={from} />} unfolded={open || undefined}
      footer={(list.total > PAGE || list.page > 1) && <Pager page={list.page} total={list.total} />}
      empty={<NoRecords icon="terminal" what={t('No commands in this time')} narrowed={narrowed} onClear={clear} />} />
  )
}

// tookText is how long a command took: most are over within a second.
function tookText(ms: number, format: I18n['format']): string {
  return ms < 1000 ? format.number(ms) + ' ms' : format.duration(ms)
}

function kindText(t: I18n['t'], kind: string): string {
  return ({ shell: t('Terminal'), exec: t('One command'), job: t('Jobs'), sql: 'SQL', kube_exec: 'Pod', beacon: 'Beacon' } as Record<string, string>)[kind] ?? kind
}

// UsedItems are the vault's items a command was given, each open to whoever sees it; of one in somebody's own vault,
// nobody else reads the name.
function UsedItems({ secrets }: { secrets: NonNullable<CommandRecord['secrets']> }) {
  const { t } = useI18n()
  const items = [...new Map(secrets.map(s => [s.item, s.name])).entries()]
  return items.map(([id, name], i) => (
    <Fragment key={id}>{i > 0 && ', '}{name ? <Link href={href('/vault/items/' + encodeURIComponent(id))}>{name}</Link> : t('a personal item')}</Fragment>
  ))
}

// CommandDetail is a command as it was on the screen, whole, with its output as Beacon has it (the transcript, or the
// recording between it and the next command), and then what its row does not say: its kind and how it was sent, how long
// it took, on a database as whom and how many rows, and its session. On the session's own page (without from) only
// what that page does not say.
export function CommandDetail({ c, from }: { c: CommandRecord; from?: string }) {
  const { t, format } = useI18n()
  const gone = c.session_state === 'gone'
  const facts = ([
    from && [t('Kind'), kindText(t, c.kind)],
    from && [t('Through'), viaText(t, c.via)],
    c.duration_ms !== undefined && [t('Duration'), tookText(c.duration_ms, format)],
    !!c.database && [t('Database'), t('{database} as {user}', { database: c.database, user: c.database_user ?? '' })],
    c.rows !== undefined && [t('Rows'), format.number(c.rows)],
    !!c.prepared && [t('Parameters'), t('Not recorded')],
    !!c.secrets?.length && [t('Vault items'), <UsedItems secrets={c.secrets} />],
    from && !!c.run && [t('Agent run'), <FilterBy name="run" value={c.run} code />],
    from && !!c.reason && [t('Reason'), <span className="pre-wrap">{c.reason}</span>],
    from && !gone && !isOpen(c) && c.recording_available === false && [t('Replay'), t('Not recorded')],
  ] as ([string, ReactNode] | false | '' | undefined)[]).filter(x => !!x)
  return (
    <>
      <CommandOutput seq={gone || c.running ? undefined : c.seq} command={from && c.command} none={gone ? t('No output kept') : undefined} />
      {c.error && <p className="operation-error">{say(c.error)}</p>}
      {(facts.length > 0 || from) && <dl className="facts-line">
        {facts.map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
        {from && <SessionFact id={c.session} state={c.session_state} from={from} />}
      </dl>}
    </>
  )
}

// ---- file transfers

const transferFilters = ['range', 'from', 'to', 'person', 'actor', 'machine', 'operation', 'result', 'run', 'alert']
const operations = ['upload', 'download', 'rename', 'remove', 'mkdir', 'rmdir', 'chmod', 'attributes', 'symlink', 'hardlink', 'copy']

// setsAttributes says whether x is a line of its own for what was set on a file. What a client set on a file it uploaded
// is in the upload, whose opened row has it.
const setsAttributes = (x: TransferRecord) => x.operation === 'chmod' || x.operation === 'attributes'

// PathText is a file's path, cut in its directories where there is no room for it: its name says which file it was.
function PathText({ x }: { x: TransferRecord }) {
  const at = x.path.replace(/\/$/, '').lastIndexOf('/') + 1
  const set = setsAttributes(x) && [x.mode, x.owner, x.new_size !== undefined && bytesText(x.new_size)].filter(Boolean).join(', ')
  const after = [x.to, set].filter(Boolean).map(v => ' → ' + v).join('')
  return <span className="record-text record-path" title={x.path + after}><code>{x.path.slice(0, at)}</code><code>{x.path.slice(at) + after}</code></span>
}

// transferColumns are the columns of file transfers; a session's own leave out who and where, which are its page's.
function transferColumns(t: I18n['t'], format: I18n['format'], own?: boolean): Column<TransferRecord>[] {
  const { resultText, operationText } = transferWords(t)
  return [
    { key: 'path', header: t('Path'), primary: true, className: 'record-cell', render: x => <PathText x={x} /> },
    { key: 'operation', header: t('Operation'), render: x => <span className="nowrap">{operationText[x.operation] ?? x.operation}</span> },
    ...(own ? [] : [
      { key: 'actor', header: t('Done by'), render: x => <Who name={x.actor} /> },
      { key: 'machine', header: t('Machine'), render: x => <Target machine={x.machine} /> },
      { key: 'account', header: t('Account'), value: x => x.account },
    ] as Column<TransferRecord>[]),
    { key: 'size', header: t('Size'), align: 'end', render: x => <span className="nowrap">{x.operation === 'upload' || x.operation === 'download' ? bytesText(x.size) : ''}</span> },
    { key: 'result', header: t('Result'), render: x => <span className={'pill-status ' + transferTone[x.result]} title={x.error && say(x.error)}>{resultText[x.result]}</span> },
    { key: 'time', header: t('Time'), render: x => <Moment at={x.time} /> },
  ]
}

// TransferTable is the files one session moved, on its page.
export function TransferTable({ rows }: { rows: TransferRecord[] }) {
  const { t, format } = useI18n()
  return (
    <DataTable label={t('File transfers')} rows={rows} columns={transferColumns(t, format, true)} rowKey={x => String(x.seq)} search={rows.length > 5} searchPlaceholder={t('Search paths')}
      expand={x => <TransferDetail x={x} />} />
  )
}

export function TransfersPage({ session }: { session?: string }) {
  const { t, format } = useI18n()
  const asked = useAsked('q', 'person', 'actor', 'machine', 'operation', 'result', 'run', 'alert')
  const query = { ...asked, ...useTimeRange() }
  const open = useQueryParam('record')
  const list = usePaged<{ transfers: TransferRecord[] }>('/file-transfers', query)
  const { targets } = useTargets()
  const { count, narrowed, clear } = useFilters(transferFilters)
  const { resultText, operationText } = transferWords(t)
  return (
    <div className="page-stack">
      <PageHeader title={t('File transfers')} actions={<ExportCSV path="/file-transfers" query={query} />} />
      <DataTable label={t('File transfers')} rows={list.data?.transfers} loading={list.loading} error={list.error && errorText(list.error)} columns={transferColumns(t, format).map(c => ({ ...c, sortable: false }))}
        rowKey={x => String(x.seq)} pageSize={0} search={<SearchRecords label={t('Search paths')} />} filterRow={count}
        filters={<>
          <TimeRange />
          <WhoFilter />
          <TargetFilter targets={targets} />
          <Choose label={t('Operation')} value={asked.operation} choices={[{ options: operations.map(o => [o, operationText[o]]) }]} onChange={v => setFilter({ operation: v })} />
          <Choose label={t('Result')} value={asked.result} choices={[{ options: Object.entries(resultText) }]} onChange={v => setFilter({ result: v })} />
          <RunFilter />
          <ClearFilters count={count} onClear={clear} />
        </>}
        expand={x => <TransferDetail x={x} from="/file-transfers" />} unfolded={open || undefined}
        footer={(list.total > PAGE || list.page > 1) && <Pager page={list.page} total={list.total} />}
        empty={<NoRecords icon="folder" what={t('No transfers in this time')} narrowed={narrowed} onClear={clear} />} />
      {session && <SessionPage key={session} id={session} onClose={() => navigate(href('/file-transfers'))} />}
    </div>
  )
}

const transferTone: Record<string, string> = { ok: 'success', failed: 'danger', denied: 'warning' }

export function transferWords(t: (s: string) => string) {
  return {
    resultText: { ok: t('Done'), failed: t('Failed'), denied: t('Denied') } as Record<string, string>,
    operationText: {
      upload: t('Upload'), download: t('Download'), remove: t('Delete'), rename: t('Rename'), mkdir: t('New directory'), rmdir: t('Remove directory'),
      chmod: t('Permissions'), attributes: t('Attributes'), symlink: t('Symbolic link'), hardlink: t('Hard link'), copy: t('Copy'),
    } as Record<string, string>,
    protocolText: { sftp: 'SFTP', scp: 'scp', rsync: 'rsync', tool: t('File tool'), kube_exec: t('Exec in a pod') } as Record<string, string>,
  }
}

// TransferDetail is what a file transfer's row does not say: for a file written what it became (its diff), or why Beacon
// keeps its hashes alone, why it failed, how it went and its session.
function TransferDetail({ x, from }: { x: TransferRecord; from?: string }) {
  const { t } = useI18n()
  const omitted: Record<string, string> = {
    secret: t('Its name suggests secrets: only hashes are kept.'),
    binary: t('Not text: no diff kept.'),
    too_large: t('Over 256 KiB: no diff kept.'),
    unknown: t('Its content is not fully known: no diff kept.'),
  }
  return (
    <>
      {x.diff && <FileDiff seq={x.seq} />}
      {x.error && <p className="operation-error">{say(x.error)}</p>}
      <dl className="facts-line">
        {x.new_file && <div><dd>{t('A new file')}</dd></div>}
        {x.mode && !setsAttributes(x) && <div><dt>{t('Permissions')}</dt><dd>{x.mode}</dd></div>}
        {x.owner && !setsAttributes(x) && <div><dt>{t('Owner')}</dt><dd>{x.owner}</dd></div>}
        {x.modified && <div><dt>{t('Modified')}</dt><dd><Moment at={x.modified} /></dd></div>}
        {!x.diff && x.sha256_before && <div><dt>{t('SHA-256 before')}</dt><dd className="mono-text" title={x.sha256_before}>{x.sha256_before.slice(0, 16)}…</dd></div>}
        {!x.diff && x.sha256_after && <div><dt>{x.sha256_before ? t('after') : 'SHA-256'}</dt><dd className="mono-text" title={x.sha256_after}>{x.sha256_after.slice(0, 16)}…</dd></div>}
        {!x.diff && x.diff_omitted && <div><dd className="muted-text">{omitted[x.diff_omitted] ?? x.diff_omitted}</dd></div>}
        <div><dt>{t('Through')}</dt><dd>{transferWords(t).protocolText[x.protocol] ?? x.protocol}</dd></div>
        {from && x.run && <div><dt>{t('Agent run')}</dt><dd><FilterBy name="run" value={x.run} code /></dd></div>}
        {from && <SessionFact id={x.session} state={x.session_state} from={from} />}
      </dl>
    </>
  )
}
