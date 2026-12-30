// Sessions: those open now and those that ended, as JumpServer's online and historical sessions, with the live ones
// shared with the person signed in above them. What narrows the list stands over it and is in the address, and so are
// its pages; its CSV export follows them. A session of one command (exec) is a line of the command records, so a list
// of sessions leaves it out unless it is asked for. A row says who was where and for how long, and has the way to its
// replay, or to its terminal while it is open; it opens its session's page: an open one with a terminal as it
// happens, with sharing (share.tsx) and ending it; an ended one with its replay and its commands beside it (a click
// plays from there), or, where nothing was filmed, its commands or its files. The page of a machine, a cluster or a
// database shows its own (SessionTable).
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, ensureOK, errorText, useResource } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { useI18n } from '../../lib/i18n'
import { still } from '../../lib/motion'
import { fullURL, href, Link, navigate, setQuery, useLocation, useQueryParam } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { viaText } from '../../lib/words'
import {
  Card, Choose, ClearFilters, DataTable, EmptyState, ExportCSV, Field, Mark, Menu, Modal, Moment, NoRecords, ObjectPage, PAGE, PageHeader, Pager, SkeletonRows, Tabs, Tag, TimeRange, Who,
  copyText, setFilter, toast, useAsked, useConfirm, useFilters, usePaged, useTimeRange,
} from '../../ui'
import type { Column, Tab, TerminalEvent } from '../../ui'
import { RunFilter, TargetFilter, useTargets, WhoFilter } from './filters'
import { filmClock, momentOf } from './film'
import type { FilmClock } from './film'
import { Target, sessionIcon, targetHref, targetOf, useEngines } from './marks'
import { CommandDetail, Opens, sessionAt, TransferTable } from './records'
import { InSession, JoinedSession, LiveState, SessionScreen, ShareControls, SharedWithMe, modeText, useMayShare } from './share'
import { databaseText, enc, unrecordedText } from './types'
import type { CommandRecord, Session, SessionCommand, Transcript, TransferRecord } from './types'

export function kindText(t: (s: string) => string, k: string): string {
  return ({
    shell: t('Terminal'), exec: t('One command'), sftp: t('SFTP'), forward: t('Port forward'), file: t('File tool'), subsystem: t('Subsystem'), database: t('Database'),
    kube_exec: t('Exec in a pod'), kube_attach: t('Attach to a pod'), kube_port_forward: t('Port forward from a pod'),
  } as Record<string, string>)[k] ?? k
}

// byFiles is whether a session is a visit of the console's own file manager, whose command is Beacon's word for it.
const byFiles = (s: Session) => s.kind === 'sftp' && s.command === 'file manager'

// whatText says what a session is: its kind, on a database its engine, on a network device its protocol.
function whatText(t: (s: string) => string, s: Session): string {
  if (byFiles(s)) return t('File manager')
  const engine = s.database && databaseText(s.database.kind)
  return [s.kind === 'database' && engine ? engine : kindText(t, s.kind), s.kind !== 'database' && engine, s.protocol === 'telnet' && 'Telnet'].filter(Boolean).join(' · ')
}

// the kinds of session the list narrows to, as GET /sessions?kind= takes them
const sessionKinds = ['shell', 'exec', 'sftp', 'forward', 'file', 'database', 'kube_exec', 'kube_attach', 'kube_port_forward']

// hasScreen reports whether there is a terminal to watch in an open session, hasFilm whether an ended one has a replay.
const hasScreen = (s: Session) => s.live && (!!s.pty || ['shell', 'exec', 'kube_exec', 'kube_attach'].includes(s.kind))
const hasFilm = (s: Session) => !s.live && s.recording_state !== 'metadata_only' && s.recording_available !== false

// useMayEnd reports whether the reader may end a session: a person who may change machines, or whose own it is.
function useMayEnd(): (s: Session) => boolean {
  const me = useMe()
  const writer = useCan('machines:write')
  return s => s.live && me.kind === 'person' && (writer || s.principal === 'user:' + me.username)
}

type State = 'live' | 'ended' | '' // '': both, on the page of a machine

// useSessionQuery is what the list asks for. One command is a record of its own (Command records), so it is here only
// when that kind is asked for, or while it runs. What is open now is open whenever it began.
function useSessionQuery(state: State, machine?: string) {
  const asked = useAsked('person', 'actor', 'machine', 'kind', 'run', 'alert')
  const time = useTimeRange()
  return { state, ...asked, ...(machine && { machine }), ...(state !== 'live' && time), exclude: state === 'live' || asked.kind ? '' : 'exec' }
}

