// Command records and file transfers across sessions: table pages searched and filtered on the server,
// a page at a time, and exported as CSV as filtered. A row opens a drawer (?record=SEQ): a command with
// its output and its session's replay from where it starts, a file transfer with what the file became
// (its diff, or why none is kept). And jobs: a command on several machines at once, with each machine's
// output.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, ExportCSV, Field, PageHeader, Tag, toast } from '../../ui'
import type { Column } from '../../ui'
import { CommandOutput, FileDiff } from '../platform/timeline'
import { enc } from './types'
import type { CommandRecord, Job, MachineGroup, MachineList, TransferRecord } from './types'

const PAGE = 100

function usePaged<T>(path: string, query: Record<string, string>) {
  const [offset, setOffset] = useState(0)
  const key = JSON.stringify(query)
  useEffect(() => setOffset(0), [key])
  const res = useResource<Record<string, unknown> & { total: number }>(path, { interval: 30_000, query: { ...query, limit: PAGE, offset } })
  return { res, offset, setOffset }
}

function Pager({ offset, total, setOffset }: { offset: number; total: number; setOffset: (n: number) => void }) {
  const { t } = useI18n()
  if (total <= PAGE) return null
  return (
    <div className="pager">
      <button type="button" className="button btn-sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}><Icon name="chevron-left" size="xs" /><span>{t('Newer')}</span></button>
      <span className="muted-text">{t('{from}–{to} of {total}', { from: offset + 1, to: Math.min(offset + PAGE, total), total })}</span>
      <button type="button" className="button btn-sm" disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}><span>{t('Older')}</span><Icon name="chevron-right" size="xs" /></button>
    </div>
  )
}

function Filters({ fields }: { fields: { key: string; label: string }[] }) {
  const { t } = useI18n()
  const url = new URL(location.href)
  return (
    <>
      {fields.map(f => (
        <input key={f.key} className="filter-input" type="search" defaultValue={url.searchParams.get(f.key) ?? ''} placeholder={f.label} aria-label={t('Filter by {what}', { what: f.label })}
          onKeyDown={e => { if (e.key === 'Enter') setQuery({ [f.key]: (e.target as HTMLInputElement).value }) }}
          onBlur={e => setQuery({ [f.key]: e.target.value })} />
      ))}
    </>
  )
}

