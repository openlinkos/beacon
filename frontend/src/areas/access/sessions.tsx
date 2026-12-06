// Sessions: live ones and their history (a table page, exported as CSV), with the live sessions shared
// with the person signed in above them; one session's page with its replay, its commands (a click seeks
// the replay), who joined it and its file transfers; and the live view of a session as it happens, with
// sharing (share.tsx) and ending it.
import { useEffect, useRef, useState } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { fullURL, href, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { useTerminalPrefs } from '../../lib/terminal-prefs'
import { DataTable, EmptyState, ExportCSV, Field, Menu, Modal, PageHeader, Tag, Terminal, copyText, toast, useConfirm } from '../../ui'
import type { Column, TerminalEvent } from '../../ui'
import { CommandDrawer } from './records'
import { ShareControls, SharedWithMe, modeText, useMayShare } from './share'
import { databaseText, enc, unrecordedText } from './types'
import type { CommandRecord, Session, SessionCommand, Transcript, TransferRecord } from './types'

function kindText(t: (s: string) => string, k: string): string {
  return ({
    shell: t('Shell'), exec: t('Command'), sftp: t('SFTP'), forward: t('Port forward'), file: t('File tool'), subsystem: t('Subsystem'),
    kube_exec: t('Exec in a pod'), kube_attach: t('Attach to a pod'), kube_port_forward: t('Port forward from a pod'),
  } as Record<string, string>)[k] ?? k
}

// the kinds of session the list narrows to, as GET /sessions?kind= takes them
const sessionKinds = ['shell', 'exec', 'sftp', 'forward', 'file', 'kube_exec', 'kube_attach', 'kube_port_forward']

export function SessionsPage() {
  const { t, format } = useI18n()
  const state = useQueryParam('state')
  const machine = useQueryParam('machine')
  const actor = useQueryParam('actor')
  const kind = useQueryParam('kind')
  const [extra, setExtra] = useState<Session[]>([])
  const [more, setMore] = useState('')
  const sessions = useResource<{ sessions: Session[]; next: string }>('/sessions', { interval: state === 'live' ? 5_000 : 30_000, query: { state, machine, actor, kind, limit: 100 } })
  useEffect(() => { setExtra([]); setMore('') }, [state, machine, actor, kind])
  const rows = sessions.data ? [...sessions.data.sessions, ...extra] : undefined
  const next = more || sessions.data?.next || ''
  async function loadMore() {
    const page = await api.get<{ sessions: Session[]; next: string }>('/sessions', { query: { state, machine, actor, kind, limit: 100, before: next } })
    setExtra(x => [...x, ...page.sessions])
    setMore(page.next || 'end')
  }
  const columns: Column<Session>[] = [
    { key: 'started', header: t('Started'), width: '160px', value: s => s.started, render: s => <time dateTime={s.started} title={format.dateTime(s.started)}>{format.relative(s.started)}</time> },
    { key: 'agent', header: t('Who'), primary: true, render: s => <span className="subject"><Icon name={s.agent.includes(' / ') ? 'bot' : 'user'} size="xs" />{s.agent}</span> },
    { key: 'machine', header: t('Machine'), render: s => <span><strong>{s.machine}</strong>{s.account && <small className="muted-text"> {s.account}</small>}</span>, value: s => s.machine + ' ' + (s.account ?? '') },
    {
      key: 'kind', header: t('What'), value: s => s.kind + ' ' + (s.command ?? ''),
      render: s => <span className="session-what"><Tag name={kindText(t, s.kind)} />{s.protocol === 'telnet' && <Tag name="Telnet" />}{s.database && <Tag name={databaseText(s.database.kind)} />}{s.command && <code className="mono-text">{s.command}</code>}</span>,
    },
    {
      key: 'duration', header: t('Duration'), width: '110px', phone: false, value: s => (s.ended ? Date.parse(s.ended) - Date.parse(s.started) : Infinity),
      render: s => s.live ? <span className="pill-status success"><span className="dot connected" />{t('Live')}</span> : s.ended ? format.duration(Date.parse(s.ended) - Date.parse(s.started)) : '–',
    },
    {
      key: 'flags', header: '', width: '120px', sortable: false, searchable: false, phone: false,
      render: s => <span className="tag-list">
        {s.stopped === 'terminated' && <span className="pill-status danger" title={s.stop_reason}>{t('Ended by {who}', { who: s.stopped_by ?? '' })}</span>}
        {s.exit !== undefined && s.exit !== 0 && <span className="pill-status neutral">{t('Exit {code}', { code: s.exit })}</span>}
      </span>,
    },
  ]
  const chip = (key: string, value: string, text: string, cur: string) => (
    <button type="button" className={'filter-chip' + (cur === value ? ' active' : '')} aria-pressed={cur === value} onClick={() => setQuery({ [key]: cur === value ? null : value })}>{text}</button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Sessions')} subtitle={t('Every shell, command, transfer and tool call on machines, recorded. Live ones can be watched and ended.')}
        actions={<ExportCSV path="/sessions" query={{ state, machine, actor, kind }} />} />
      <SharedWithMe />
      <DataTable label={t('Sessions')} rows={rows} loading={sessions.loading} error={sessions.error && errorText(sessions.error)} columns={columns}
        rowKey={s => s.id} pageSize={0} searchPlaceholder={t('Search the sessions shown')}
        filters={<>
          {chip('state', 'live', t('Live'), state)}
          {chip('state', 'ended', t('Ended'), state)}
          <select className="filter-input" value={kind} aria-label={t('Filter by {what}', { what: t('What') })} onChange={e => setQuery({ kind: e.target.value || null })}>
            <option value="">{t('Every kind')}</option>
            {sessionKinds.map(k => <option key={k} value={k}>{kindText(t, k)}</option>)}
          </select>
          <input className="filter-input" type="search" value={machine} placeholder={t('Machine')} aria-label={t('Filter by machine')} onChange={e => setQuery({ machine: e.target.value })} />
          <input className="filter-input" type="search" value={actor} placeholder={t('Who')} aria-label={t('Filter by who')} onChange={e => setQuery({ actor: e.target.value })} />
        </>}
        onRowClick={s => navigate(href('/sessions/' + enc(s.id) + (s.live ? '/live' : '')))}
        empty={<EmptyState icon="terminal" title={state === 'live' ? t('No session is open now') : t('No sessions')}>{t('Sessions appear here as people and agents work on machines.')}</EmptyState>} />
      {next && next !== 'end' && <button type="button" className="button load-more" onClick={() => void loadMore()}>{t('Load more')}</button>}
    </div>
  )
}

type Player = {
  dispose?: () => void; seek?: (t: number) => Promise<void> | void; play?: () => void; getCurrentTime?: () => number | Promise<number>
  addEventListener?: (e: string, f: () => void) => void
}
type PlayerLib = { create: (src: string, el: HTMLElement, options: object) => Player }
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

// Replay plays a recording at the speed chosen; seek moves it to a second. A new speed starts the player
// again where it was, playing.
function Replay({ src, onPlayer }: { src: string; onPlayer: (p: Player | null) => void }) {
  const { t } = useI18n()
  const el = useRef<HTMLDivElement>(null)
  const [failed, setFailed] = useState(false)
  const [speed, setSpeed] = useState(1)
  const current = useRef<Player | null>(null)
  const resume = useRef(0) // seconds into the recording where a new speed goes on
  useEffect(() => {
    let gone = false
    let player: Player | undefined
    const box = el.current
    loadPlayer().then(lib => {
      if (gone || !box) return
      const from = resume.current ? { startAt: resume.current, autoPlay: true } : {}
      player = lib.create(src, box, { fit: 'width', preload: true, idleTimeLimit: 2, controls: true, poster: 'npt:0:1', speed, ...from })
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
  }, [src, speed])
  async function changeSpeed(next: number) {
    resume.current = Number(await current.current?.getCurrentTime?.()) || 0
    setSpeed(next)
  }
  return (
    <div className="replay-theatre">
      <div className="replay" ref={el} />
      <div className="replay-bar">
        <label>
          <span>{t('Speed')}</span>
          <select value={speed} onChange={e => void changeSpeed(Number(e.target.value))}>
            {speeds.map(s => <option key={s} value={s}>{s}×</option>)}
          </select>
        </label>
      </div>
      {failed && <p className="operation-error" role="alert">{t('The recording could not be played.')}</p>}
    </div>
  )
}

function Terminate({ id, onDone }: { id: string; onDone: () => void }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function run() {
    setBusy(true)
    setError('')
    try {
      await api.post('/sessions/' + enc(id) + '/terminate', { reason })
      toast(t('Session ended'))
      setOpen(false)
      onDone()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <button type="button" className="button danger" onClick={() => setOpen(true)}><Icon name="x" size="xs" /><span>{t('End session')}</span></button>
      <Modal open={open} title={t('End this session now?')} onClose={() => setOpen(false)}
        footer={<>
          <button type="button" className="button" onClick={() => setOpen(false)} disabled={busy}>{t('Cancel')}</button>
          <button type="button" className="button danger" onClick={() => void run()} disabled={busy || !reason.trim()}>{t('End session')}</button>
        </>}>
        <p>{t('What runs on the machine is closed at once. The session\'s record, the audit log and the chat say who ended it and why.')}</p>
        <Field label={t('Reason')} htmlFor="end-reason"><input id="end-reason" value={reason} autoFocus maxLength={300} onChange={e => setReason(e.target.value)} /></Field>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </Modal>
    </>
  )
}

// Share gives an owner a signed link to the session and its recording for someone without an account,
// and revokes every link given before.
function Share({ id }: { id: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const owner = useCan('accounts:write')
  const [link, setLink] = useState<{ url: string; expires_at: string } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  if (!owner || me.kind !== 'person' || !me.features.share_links) return null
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
      confirmLabel: t('Revoke all share links'),
      run: async () => {
        await api.post(path + '/revoke')
        setLink(null)
        toast(t('Share links revoked.'))
      },
    })
  }
  return (
    <>
      <Menu label={t('Share this session')} items={[
        { label: t('Create share link'), onSelect: () => void create() },
        { label: t('Revoke all share links'), danger: true, onSelect: revoke },
      ]} />
      <Modal open={link !== null} title={t('Share link ready')} onClose={() => setLink(null)}
        footer={<button type="button" className="button primary" onClick={() => void copyText(fullURL(link!.url), t('Link copied.'))}><Icon name="copy" size="xs" /><span>{t('Copy link')}</span></button>}>
        <p>{t('Anyone with a share link can view this session and download its recording until the link expires or is revoked.')}</p>
        <input className="mono-input" readOnly value={link ? fullURL(link.url) : ''} onFocus={e => e.currentTarget.select()} aria-label={t('Share link ready')} />
        {link && <p className="muted-text">{t('Until {when}', { when: format.dateTime(link.expires_at) })}</p>}
      </Modal>
      {confirmDialog}
    </>
  )
}

export function SessionPage({ id }: { id: string }) {
  const { t, format } = useI18n()
  const writer = useCan('machines:write')
  const session = useResource<Transcript & { live: boolean }>('/sessions/' + enc(id), { interval: 15_000 })
  const commands = useResource<{ commands: SessionCommand[] }>('/sessions/' + enc(id) + '/commands')
  const transfers = useResource<{ transfers: TransferRecord[] }>('/sessions/' + enc(id) + '/transfers')
  const player = useRef<Player | null>(null)
  const [find, setFind] = useState('')
  const [opened, setOpened] = useState<SessionCommand | null>(null) // the command whose output is open
  const s = session.data
  if (session.error) return <div className="page-stack"><PageHeader title={t('Session')} /><EmptyState icon="search" title={t('There is no session {id} you may see.', { id })}>{errorText(session.error)}</EmptyState></div>
  if (!s) return <div className="page-stack"><PageHeader title={t('Session')} /><p className="muted-text">{t('Loading…')}</p></div>
  const seek = (offset: number) => {
    void player.current?.seek?.(Math.max(0, offset - 0.5))
    player.current?.play?.()
  }
  const replayable = !s.live && s.recording_state !== 'metadata_only' && s.recording_available !== false
  // MongoDB's and Redis's sessions hold commands, not SQL statements
  const sqlEngine = s.database?.kind !== 'mongodb' && s.database?.kind !== 'redis'
  const all = commands.data?.commands ?? []
  const needle = find.trim().toLowerCase()
  const shown = needle ? all.filter(c => c.command.toLowerCase().includes(needle)) : all
  // output is the button that opens a command's output, as Command records does, for one with a record
  const output = (c: SessionCommand) => c.record !== undefined && (
    <button type="button" className="button btn-sm icon-only command-output" onClick={() => setOpened(c)}
      aria-label={t('Output of {command}', { command: c.command })} title={t('Output')}><Icon name="scroll-text" size="xs" /></button>
  )
  // the command as its record has it, for the drawer Command records opens
  const record = (c: SessionCommand): CommandRecord => ({
    seq: c.record ?? 0, time: c.started, session: id, offset: c.offset, actor: c.by ?? s.agent, via: s.via,
    kind: c.kind ?? s.kind, machine: s.machine, account: s.account, command: c.command, exit: c.exit,
    duration_ms: c.exit !== undefined ? c.ms : undefined, database: c.database, database_user: c.database_user, prepared: c.prepared,
  })
  return (
    <div className="page-stack">
      <PageHeader title={s.machine + (s.account ? ' · ' + s.account : '')} subtitle={s.agent + ' · ' + kindText(t, s.kind) + (s.command ? ': ' + s.command : '')}
        badge={s.live ? <span className="pill-status success">{t('Live')}</span> : undefined}
        actions={<>
          {s.live && <a className="button" href={href('/sessions/' + enc(id) + '/live')}><Icon name="eye" size="xs" /><span>{t('Watch live')}</span></a>}
          {s.live && writer && <Terminate id={id} onDone={() => void session.reload()} />}
          {replayable && <a className="button" href={apiURL('/sessions/' + enc(id) + '/recording')} download={id + '.cast'}><Icon name="download" size="xs" /><span>{t('Recording')}</span></a>}
          <Share id={id} />
        </>} />
      <dl className="facts facts-3">
        <div><dt>{t('Started')}</dt><dd>{format.dateTime(s.started)}</dd></div>
        <div><dt>{t('Ended')}</dt><dd>{s.ended ? format.dateTime(s.ended) : '–'}</dd></div>
        <div><dt>{t('Exit status')}</dt><dd>{s.exit ?? '–'}</dd></div>
        <div><dt>{t('Through')}</dt><dd>{s.via}</dd></div>
        {s.protocol === 'telnet' && <div><dt>{t('Protocol')}</dt><dd>Telnet</dd></div>}
        {s.signed_in_as && <div><dt>{t('Signed in by Beacon as')}</dt><dd className="fact-mono">{s.signed_in_as}</dd></div>}
        {s.gateway && <div><dt>{t('Gateway')}</dt><dd><a href={href('/machines/' + enc(s.gateway))}>{s.gateway}</a></dd></div>}
        <div><dt>{t('Bytes in and out')}</dt><dd>{s.bytes_in} / {s.bytes_out}</dd></div>
        {s.stopped && <div><dt>{t('Stopped')}</dt><dd>{s.stopped === 'terminated' ? t('Ended by {who}: {reason}', { who: s.stopped_by ?? '', reason: s.stop_reason ?? '' }) : s.stopped}</dd></div>}
        {s.job && <div><dt>{t('Job')}</dt><dd><a href={href('/jobs/' + enc(s.job))}>{s.job}</a></dd></div>}
        {s.database && (
          <div><dt>{t('Database')}</dt><dd>{databaseText(s.database.kind)}{s.database.name ? ' · ' + t('{database} as {user}', { database: s.database.name, user: s.database.user ?? '' }) : ''}</dd></div>
        )}
        {s.database && (
          <div className="fact-wide"><dt>{sqlEngine ? t('SQL statements') : t('Commands')}</dt><dd>
            {t('{count} recorded', { count: s.database.statements })}
            {s.database.unrecorded && <span className="pill-status warning" title={t('Statements after this point are not recorded.')}>{t('No more recorded: {why}', { why: unrecordedText(t, s.database.unrecorded) })}</span>}
          </dd></div>
        )}
        {(s.participants?.length ?? 0) > 0 && (
          <div><dt>{t('Joined through a share')}</dt><dd>{s.participants!.map((p, i) => (
            <span key={i} className="share-joined" title={format.dateTime(p.joined) + (p.left ? ' – ' + format.dateTime(p.left) : '')}>{p.name} <Tag name={modeText(t, p.mode)} /></span>
          ))}</dd></div>
        )}
      </dl>
      <div className="session-body">
        <div className="session-replay">
          {replayable ? <Replay src={apiURL('/sessions/' + enc(id) + '/recording')} onPlayer={p => {
            player.current = p
            const at = /t=([\d.]+)/.exec(location.hash)
            if (p && at) window.setTimeout(() => seek(Number(at[1])), 600)
          }} />
            : <EmptyState icon="terminal" title={s.live ? t('The session is open: watch it live.') : t('No replay for this session')}>{s.recording_state === 'metadata_only' ? t('Transfers and forwarded ports keep their metadata, not a recording.') : ''}</EmptyState>}
          {s.stdout && <section className="drawer-section"><header><h3>{t('Output')}</h3></header><pre className="mono-block">{s.stdout}</pre></section>}
        </div>
        <aside className="session-side">
          <section className="drawer-section">
            <header>
              <h3>{s.database && sqlEngine ? t('SQL statements') : t('Commands')}</h3>
              {needle && <small className="muted-text">{t('{shown} of {count}', { shown: shown.length, count: all.length })}</small>}
            </header>
            {all.length > 1 && (
              <input className="command-find" type="search" value={find} placeholder={t('Find a command')} aria-label={t('Find a command')} onChange={e => setFind(e.target.value)} />
            )}
            <ol className="command-list">
              {shown.map((c, i) => c.kind === 'sql' ? (
                <li key={i} className="sql">
                  <span className="tag-list">
                    <span className="offset">{format.duration(Math.round(c.offset * 1000))}</span>
                    {c.database && <small className="muted-text">{t('in {database} as {user}', { database: c.database, user: c.database_user ?? '' })}</small>}
                    {c.prepared && <small className="muted-text" title={t('Prepared to run later; its parameters are not recorded.')}>{t('prepared')}</small>}
                  </span>
                  <code className="mono-text">{c.command}</code>
                  {output(c)}
                </li>
              ) : (
                <li key={i}>
                  <button type="button" className="link-button" onClick={() => seek(c.offset)} disabled={!replayable} title={t('Play from here')}>
                    <span className="offset">{format.duration(Math.round(c.offset * 1000))}</span>
                    <code className="mono-text">{c.command}</code>
                  </button>
                  {c.by && <small className="muted-text" title={t('Entered by {name}, who joined through a share', { name: c.by })}>{c.by}</small>}
                  {c.exit !== undefined && <span className={'exit ' + (c.exit === 0 ? 'ok' : 'bad')}>{c.exit}</span>}
                  {output(c)}
                </li>
              ))}
              {commands.data?.commands.length === 0 && <li className="muted-text">{s.database && sqlEngine ? t('No SQL statements recorded.') : t('No commands recorded.')}</li>}
              {all.length > 0 && shown.length === 0 && <li className="muted-text">{t('Nothing matches the search.')}</li>}
            </ol>
          </section>
          {(transfers.data?.transfers.length ?? 0) > 0 && (
            <section className="drawer-section">
              <header><h3>{t('File transfers')}</h3></header>
              <ul className="command-list">
                {transfers.data!.transfers.map(x => <li key={x.seq}><Tag name={x.operation} /> <code className="mono-text">{x.path}</code> <span className="muted-text">{x.result}</span></li>)}
              </ul>
            </section>
          )}
        </aside>
      </div>
      {opened && <CommandDrawer key={opened.record} c={record(opened)} onClose={() => setOpened(null)}
        onPlay={replayable ? () => { setOpened(null); seek(opened.offset) } : undefined} />}
    </div>
  )
}

export function LiveSessionPage({ id }: { id: string }) {
  const { t } = useI18n()
  const writer = useCan('machines:write')
  const session = useResource<Transcript & { live: boolean }>('/sessions/' + enc(id), { interval: 10_000 })
  const [event, setEvent] = useState<TerminalEvent>({ status: 'connecting' })
  const [prefs] = useTerminalPrefs()
  const s = session.data
  const sharer = useMayShare(s)
  return (
    <div className="page-stack live-page">
      <PageHeader title={t('Watching {machine}', { machine: s?.machine ?? '' })} subtitle={s ? s.agent + (s.account ? ' · ' + s.account : '') : undefined}
        badge={<span className={'pill-status ' + (event.status === 'connected' ? 'success' : 'neutral')}>{event.status === 'connected' ? t('Live') : event.status === 'closed' ? t('Ended') : t('Connecting…')}</span>}
        actions={<>
          <a className="button" href={href('/sessions/' + enc(id))}><Icon name="history" size="xs" /><span>{t('Session page')}</span></a>
          {sharer && s && event.status === 'connected' && <ShareControls id={id} owner={s.principal ?? ''} participants={event.participants ?? []} />}
          {writer && s?.live && <Terminate id={id} onDone={() => void session.reload()} />}
        </>} />
      {event.status === 'connected' && (event.participants?.length ?? 0) > 0 && (
        <p className="share-present muted-text"><Icon name="users" size="xs" /> {t('In the session: {names}', { names: (event.participants ?? []).map(p => p.name).join(', ') })}</p>
      )}
      {event.status === 'error' && <div className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{event.error?.text}</span></div>}
      {event.status === 'closed' && <div className="terminal-banner info" role="status"><Icon name="info" size="xs" /><span>{t('The session has ended; its replay is on its page.')}</span></div>}
      <div className="terminal-stage watch">
        <Terminal machine={s?.machine ?? ''} watch={id} csrf={csrf()} fontSize={prefs.font_size || undefined} fontFamily={prefs.font_family} theme={prefs.theme} copyOnSelect={prefs.copy_on_select} label={t('Live view of session {id}', { id })} failedText={t('The session is not open, or you may not watch it.')} onEvent={setEvent} />
      </div>
    </div>
  )
}