// useSessionTab is the tab shown: the one asked for (?state=), else the open sessions if there are any as the page
// opens, else those that ended; '' until it is known. open is how many are open.
function useSessionTab(): { state: State; open?: number } {
  const asked = useQueryParam('state')
  const live = useResource<{ sessions: Session[]; total?: number }>('/sessions', { interval: 5_000, query: { state: 'live', limit: 1, offset: 0 } })
  const [first, setFirst] = useState<State>('')
  const known = live.data ? (live.data.sessions.length > 0 ? 'live' : 'ended') : live.error ? 'ended' : ''
  useEffect(() => { if (known) setFirst(was => was || known) }, [known])
  return { state: asked === 'live' || asked === 'ended' ? asked : first || known, open: live.data?.total }
}

// SessionsPage is the list, or the page of the session chosen: selected, or, with view, joined through a share.
export function SessionsPage({ selected, view, share }: { selected?: string; view?: 'live' | 'join'; share?: string }) {
  const { t } = useI18n()
  const { state, open } = useSessionTab()
  const [changes, setChanges] = useState(0) // sessions ended on a session's page, which the list then leaves out
  const close = () => navigate(href('/sessions'))
  return (
    <div className="page-stack">
      <PageHeader title={t('Sessions')} actions={<ExportCSV path="/sessions" query={useSessionQuery(state)} />} />
      <SharedWithMe onJoin={(id, sh) => navigate(href('/sessions/' + enc(id) + '/join/' + enc(sh)))} />
      <Tabs label={t('Sessions')} value={state} onChange={x => setFilter({ state: x })}
        items={[{ key: 'live', label: t('Online'), count: open }, { key: 'ended', label: t('History') }]} />
      {state ? <SessionTable key={state} state={state} changes={changes} /> : <SkeletonRows />}
      {selected && (view === 'join' ? <JoinedSession key={share} id={selected} share={share ?? ''} onClose={close} />
        : <SessionPage key={selected} id={selected} onEnded={() => setChanges(n => n + 1)} onClose={close} />)}
    </div>
  )
}