export function CommandRecordsPage() {
  const { t, format } = useI18n()
  const q = useQueryParam('q')
  const machine = useQueryParam('machine')
  const person = useQueryParam('person')
  const kind = useQueryParam('kind')
  const open = useQueryParam('record')
  const { res, offset, setOffset } = usePaged('/commands', { q, machine, person, kind })
  const rows = res.data?.commands as CommandRecord[] | undefined
  const selected = rows?.find(c => String(c.seq) === open)
  const columns: Column<CommandRecord>[] = [
    { key: 'time', header: t('Time'), width: '170px', render: c => <time className="nowrap" dateTime={c.time}>{format.dateTime(c.time)}</time> },
    { key: 'actor', header: t('Who'), render: c => <span className="subject"><Icon name={c.agent ? 'bot' : 'user'} size="xs" />{c.actor}</span> },
    { key: 'machine', header: t('Machine'), render: c => <span><strong>{c.machine}</strong>{c.account && <small className="muted-text"> {c.account}</small>}</span> },
    {
      key: 'command', header: t('Command'), primary: true,
      render: c => c.kind === 'sql'
        ? <span className="sql-statement">
          <span className="tag-list"><Tag name="SQL" />{c.database && <small className="muted-text">{t('in {database} as {user}', { database: c.database, user: c.database_user ?? '' })}</small>}{c.prepared && <small className="muted-text" title={t('Prepared to run later; its parameters are not recorded.')}>{t('prepared')}</small>}</span>
          <code className="mono-text command-cell">{c.command}</code>
        </span>
        : <code className="mono-text command-cell">{c.command}</code>,
    },
    { key: 'exit', header: t('Exit'), width: '70px', render: c => (c.exit === undefined ? '–' : <span className={'exit ' + (c.exit === 0 ? 'ok' : 'bad')}>{c.exit}</span>) },
  ]
  const chip = (key: string, value: string, text: string, cur: string) => (
    <button type="button" className={'filter-chip' + (cur === value ? ' active' : '')} aria-pressed={cur === value} onClick={() => setQuery({ [key]: cur === value ? null : value })}>{text}</button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Command records')} subtitle={t('Every command run on a machine, and every SQL statement sent to a database through a forwarded port, across sessions: who, where, as which account, how it ended. A row shows its output.')}
        actions={<ExportCSV path="/commands" query={{ q, machine, person, kind }} />} />
      <form className="records-search" onSubmit={(e: FormEvent<HTMLFormElement>) => { e.preventDefault(); setQuery({ q: new FormData(e.currentTarget).get('q') as string }) }}>
        <input name="q" type="search" defaultValue={q} placeholder={t('Search commands')} aria-label={t('Search commands')} />
        <button type="submit" className="button btn-sm"><Icon name="search" size="xs" /><span>{t('Search')}</span></button>
      </form>
      <DataTable label={t('Command records')} rows={rows} loading={res.loading} error={res.error && errorText(res.error)} columns={columns} rowKey={c => String(c.seq)}
        search={false} pageSize={0}
        filters={<>
          {chip('kind', 'sql', t('SQL statements'), kind)}
          <Filters fields={[{ key: 'machine', label: t('Machine') }, { key: 'person', label: t('Who') }]} />
        </>}
        onRowClick={c => setQuery({ record: String(c.seq) })} activeKey={open}
        empty={<EmptyState icon="terminal" title={t('No commands recorded')}>{t('Commands appear here as people and agents run them on machines.')}</EmptyState>} />
      <Pager offset={offset} total={res.data?.total ?? 0} setOffset={setOffset} />
      {selected && <CommandDrawer key={selected.seq} c={selected} onClose={() => setQuery({ record: null })} />}
    </div>
  )
}

function bytes(n: number): string {
  if (n < 1024) return n + ' B'
  if (n < 1 << 20) return (n / 1024).toFixed(1) + ' KiB'
  return (n / (1 << 20)).toFixed(1) + ' MiB'
}

export function TransfersPage() {
  const { t, format } = useI18n()
  const q = useQueryParam('q')
  const machine = useQueryParam('machine')
  const person = useQueryParam('person')
  const operation = useQueryParam('operation')
  const result = useQueryParam('result')
  const open = useQueryParam('record')
  const { res, offset, setOffset } = usePaged('/file-transfers', { q, machine, person, operation, result })
  const rows = res.data?.transfers as TransferRecord[] | undefined
  const selected = rows?.find(x => String(x.seq) === open)
  const { resultText, operationText, protocolText } = transferWords(t)
  const columns: Column<TransferRecord>[] = [
    { key: 'time', header: t('Time'), width: '170px', render: x => <time className="nowrap" dateTime={x.time}>{format.dateTime(x.time)}</time> },
    { key: 'actor', header: t('Who'), render: x => x.actor },
    { key: 'machine', header: t('Machine'), render: x => <span><strong>{x.machine}</strong>{x.account && <small className="muted-text"> {x.account}</small>}</span> },
    { key: 'operation', header: t('Operation'), width: '110px', render: x => <Tag name={operationText[x.operation] ?? x.operation} /> },
    { key: 'path', header: t('Path'), primary: true, render: x => <code className="mono-text">{x.path}{x.to ? ' → ' + x.to : ''}{x.mode ? ' → ' + x.mode : ''}</code> },
    { key: 'size', header: t('Size'), width: '90px', render: x => (x.operation === 'upload' || x.operation === 'download' ? bytes(x.size) : '') },
    { key: 'protocol', header: t('Through'), width: '90px', phone: false, render: x => protocolText[x.protocol] ?? x.protocol },
    { key: 'result', header: t('Result'), width: '100px', render: x => <span className={'pill-status ' + transferTone[x.result]} title={x.error}>{resultText[x.result]}</span> },
  ]
  const chip = (key: string, value: string, text: string, cur: string) => (
    <button type="button" className={'filter-chip' + (cur === value ? ' active' : '')} aria-pressed={cur === value} onClick={() => setQuery({ [key]: cur === value ? null : value })}>{text}</button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('File transfers')} subtitle={t('Files moved to and from machines: SFTP operation by operation, scp, rsync, the file manager and the file tools. A row shows what a file written became.')}
        actions={<ExportCSV path="/file-transfers" query={{ q, machine, person, operation, result }} />} />
      <form className="records-search" onSubmit={(e: FormEvent<HTMLFormElement>) => { e.preventDefault(); setQuery({ q: new FormData(e.currentTarget).get('q') as string }) }}>
        <input name="q" type="search" defaultValue={q} placeholder={t('Search paths')} aria-label={t('Search paths')} />
        <button type="submit" className="button btn-sm"><Icon name="search" size="xs" /><span>{t('Search')}</span></button>
      </form>
      <DataTable label={t('File transfers')} rows={rows} loading={res.loading} error={res.error && errorText(res.error)} columns={columns} rowKey={x => String(x.seq)}
        search={false} pageSize={0}
        filters={<>
          {chip('operation', 'upload', t('Uploads'), operation)}
          {chip('operation', 'download', t('Downloads'), operation)}
          {chip('result', 'denied', t('Denied'), result)}
          {chip('result', 'failed', t('Failed'), result)}
          <Filters fields={[{ key: 'machine', label: t('Machine') }, { key: 'person', label: t('Who') }]} />
        </>}
        onRowClick={x => setQuery({ record: String(x.seq) })} activeKey={open}
        empty={<EmptyState icon="folder" title={t('No file transfers')}>{t('Files moved to and from machines appear here.')}</EmptyState>} />
      <Pager offset={offset} total={res.data?.total ?? 0} setOffset={setOffset} />
      {selected && <TransferDrawer key={selected.seq} x={selected} onClose={() => setQuery({ record: null })} />}
    </div>
  )
}