// SessionTable is a list of sessions: those open or those that ended everywhere, or one machine's (of) on its page,
// whose path is from.
export function SessionTable({ machine: of, from = '', state = '', changes = 0 }: { machine?: string; from?: string; state?: State; changes?: number }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const query = useSessionQuery(state, of)
  const [ending, setEnding] = useState<string | null>(null)
  const mayEnd = useMayEnd()
  const list = usePaged<{ sessions: Session[] }>('/sessions', query, state === 'live' ? 5_000 : 15_000)
  const { reload } = list
  useEffect(() => { if (changes) void reload() }, [changes, reload])
  const rows = list.data?.sessions
  const engines = useEngines(rows)
  const { targets } = useTargets()
  const { count, narrowed, clear } = useFilters(['person', 'actor', 'kind', 'run', 'alert', ...(of ? [] : ['machine']), ...(state === 'live' ? [] : ['range', 'from', 'to'])])
  const columns: Column<Session>[] = [
    { key: 'agent', header: t('Done by'), primary: true, render: s => <Who name={s.agent} /> },
    ...(of ? [] : [{ key: 'machine', header: t('Machine'), keep: true, render: s => <Target machine={s.machine} engines={engines} /> } as Column<Session>]),
    { key: 'account', header: t('Account'), value: s => s.account },
    {
      key: 'kind', header: t('Kind'), render: s => <span className="record-text">
        <span className="nowrap">{whatText(t, s)}</span>
        {(s.command || s.pod) && !byFiles(s) && <code className="cell-clip" title={s.command || s.pod}>{s.command || s.pod}</code>}
        {s.stopped === 'terminated' && <small className="muted-text" title={s.stop_reason}>{t('Ended by {who}', { who: called(s.stopped_by) })}</small>}
        {s.stopped === 'interrupted' && <small className="muted-text">{t('Interrupted')}</small>}
      </span>,
    },
    { key: 'address', header: t('Source address'), phone: false, render: s => s.address && <span className="mono-text nowrap">{s.address}</span> },
    { key: 'commands', header: t('Commands'), align: 'end', phone: false, render: s => s.commands ? format.number(s.commands) : '' },
    { key: 'started', header: t('Started'), keep: true, render: s => <Moment at={s.started} /> },
    { key: 'duration', header: t('Duration'), align: 'end', render: s => <span className="nowrap">{format.duration((s.ended ? Date.parse(s.ended) : Date.now()) - Date.parse(s.started))}</span> },
    {
      key: 'replay', header: state === 'live' ? '' : t('Replay'), align: 'end', keep: true, render: s => <span className="session-actions">
        {mayEnd(s) && <button type="button" className="button btn-sm danger" onClick={() => setEnding(s.id)}><Icon name="x" size="xs" /><span>{t('End')}</span></button>}
        {hasScreen(s) && <Opens to={sessionAt(from, s.id)} className="button btn-sm stays"><Icon name="eye" size="xs" /><span>{t('Watch')}</span></Opens>}
        {hasFilm(s) && <Opens to={sessionAt(from, s.id) + '?tab=replay#t=0'} className="button btn-sm stays"><Icon name="play" size="xs" /><span>{t('Replay')}</span></Opens>}
      </span>,
    },
  ]
  return (
    <>
      <DataTable label={t('Sessions')} rows={rows} loading={list.loading} error={list.error && errorText(list.error)} columns={columns.map(c => ({ ...c, sortable: false }))}
        rowKey={s => s.id} pageSize={0} search={false} filterRow={count}
        filters={<>
          {state !== 'live' && <TimeRange />}
          <WhoFilter />
          {!of && <TargetFilter targets={targets} />}
          {!of?.startsWith('database:') && <Choose label={t('Kind')} value={query.kind} choices={[{ options: sessionKinds.map(k => [k, kindText(t, k)]) }]} onChange={v => setFilter({ kind: v })} />}
          <RunFilter />
          <ClearFilters count={count} onClear={clear} />
        </>}
        onRowClick={s => navigate(sessionAt(from, s.id))}
        footer={(list.total > PAGE || list.page > 1) && <Pager page={list.page} total={list.total} />}
        empty={<NoRecords icon="terminal" what={state === 'live' ? t('No session is open now') : t('No sessions in this time')} standard={state === 'live' ? null : '7d'} narrowed={narrowed} onClear={clear} />} />
      <EndSession id={ending} onClose={() => setEnding(null)} onDone={() => { setEnding(null); void reload() }} />
    </>
  )
}

type Player = {
  dispose?: () => void; seek?: (t: number) => Promise<void> | void; play?: () => void; getCurrentTime?: () => number | Promise<number>
  addEventListener?: (e: string, f: () => void) => void
}
type PlayerLib = { create: (src: { data: string }, el: HTMLElement, options: object) => Player }
let playerLib: Promise<PlayerLib> | undefined

function loadPlayer(): Promise<PlayerLib> {
  playerLib ??= new Promise((resolve, reject) => {
    const css = document.createElement('link')
    css.rel = 'stylesheet'
    css.href = '/static/asciinema-player.css'
    document.head.append(css)
    const script = document.createElement('script')
    script.src = '/static/asciinema-player.min.js'
    script.onload = () => {
      const lib = (window as unknown as { AsciinemaPlayer?: PlayerLib }).AsciinemaPlayer
      if (lib) resolve(lib)
      else reject(new Error('player'))
    }
    script.onerror = () => reject(new Error('player'))
    document.head.append(script)
  })
  return playerLib
}

const speeds = [0.5, 1, 2, 4, 8]
const idle = 2 // seconds the player shows of a stretch in which nothing happens
const lead = 0.3 // seconds before a command at which it plays, to see it come

// Replay plays a recording at the speed chosen, from the second of the session it is given; without one it waits to be
// started. A new speed starts the player again where it was, playing.
function Replay({ cast, clock, from, onPlayer }: { cast: string; clock: FilmClock; from: number | null; onPlayer: (p: Player | null) => void }) {
  const { t } = useI18n()
  const el = useRef<HTMLDivElement>(null)
  const [failed, setFailed] = useState(false)
  const [speed, setSpeed] = useState(1)
  const current = useRef<Player | null>(null)
  const start = useRef(from)
  useEffect(() => {
    let gone = false
    let player: Player | undefined
    const box = el.current
    loadPlayer().then(lib => {
      if (gone || !box) return
      const begin = start.current === null ? {} : { startAt: start.current, autoPlay: true }
      player = lib.create({ data: cast }, box, { fit: 'both', preload: true, idleTimeLimit: idle, controls: true, poster: 'npt:0:1', speed, ...begin })
      player.addEventListener?.('error', () => { if (!gone) setFailed(true) })
      current.current = player
      onPlayer(player)
    }).catch(() => { if (!gone) setFailed(true) })
    return () => {
      gone = true
      current.current = null
      onPlayer(null)
      player?.dispose?.()
      box?.replaceChildren()
    }
  }, [cast, speed, onPlayer])
  async function changeSpeed(next: number) {
    start.current = clock.toStart(clock.toSession(Number(await current.current?.getCurrentTime?.()) || 0))
    setSpeed(next)
  }
  return (
    <div className="replay-theatre">
      <div className="replay" ref={el} />
      <div className="replay-bar">
        <div role="group" aria-label={t('Speed')}>
          {speeds.map(x => <button key={x} type="button" aria-pressed={x === speed} onClick={() => void changeSpeed(x)}>{x}×</button>)}
        </div>
      </div>
      {failed && <p className="operation-error" role="alert">{t('The recording could not be played.')}</p>}
    </div>
  )
}