// CommandDrawer is one command record: who ran it where, how it ended, its output as Beacon has it (the
// transcript, or the recording between it and the next command) and its session from where it starts. On the
// session's own page, onPlay plays its replay from the command instead.
export function CommandDrawer({ c, onClose, onPlay }: { c: CommandRecord; onClose: () => void; onPlay?: () => void }) {
  const { t, format } = useI18n()
  const sql = c.kind === 'sql'
  return (
    <Drawer open wide title={c.machine + (c.account ? ' · ' + c.account : '')} subtitle={c.actor + ' · ' + format.dateTime(c.time)} onClose={onClose}
      footer={onPlay ? !sql && <button type="button" className="button primary" onClick={onPlay}><Icon name="play" size="xs" /><span>{t('Play from here')}</span></button>
        : c.session && <a className="button primary" href={href('/sessions/' + enc(c.session)) + (sql ? '' : '#t=' + c.offset)}>
        <Icon name={sql ? 'history' : 'play'} size="xs" /><span>{sql ? t('Session') : t('Play from here')}</span>
      </a>}>
      <pre className="mono-block">{c.command}</pre>
      <dl className="facts facts-3">
        <div><dt>{t('Exit status')}</dt><dd>{c.exit ?? '–'}</dd></div>
        <div><dt>{t('Duration')}</dt><dd>{c.duration_ms !== undefined ? format.duration(c.duration_ms) : '–'}</dd></div>
        <div><dt>{t('Through')}</dt><dd>{c.via}</dd></div>
        {sql && c.database && <div><dt>{t('Database')}</dt><dd>{t('{database} as {user}', { database: c.database, user: c.database_user ?? '' })}</dd></div>}
        {c.rows !== undefined && <div><dt>{t('Rows')}</dt><dd>{c.rows}</dd></div>}
        {c.reply && <div><dt>{t('Reply')}</dt><dd>{c.reply}</dd></div>}
      </dl>
      {c.error && <p className="operation-error">{c.error}</p>}
      <section className="drawer-section">
        <header><h3>{t('Output')}</h3></header>
        <CommandOutput seq={c.seq} />
      </section>
    </Drawer>
  )
}

const transferTone: Record<string, string> = { ok: 'success', failed: 'danger', denied: 'warning' }

function transferWords(t: (s: string) => string) {
  return {
    resultText: { ok: t('Done'), failed: t('Failed'), denied: t('Denied') } as Record<string, string>,
    operationText: {
      upload: t('Upload'), download: t('Download'), remove: t('Delete'), rename: t('Rename'), mkdir: t('New directory'), rmdir: t('Remove directory'),
      chmod: t('Permissions'),
    } as Record<string, string>,
    protocolText: { sftp: 'SFTP', scp: 'scp', rsync: 'rsync', tool: t('File tool'), kube_exec: t('Exec in a pod') } as Record<string, string>,
  }
}

// TransferDrawer is one file transfer: what moved where and how it ended, and for a file written what it
// became (its diff), or why Beacon keeps its hashes alone.
function TransferDrawer({ x, onClose }: { x: TransferRecord; onClose: () => void }) {
  const { t, format } = useI18n()
  const { resultText, operationText, protocolText } = transferWords(t)
  const omitted: Record<string, string> = {
    secret: t('Its name says it holds secrets: Beacon keeps what it was and became as hashes alone.'),
    binary: t('It is not text: Beacon keeps no diff of it.'),
    too_large: t('It is over 256 KiB: Beacon keeps no diff of it.'),
    unknown: t('Beacon could not read what it was: it keeps no diff of it.'),
  }
  return (
    <Drawer open wide title={operationText[x.operation] ?? x.operation} subtitle={x.actor + ' · ' + format.dateTime(x.time)} onClose={onClose}
      footer={x.session && <a className="button" href={href('/sessions/' + enc(x.session))}><Icon name="history" size="xs" /><span>{t('Session')}</span></a>}>
      <pre className="mono-block">{x.path}{x.to ? '\n→ ' + x.to : ''}{x.mode ? '\n→ ' + x.mode : ''}</pre>
      <dl className="facts facts-3">
        <div><dt>{t('Machine')}</dt><dd>{x.machine}{x.account ? ' · ' + x.account : ''}</dd></div>
        <div><dt>{t('Result')}</dt><dd><span className={'pill-status ' + transferTone[x.result]}>{resultText[x.result]}</span></dd></div>
        <div><dt>{t('Through')}</dt><dd>{protocolText[x.protocol] ?? x.protocol}</dd></div>
        {(x.operation === 'upload' || x.operation === 'download') && <div><dt>{t('Size')}</dt><dd>{bytes(x.size)}</dd></div>}
      </dl>
      {x.error && <p className="operation-error">{x.error}</p>}
      {(x.diff || x.diff_omitted || x.sha256_after) && (
        <section className="drawer-section">
          <header><h3>{x.new_file ? t('A new file') : t('What the file became')}</h3></header>
          {x.diff ? <FileDiff seq={x.seq} /> : <>
            {x.diff_omitted && <p className="muted-text">{omitted[x.diff_omitted] ?? x.diff_omitted}</p>}
            {x.sha256_after && <p className="muted-text mono-text tl-hashes">{t('SHA-256 before')} {x.sha256_before ? x.sha256_before.slice(0, 16) + '…' : '–'} · {t('after')} {x.sha256_after.slice(0, 16) + '…'}</p>}
          </>}
        </section>
      )}
    </Drawer>
  )
}

const jobTone: Record<string, string> = { running: 'info', done: 'success', stopped: 'neutral', interrupted: 'warning', ok: 'success', failed: 'danger', refused: 'danger', timed_out: 'warning', pending: 'neutral' }

// jobState names a job's state, or one machine's in it, in words.
function jobState(t: (s: string) => string, state: string): string {
  return ({
    running: t('Running'), done: t('Done'), stopped: t('Stopped'), interrupted: t('Interrupted'), ok: t('Succeeded'), failed: t('Failed'),
    refused: t('Refused'), timed_out: t('Timed out'), pending: t('Waiting'),
  } as Record<string, string>)[state] ?? state
}