// EndSession asks why before it ends the session id.
function EndSession({ id, onClose, onDone }: { id: string | null; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n()
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => { setReason(''); setError('') }, [id])
  async function run() {
    setBusy(true)
    setError('')
    try {
      await api.post('/sessions/' + enc(id ?? '') + '/terminate', { reason })
      toast(t('Session ended'))
      onDone()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open={id !== null} title={t('End this session now?')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="end-session" className="button danger" disabled={busy || !reason.trim()}>{t('End session')}</button>
      </>}>
      <form id="end-session" className="ws-form" data-free onSubmit={e => { e.preventDefault(); void run() }}>
        <p>{t('What runs on the machine stops at once.')}</p>
        <Field label={t('Reason')} htmlFor="end-reason"><input id="end-reason" value={reason} autoFocus maxLength={300} onChange={e => setReason(e.target.value)} /></Field>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Modal>
  )
}

// useShareLinks gives an owner a signed link to the session and its recording for someone without an account,
// shown on its page once made, and revokes every link given before. A link made while the film is at a command starts
// there too: it takes the moment from the page's address.
function useShareLinks(id: string, commands: SessionCommand[]) {
  const { t, format } = useI18n()
  const me = useMe()
  const owner = useCan('accounts:write')
  const [link, setLink] = useState<{ url: string; expires_at: string } | null>(null)
  const [confirm, dialog] = useConfirm()
  const moment = new URL(useLocation()).hash
  const command = commands.find(c => c.offset === momentOf(moment))
  const at = useRef<HTMLElement>(null)
  useEffect(() => { void at.current?.scrollIntoView({ block: 'nearest' }) }, [link])
  if (!owner || me.kind !== 'person' || !me.features.share_links) return { menu: null, shown: null, dialog: null }
  const path = '/share-links/session/' + enc(id)
  async function create() {
    try {
      setLink(await api.post<{ url: string; expires_at: string }>(path))
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  function revoke() {
    confirm({
      title: t('Revoke the share links?'),
      consequence: t('Earlier share links to this session and its recording will stop working, including links in chat.'),
      confirmLabel: t('Revoke all links'),
      run: async () => {
        await api.post(path + '/revoke')
        setLink(null)
        toast(t('Share links revoked.'))
      },
    })
  }
  const menu = (
    <Menu label={t('Share this session')} items={[
      { label: t('Create share link'), onSelect: () => void create() },
      { label: t('Revoke all links'), danger: true, onSelect: revoke },
    ]} />
  )
  const url = link && fullURL(link.url) + (momentOf(moment) === null ? '' : moment)
  const shown = link && url && (
    <section className="card" ref={at}>
      <header><h2>{t('Share link ready')}</h2><small className="muted-text">{t('Until {when}', { when: format.dateTime(link.expires_at) })}{command && ' · ' + t('Starts at {command}', { command: command.command })}</small></header>
      <div className="row-editor-row">
        <input className="mono-input" readOnly value={url} onFocus={e => e.currentTarget.select()} aria-label={t('Share link ready')} />
        <button type="button" className="button" onClick={() => void copyText(url, t('Link copied.'))}><Icon name="copy" size="xs" /><span>{t('Copy link')}</span></button>
      </div>
      <p className="muted-text">{t('Anyone with the link can view this session and download its recording.')}</p>
    </section>
  )
  return { menu, shown, dialog }
}

// momentText is a moment of a recording, as a player shows it: 0:07, 12:30, 1:02:03.
function momentText(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds))
  const two = (n: number) => String(n).padStart(2, '0')
  return s >= 3600 ? Math.floor(s / 3600) + ':' + two(Math.floor(s / 60) % 60) + ':' + two(s % 60) : Math.floor(s / 60) + ':' + two(s % 60)
}

// SessionPage is one session, over the list or the page it was opened from (back: its name, where that is not a page of
// the menu). While it is open and has a terminal it is that terminal as it happens, and stays so when it ends, until its
// replay is asked for.
export function SessionPage({ id, back, onEnded, onClose }: { id: string; back?: string; onEnded?: () => void; onClose: () => void }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const path = '/sessions/' + enc(id)
  const session = useResource<Transcript>(path, { interval: 10_000 })
  const commands = useResource<{ commands: SessionCommand[] }>(path + '/commands')
  const transfers = useResource<{ transfers: TransferRecord[] }>(path + '/transfers')
  const [watching, setWatching] = useState<boolean>() // undefined until the session is read
  const [event, setEvent] = useState<TerminalEvent>({ status: 'connecting' })
  const [ending, setEnding] = useState(false)
  const links = useShareLinks(id, commands.data?.commands ?? [])
  const mayEnd = useMayEnd()
  const s = session.data
  const sharer = useMayShare(s ?? undefined)
  useEffect(() => { if (s && watching === undefined) setWatching(hasScreen(s)) }, [s, watching])
  // an address that names a moment of the film alone, as the chat writes it, is for the film
  const [named] = useState(() => momentOf(location.hash) !== null && !new URLSearchParams(location.search).has('tab'))
  useEffect(() => { if (named) setQuery({ tab: 'replay' }) }, [named])
  if (session.error && !s) return <ObjectPage title={t('Session')} back={back} onClose={onClose}><EmptyState icon="search" title={t('No session {id}', { id })}>{session.error.status === 404 ? undefined : errorText(session.error)}</EmptyState></ObjectPage>
  // the tabs come together, with what they hold
  if (!s || watching === undefined || commands.loading || transfers.loading) return <ObjectPage title={t('Session')} back={back} onClose={onClose}><p className="muted-text">{t('Loading…')}</p></ObjectPage>

  const over = watching && (event.status === 'closed' || !s.live)
  const replay = () => { setWatching(false); setQuery({ tab: 'replay' }); void session.reload(); void commands.reload(); void transfers.reload() }
  const replayable = !watching && hasFilm(s)
  const all = commands.data?.commands ?? []
  // a session of one command, which its head already names: what it printed comes first
  const single = s.kind === 'exec' || s.kind === 'kube_exec' && !s.pty ? all[0] ?? { command: s.command ?? '', offset: 0, started: s.started, ms: 0 } : undefined
  const files = transfers.data?.transfers ?? []
  const joined = s.participants ?? []
  // MongoDB's and Redis's sessions hold commands, not SQL statements
  const sqlEngine = !!s.database && s.database.kind !== 'mongodb' && s.database.kind !== 'redis'
  const commandsText = sqlEngine ? t('SQL statements') : t('Commands')
  // a command as its record has it
  const record = (c: SessionCommand): CommandRecord => ({
    seq: c.record ?? 0, time: c.started, session: id, offset: c.offset, actor: c.by ?? s.agent, via: s.via,
    kind: c.kind ?? s.kind, machine: s.machine, account: s.account, command: c.command, within: c.within, exit: c.exit,
    duration_ms: c.exit !== undefined ? c.ms : undefined, database: c.database, database_user: c.database_user, prepared: c.prepared,
  })
  const { kind, name } = targetOf(s.machine)
  const tabs: Tab[] = [
    {
      key: 'live', label: t('Live'), hidden: !watching, render: () => <>
        <InSession people={event.participants} />
        {event.status === 'error' && <div className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{event.error?.text}</span></div>}
        {over && <div className="terminal-banner info" role="status"><Icon name="info" size="xs" /><span>{t('Session ended')}</span><button type="button" className="button btn-sm" onClick={replay}>{t('Replay')}</button></div>}
        <SessionScreen machine={name} watch={id} label={t('Live view of session {id}', { id })} failedText={t('The session is not open, or you may not watch it.')} onEvent={setEvent} />
      </>,
    },
    { key: 'output', label: t('Output'), hidden: watching || !single, render: () => single?.record !== undefined ? <CommandDetail c={{ ...record(single), duration_ms: undefined }} /> : <div className="tl-detail"><div className="printout"><pre>{s.stdout || s.stderr || t('No output kept')}</pre></div></div> },
    { key: 'replay', label: t('Replay'), hidden: !replayable, render: () => <ReplayWithCommands id={id} label={commandsText} commands={single ? [] : all} record={record} /> },
    { key: 'commands', label: commandsText, count: all.length, hidden: !!single || replayable || all.length === 0, render: () => <SessionCommands label={commandsText} commands={all} record={record} /> },
    { key: 'files', label: t('File transfers'), count: files.length, hidden: files.length === 0, render: () => <TransferTable rows={files} /> },
    {
      key: 'joined', label: t('Joined through a share'), count: joined.length, hidden: joined.length === 0, render: () => <Card>
        <ul className="session-people">
          {joined.map((p, i) => <li key={i}><Who name={p.name} /><Tag name={modeText(t, p.mode)} /><time className="muted-text">{format.dateTime(p.joined)}{p.left ? ' – ' + format.time(p.left) : ''}</time></li>)}
        </ul>
      </Card>,
    },
    {
      key: 'basic', label: t('Basic'), render: () => <Card>
        <dl className="facts">
          <div><dt>{{ machine: t('Machine'), cluster: t('Cluster'), database: t('Database') }[kind]}</dt><dd><Link href={targetHref(s.machine)}>{name}</Link></dd></div>
          {s.account && <div><dt>{t('Account')}</dt><dd>{s.account}</dd></div>}
          {s.namespace && <div><dt>{t('Namespace')}</dt><dd>{s.namespace}</dd></div>}
          {s.pod && <div><dt>Pod</dt><dd>{s.pod}</dd></div>}
          {s.container && <div><dt>{t('Container')}</dt><dd>{s.container}</dd></div>}
          <div><dt>{t('Through')}</dt><dd>{viaText(t, s.via)}</dd></div>
          {s.gateway && <div><dt>{t('Gateway')}</dt><dd><Link href={href('/machines/' + enc(s.gateway))}>{s.gateway}</Link></dd></div>}
          {s.signed_in_as && <div><dt>{t('Device user')}</dt><dd className="fact-mono">{s.signed_in_as}</dd></div>}
          <div><dt>{t('Started')}</dt><dd>{format.dateTime(s.started)}</dd></div>
          {s.ended && <div><dt>{t('Ended')}</dt><dd>{format.dateTime(s.ended)}</dd></div>}
          {s.exit !== undefined && <div><dt>{t('Exit status')}</dt><dd>{s.exit}</dd></div>}
          {s.stopped && <div><dt>{t('Stopped')}</dt><dd>{s.stopped === 'terminated' ? t('Ended by {who}: {reason}', { who: called(s.stopped_by), reason: s.stop_reason ?? '' }) : s.stopped === 'interrupted' ? t('Interrupted') : s.stopped === 'unread' ? t('Could not be read further') : s.stopped}</dd></div>}
          <div><dt>{t('Traffic')}</dt><dd>{bytesText(s.bytes_in)} ↑ {bytesText(s.bytes_out)} ↓</dd></div>
          {!s.live && !replayable && <div><dt>{t('Recording')}</dt><dd>{s.recording_state === 'metadata_only' ? t('Metadata only') : t('No replay for this session')}</dd></div>}
          {s.job && <div><dt>{t('Execution history')}</dt><dd><Link href={href('/jobs/' + enc(s.job))}>{s.job}</Link></dd></div>}
          {s.database?.name && s.kind !== 'database' && <div><dt>{databaseText(s.database.kind)}</dt><dd>{t('{database} as {user}', { database: s.database.name, user: s.database.user ?? '' })}</dd></div>}
          {s.database?.unrecorded && <div className="fact-wide"><dt>{commandsText}</dt><dd>{s.database.unrecorded === 'write_failed' ? t('Some could not be saved') : t('No more recorded: {why}', { why: unrecordedText(t, s.database.unrecorded) })}</dd></div>}
        </dl>
      </Card>,
    },
  ]
  return (
    <ObjectPage title={name + (s.account ? ' · ' + s.account : '')} back={back} mark={<Mark icon={sessionIcon(s)} size="lg" />} onClose={onClose}
      status={watching && !over ? <LiveState status={event.status} />
        : s.live ? <LiveState status="connected" />
          : s.stopped === 'terminated' ? <span className="pill-status danger">{t('Ended by {who}', { who: called(s.stopped_by) })}</span>
            : s.stopped === 'interrupted' ? <span className="pill-status neutral">{t('Interrupted')}</span>
            : s.exit ? <span className="pill-status neutral">{t('Exit {code}', { code: s.exit })}</span> : undefined}
      meta={<><Who name={s.agent} /><span>{whatText(t, s)}</span><span>{format.dateTime(s.started)}</span>{s.ended && <span>{format.duration(Date.parse(s.ended) - Date.parse(s.started))}</span>}{single && s.command && <code title={s.command}>{s.command}</code>}</>}
      actions={<>
        {links.menu}
        {replayable && <a className="button" href={apiURL(path + '/recording')} download={id + '.cast'}><Icon name="download" size="xs" /><span>{t('Recording')}</span></a>}
        {mayEnd(s) && !over && <button type="button" className="button danger" onClick={() => setEnding(true)}><Icon name="x" size="xs" /><span>{t('End session')}</span></button>}
        {sharer && watching && event.status === 'connected' && <ShareControls id={id} owner={s.principal ?? ''} participants={event.participants ?? []} />}
      </>}
      tabs={tabs}>
      {links.shown}
      {links.dialog}
      <EndSession id={ending ? id : null} onClose={() => setEnding(false)} onDone={() => { setEnding(false); void session.reload(); onEnded?.() }} />
    </ObjectPage>
  )
}

// SessionCommands are the commands of a session without a replay, each with its output under it.
function SessionCommands({ label, commands, record }: { label: string; commands: SessionCommand[]; record: (c: SessionCommand) => CommandRecord }) {
  const { t, format } = useI18n()
  type Row = { c: SessionCommand; at: number }
  const columns: Column<Row>[] = [
    { key: 'started', header: t('Time'), width: '110px', value: r => r.c.started, render: r => <time className="nowrap" dateTime={r.c.started} title={format.dateTime(r.c.started)}>{format.time(r.c.started)}</time> },
    { key: 'command', header: t('Command'), primary: true, className: 'record-cell', value: r => r.c.command, render: r => <span className="record-text"><code title={r.c.command}>{r.c.command}</code></span> },
    ...(commands.some(c => c.exit !== undefined) ? [{ key: 'exit', header: t('Exit'), width: '84px', align: 'end', value: r => r.c.exit, render: r => (r.c.exit === undefined ? '' : <span className={'exit ' + (r.c.exit === 0 ? 'ok' : 'bad')}>{r.c.exit}</span>) } as Column<Row>] : []),
  ]
  return (
    <DataTable label={label} rows={commands.map((c, at) => ({ c, at }))} columns={columns} rowKey={r => String(r.at)} search={commands.length > 5} searchPlaceholder={t('Find a command')}
      expand={r => r.c.record !== undefined ? <CommandDetail c={record(r.c)} /> : <p className="muted-text">{t('No output kept')}</p>} />
  )
}

// ReplayWithCommands is a session's film with its commands beside it, each at its moment of the film: the one playing
// is marked and kept in sight, unless the list is being read, a click on one plays from there, and its arrow unfolds
// its output under it. The command clicked is in the address, so that a link to the page, or a share link made then,
// starts there.
function ReplayWithCommands({ id, label, commands: given, record }: { id: string; label: string; commands: SessionCommand[]; record: (c: SessionCommand) => CommandRecord }) {
  const { t } = useI18n()
  const called = useCalled()
  const player = useRef<Player | null>(null)
  const [film, setFilm] = useState<{ cast: string; clock: FilmClock }>()
  const [failed, setFailed] = useState(false)
  const commands = useMemo(() => [...given].sort((a, b) => a.offset - b.offset), [given])
  const [playing, setPlaying] = useState(-1) // the last command that had started at the second on show
  const list = useRef<HTMLOListElement>(null)
  const reading = useRef(false) // the pointer is on the list
  const [find, setFind] = useState('')
  const [unfolded, setUnfolded] = useState<number | null>(null)
  const [from] = useState(() => momentOf(location.hash)) // a link to a moment of it
  useEffect(() => {
    const leaving = new AbortController()
    fetch(apiURL('/sessions/' + enc(id) + '/recording'), { credentials: 'same-origin', signal: leaving.signal })
      .then(async r => { await ensureOK(r); const cast = await r.text(); setFilm({ cast, clock: filmClock(cast, idle) }) })
      .catch(() => { if (!leaving.signal.aborted) setFailed(true) })
    return () => leaving.abort()
  }, [id])
  const ready = useCallback((p: Player | null) => { player.current = p }, [])
  const seek = (i: number) => {
    if (!film) return
    void player.current?.seek?.(film.clock.toFilm(Math.max(0, commands[i].offset - lead)))
    void player.current?.play?.()
    setPlaying(i)
    navigate(location.pathname + location.search + '#t=' + commands[i].offset, true)
  }
  useEffect(() => {
    if (!film) return
    const timer = window.setInterval(() => {
      if (document.hidden) return
      void Promise.resolve(player.current?.getCurrentTime?.()).then(now => {
        if (!(Number(now) > 0)) return
        const at = film.clock.toSession(Number(now)) + lead + 0.1
        setPlaying(commands.reduce((found, c, i) => (c.offset <= at ? i : found), -1))
      }).catch(() => undefined)
    }, 250)
    return () => window.clearInterval(timer)
  }, [film, commands])
  useEffect(() => {
    const box = list.current
    const on = box?.querySelector<HTMLElement>('[aria-current]')
    if (!box || !on || reading.current) return
    const top = on.offsetTop
    if (top < box.scrollTop || top + on.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTo({ top: top - box.clientHeight / 3, behavior: still() ? 'auto' : 'smooth' })
  }, [playing, film])
  const needle = find.trim().toLowerCase()
  const shown = commands.map((c, i) => ({ c, i })).filter(({ c }) => !needle || c.command.toLowerCase().includes(needle))
  return (
    <div className="session-body" data-alone={commands.length === 0 ? 'true' : undefined}>
      {film ? <Replay cast={film.cast} clock={film.clock} from={from === null ? null : film.clock.toStart(Math.max(0, from - lead))} onPlayer={ready} />
        : <div className="replay-theatre">{failed && <p className="operation-error" role="alert">{t('The recording could not be played.')}</p>}</div>}
      {commands.length > 0 && (
        <section className="card session-side" aria-label={label}>
          <header><h2>{label}</h2><small className="muted-text">{commands.length}</small></header>
          {commands.length > 5 && <input className="command-find" type="search" value={find} placeholder={t('Find a command')} aria-label={t('Find a command')} onChange={e => setFind(e.target.value)} />}
          <ol className="command-list" ref={list} onPointerEnter={e => { reading.current = e.pointerType === 'mouse' }} onPointerLeave={() => { reading.current = false }}>
            {shown.map(({ c, i }) => (
              <li key={i} data-open={unfolded === i ? 'true' : undefined} aria-current={playing === i ? 'step' : undefined}>
                <button type="button" className="command-seek" onClick={() => seek(i)} title={t('Play from here')}>
                  <time>{momentText(film ? film.clock.toFilm(c.offset) : c.offset)}</time>
                  <code>{c.command}</code>
                  {c.within && <small className="command-within" title={t('Entered in {command}', { command: c.within })}>{c.within}</small>}
                  {c.by && <small title={t('Entered by {name}, who joined through a share', { name: called(c.by) })}>{called(c.by)}</small>}
                  {!!c.exit && <span className="exit bad" title={t('Exit {code}', { code: c.exit })}>{c.exit}</span>}
                </button>
                {c.record !== undefined && <button type="button" className="icon-btn command-unfold" aria-expanded={unfolded === i} aria-label={t('Output of {command}', { command: c.command })} title={t('Output')}
                  onClick={() => setUnfolded(unfolded === i ? null : i)}><Icon name="chevron-right" size="xs" /></button>}
                {c.record !== undefined && unfolded === i && <div className="command-detail"><CommandDetail c={record(c)} /></div>}
              </li>
            ))}
            {shown.length === 0 && <li className="muted-text">{t('Nothing matches the search.')}</li>}
          </ol>
        </section>
      )}
    </div>
  )
}