export function JobsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const ssh = useCan('machines:ssh')
  const jobs = useResource<{ jobs: Job[] }>('/jobs', { interval: 10_000 })
  const [adding, setAdding] = useState<Job | boolean>(false) // a job to run again, or a new one
  const [sending, setSending] = useState(false)
  const columns: Column<Job>[] = [
    { key: 'created', header: t('Started'), width: '170px', value: j => j.created, render: j => <time className="nowrap" dateTime={j.created}>{format.dateTime(j.created)}</time> },
    {
      key: 'command', header: t('Command'), primary: true, value: j => j.command,
      render: j => j.file
        ? <span className="session-what"><Icon name="upload" size="xs" /><code className="mono-text command-cell">{j.file.name} → {j.file.path}</code></span>
        : <code className="mono-text command-cell">{j.command}</code>,
    },
    { key: 'actor', header: t('Who'), render: j => j.schedule ? <span className="subject" title={t('A run of a scheduled job')}><Icon name="calendar-clock" size="xs" />{j.actor}</span> : j.actor },
    { key: 'machines', header: t('Machines'), value: j => j.results.length, render: j => t('{ok} of {count} succeeded', { ok: j.results.filter(r => r.state === 'ok').length, count: j.results.length }) },
    { key: 'state', header: t('State'), width: '120px', render: j => <span className={'pill-status ' + jobTone[j.state]}>{jobState(t, j.state)}</span> },
  ]
  return (
    <div className="page-stack">
      <PageHeader title={t('Jobs')} subtitle={t('One command on several machines at once, each a recorded session. Agents start them with run_command.')}
        actions={<>
          <a className="button" href={href('/job-schedules')}><Icon name="calendar-clock" size="xs" /><span>{t('Scheduled jobs')}</span></a>
          {ssh && <button type="button" className="button" onClick={() => setSending(true)}><Icon name="upload" size="xs" /><span>{t('Send a file to machines')}</span></button>}
          {ssh && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="play" size="xs" /><span>{t('Run a command')}</span></button>}
        </>} />
      <DataTable label={t('Jobs')} rows={jobs.data?.jobs} loading={jobs.loading} error={jobs.error && errorText(jobs.error)} columns={columns} rowKey={j => j.id}
        defaultSort={{ key: 'created', dir: 'desc' }} onRowClick={j => navigate(href('/jobs/' + enc(j.id)))} activeKey={selected}
        empty={<EmptyState icon="layers" title={t('No jobs yet')}>{t('Run a command on several machines, or every machine of a group, and see each one\'s output.')}</EmptyState>} />
      {adding && <NewJob again={typeof adding === 'object' ? adding : undefined} onClose={() => setAdding(false)} onStarted={async j => { setAdding(false); await jobs.reload(); navigate(href('/jobs/' + enc(j.id))) }} />}
      {sending && <SendFile onClose={() => setSending(false)} onStarted={async j => { setSending(false); await jobs.reload(); navigate(href('/jobs/' + enc(j.id))) }} />}
      {selected && <JobDrawer id={selected} onClose={() => navigate(href('/jobs'))} onChanged={() => void jobs.reload()} onRunAgain={ssh ? j => setAdding(j) : undefined} />}
    </div>
  )
}

// NewJob runs a command on machines; again fills it in as an earlier job ran, to change or run as it was.
function NewJob({ again, onClose, onStarted }: { again?: Job; onClose: () => void; onStarted: (j: Job) => void | Promise<void> }) {
  const { t } = useI18n()
  const machines = useResource<MachineList>('/machines')
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [command, setCommand] = useState(again?.command ?? '')
  const [picked, setPicked] = useState<string[]>(again?.results.map(r => r.machine) ?? [])
  const [group, setGroup] = useState('')
  const [account, setAccount] = useState(again && new Set(again.results.map(r => r.account)).size === 1 ? again.results[0].account ?? '' : '')
  const [timeout, setTimeoutSecs] = useState(again?.timeout || 120)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const runnable = useMemo(() => (machines.data?.machines ?? []).filter(m => m.access.length > 0), [machines.data])
  async function start(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const j = await api.post<Job>('/jobs', { command, machines: picked, groups: group ? [group] : [], account: account || undefined, timeout })
      toast(t('Job started on {count} machines', { count: j.results.length }))
      await onStarted(j)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Drawer open wide title={t('Run a command')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="new-job" className="button primary" disabled={busy || !command.trim() || (picked.length === 0 && !group)}>{t('Run')}</button>
      </>}>
      <form id="new-job" className="ws-form" onSubmit={start}>
        <Field label={t('Command')} htmlFor="job-command" help={t('It runs in sh, without a terminal, ten machines at a time. Every run is recorded.')}>
          <textarea id="job-command" className="mono-textarea" rows={3} value={command} autoFocus onChange={e => setCommand(e.target.value)} />
        </Field>
        <Field label={t('A machine group')} htmlFor="job-group">
          <select id="job-group" value={group} onChange={e => setGroup(e.target.value)}>
            <option value="">{t('None')}</option>
            {(groups.data?.groups ?? []).map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
          </select>
        </Field>
        <Field label={t('Machines ({count})', { count: picked.length })}>
          <ul className="member-list">
            {runnable.map(m => <li key={m.name}><label><input type="checkbox" checked={picked.includes(m.name)} onChange={e => setPicked(e.target.checked ? [...picked, m.name] : picked.filter(x => x !== m.name))} /> {m.name}</label></li>)}
            {machines.data && runnable.length === 0 && <li className="muted-text">{t('You may run commands on no machine.')}</li>}
          </ul>
        </Field>
        <div className="field-pair">
          <Field label={t('Account')} htmlFor="job-account" help={t('Empty: each machine\'s default the rules allow.')}><input id="job-account" value={account} spellCheck={false} onChange={e => setAccount(e.target.value)} /></Field>
          <Field label={t('Timeout (seconds)')} htmlFor="job-timeout"><input id="job-timeout" type="number" min={1} max={600} value={timeout} onChange={e => setTimeoutSecs(Number(e.target.value))} /></Field>
        </div>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Drawer>
  )
}

function size(n: number): string {
  if (n < 1024) return n + ' B'
  if (n < 1 << 20) return (n / 1024).toFixed(1) + ' KiB'
  return (n / (1 << 20)).toFixed(1) + ' MiB'
}

// SendFile uploads a file once and has Beacon write it to the same path on each machine chosen, over
// SFTP, as the access rules' upload action allows on each: a job of its own.
function SendFile({ onClose, onStarted }: { onClose: () => void; onStarted: (j: Job) => void | Promise<void> }) {
  const { t } = useI18n()
  const machines = useResource<MachineList>('/machines')
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [file, setFile] = useState<File | null>(null)
  const [target, setTarget] = useState('/tmp/')
  const [picked, setPicked] = useState<string[]>([])
  const [group, setGroup] = useState('')
  const [account, setAccount] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const writable = useMemo(() => (machines.data?.machines ?? []).filter(m => m.access.length > 0), [machines.data])
  const where = target.endsWith('/') && file ? target + file.name : target
  async function send(e: FormEvent) {
    e.preventDefault()
    if (!file) return
    setBusy(true)
    setError('')
    try {
      const r = await fetch(apiURL('/jobs/files', { path: target, name: file.name, machines: picked.join(','), groups: group, account }), {
        method: 'POST', body: file, credentials: 'same-origin', headers: { 'X-CSRF-Token': csrf(), 'Content-Type': 'application/octet-stream' },
      })
      const body = await r.json().catch(() => ({}))
      if (!r.ok) throw new Error((body as { error?: string }).error ?? r.statusText)
      toast(t('Sending {name} to {count} machines', { name: file.name, count: (body as Job).results.length }))
      await onStarted(body as Job)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Drawer open wide title={t('Send a file to machines')} subtitle={t('Upload it once; Beacon writes it to the same path on each machine over SFTP, as the access rules allow uploading there. Each write is a session and a file transfer on record.')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="send-file" className="button primary" disabled={busy || !file || !target.startsWith('/') || (picked.length === 0 && !group)}><Icon name="upload" size="xs" /><span>{t('Send')}</span></button>
      </>}>
      <form id="send-file" className="ws-form" onSubmit={send}>
        <Field label={t('File')} htmlFor="sf-file" help={file ? t('{size}; at most 64 MiB.', { size: size(file.size) }) : t('At most 64 MiB.')}>
          <input id="sf-file" type="file" onChange={e => setFile(e.target.files?.[0] ?? null)} />
        </Field>
        <Field label={t('Path on each machine')} htmlFor="sf-path" help={t('Absolute. Ending in /, a directory, where the file keeps its name: {path}', { path: where })}>
          <input id="sf-path" className="mono-input" value={target} spellCheck={false} onChange={e => setTarget(e.target.value)} />
        </Field>
        <Field label={t('A machine group')} htmlFor="sf-group">
          <select id="sf-group" value={group} onChange={e => setGroup(e.target.value)}>
            <option value="">{t('None')}</option>
            {(groups.data?.groups ?? []).map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
          </select>
        </Field>
        <Field label={t('Machines ({count})', { count: picked.length })}>
          <ul className="member-list">
            {writable.map(m => <li key={m.name}><label><input type="checkbox" checked={picked.includes(m.name)} onChange={e => setPicked(e.target.checked ? [...picked, m.name] : picked.filter(x => x !== m.name))} /> {m.name}</label></li>)}
            {machines.data && writable.length === 0 && <li className="muted-text">{t('You may upload to no machine.')}</li>}
          </ul>
        </Field>
        <Field label={t('Account')} htmlFor="sf-account" help={t('Empty: each machine\'s default the rules allow.')}><input id="sf-account" value={account} spellCheck={false} onChange={e => setAccount(e.target.value)} /></Field>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Drawer>
  )
}

function JobDrawer({ id, onClose, onChanged, onRunAgain }: { id: string; onClose: () => void; onChanged: () => void; onRunAgain?: (j: Job) => void }) {
  const { t, format } = useI18n()
  const me = useMe()
  const job = useResource<Job>('/jobs/' + enc(id), { interval: 3_000 })
  const j = job.data
  async function stop() {
    try {
      await api.post('/jobs/' + enc(id) + '/stop')
      toast(t('Job stopped'))
      await job.reload()
      onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  return (
    <Drawer open wide title={j ? (j.file ? j.file.name + ' → ' + j.file.path : j.command) : id} subtitle={j ? j.actor + ' · ' + format.dateTime(j.created) : undefined} onClose={onClose}
      footer={j?.state === 'running'
        ? (me.scopes.includes('machines:write') || j.actor === me.name) && <button type="button" className="button danger" onClick={() => void stop()}><Icon name="x" size="xs" /><span>{t('Stop job')}</span></button>
        : j && !j.file && onRunAgain && <button type="button" className="button primary" onClick={() => onRunAgain(j)}><Icon name="play" size="xs" /><span>{t('Run again')}</span></button>}>
      {job.error && <p className="operation-error">{errorText(job.error)}</p>}
      {j?.file && (
        <dl className="job-file">
          <dt>{t('File')}</dt><dd><code className="mono-text">{j.file.name}</code> · {size(j.file.size)}</dd>
          <dt>{t('Path on each machine')}</dt><dd><code className="mono-text">{j.file.path}</code></dd>
          <dt>SHA-256</dt><dd><code className="mono-text">{j.file.sha256}</code></dd>
        </dl>
      )}
      {j && (
        <ul className="job-results">
          {j.results.map(r => (
            <li key={r.machine}>
              <header>
                <strong>{r.machine}</strong>
                {r.account && <small className="muted-text">{r.account}</small>}
                <span className={'pill-status ' + (jobTone[r.state] ?? 'neutral')}>{jobState(t, r.state)}{r.exit_code !== undefined ? ' · ' + t('Exit {code}', { code: r.exit_code }) : ''}</span>
                {r.duration_ms !== undefined && <span className="muted-text">{format.duration(r.duration_ms)}</span>}
                {r.session && <a href={href('/sessions/' + enc(r.session))}>{t('Session')}</a>}
              </header>
              {r.error && <p className="operation-error">{r.error}</p>}
              {r.output && <pre className="mono-block">{r.output}</pre>}
            </li>
          ))}
        </ul>
      )}
    </Drawer>
  )
}
