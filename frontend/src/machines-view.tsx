import { useEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { Label, ListMeta, Tone } from './api'
import { APIError, mutate } from './api'
import { actorName, CopyBlock, Empty, ListFilters, Loading, Modal, PageHeading, PagerBar, Signal } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

type ChannelState = {
  enabled: boolean
  paused: boolean
  pausedSince?: string
  address?: string
  hostKey?: string
  caKey?: string
  canManage: boolean
  canResume: boolean
}

type LastSession = { id?: string; ago: string; who: string; whoKind?: string; what: string }

type MachineRow = {
  name: string
  address: string
  displayAddress: string
  connector: boolean
  connected: boolean
  connectorTone?: Tone
  user: string
  critical: boolean
  note?: string
  hostKey?: string
  added: string
  addedBy?: string
  version: number
  registration: string
  reachable: boolean
  canTerminal: boolean
  sessions24h: number
  last?: LastSession
}

type MachinesData = {
  channel: ChannelState
  machines: MachineRow[]
}

type SessionRow = {
  id: string
  href?: string
  who: string
  whoKind?: string
  via: string
  machine: string
  what: string
  command?: string
  started: string
  ago: string
  duration?: string
  exit?: string
  failed: boolean
  open: boolean
}

type MachineRevision = {
  version: number
  time: string
  who: string
  via?: string
  change: string
  user: string
  critical: boolean
  note?: string
}

type MachineDetailData = {
  machine: MachineRow
  canWrite: boolean
  canCheck: boolean
  hasPersonalKey: boolean
  cliCommand: string
  cliConfig: string
  setupScript: string
  sessionDetails: boolean
  sessions: SessionRow[]
  commands: { At: string; Agent: string; Command: string; Exit: string; Took?: string; Failed: boolean; Href: string }[]
  history: MachineRevision[] | null
}

type SessionsListData = {
  sessions: SessionRow[]
  details: boolean
  list: ListMeta
}

type SessionDetailData = {
  id: string
  heading: string
  agent: string
  whoKind?: string
  via: string
  recordingNote?: string
  recordingReadNote?: string
  transcriptNote?: string
  machine: string
  kind: string
  command: string
  started: string
  ended: string
  duration: string
  exit: string
  failed: boolean
  open: boolean
  commands: { Command: string; Exit: string; Took: string; Failed: boolean }[] | null
  outputs: { K: string; V: string }[] | null
  recordingUrl: string
  recordingState: { Text: string; Tone: Tone }
  transcriptState: { Text: string; Tone: Tone }
  canShare: boolean
}

type SSHKeyRow = {
  holder: string
  agent?: string
  owner?: string
  kind: string
  fingerprint: string
  comment?: string
  key: string
  added?: string
  canRemove: boolean
}

type SSHKeysData = {
  canAddPersonal: boolean
  personalKeys: SSHKeyRow[]
  agentKeys: SSHKeyRow[]
  agentChoices: string[]
  sshAddress: string
  hostPublicKey: string
  hostKeyFP: string
  caPublicKey: string
  caKeyFP: string
  jumpConfig: string
  jumpConfigPath: string
}

type ReplayPlayer = { dispose?: () => void; addEventListener?: (event: string, listener: () => void) => void }
type ReplayLibrary = { create: (src: string, el: HTMLElement, options: object) => ReplayPlayer }
let playerLibPromise: Promise<ReplayLibrary> | undefined

function loadAsciinema(): Promise<ReplayLibrary> {
  if (playerLibPromise) return playerLibPromise
  playerLibPromise = new Promise((resolve, reject) => {
    const css = document.createElement('link')
    css.rel = 'stylesheet'
    css.href = '/static/asciinema-player.css'
    document.head.append(css)
    const script = document.createElement('script')
    script.src = '/static/asciinema-player.min.js'
    script.onload = () => {
      const player = (window as unknown as { AsciinemaPlayer?: ReplayLibrary }).AsciinemaPlayer
      if (player) resolve(player)
      else reject(new Error('player load failed'))
    }
    script.onerror = () => reject(new Error('player load failed'))
    document.head.append(script)
  })
  return playerLibPromise
}

function SessionPlayer({ src, errorLabel }: { src: string; errorLabel: string }) {
  const containerRef = useRef<HTMLDivElement>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    let disposed = false
    let inst: ReplayPlayer | undefined
    const el = containerRef.current
    loadAsciinema()
      .then(lib => {
        if (disposed || !el) return
        // fit: 'width' sizes the player to the page; 'both' needs a container of fixed height and draws nothing here
        inst = lib.create(src, el, { fit: 'width', preload: true, idleTimeLimit: 2, controls: true, poster: 'npt:0:1' })
        inst.addEventListener?.('error', () => { if (!disposed) setFailed(true) })
      })
      .catch(() => { if (!disposed) setFailed(true) })
    return () => {
      disposed = true
      inst?.dispose?.()
      el?.replaceChildren()
    }
  }, [src])

  return (
    <div className="replay-theatre">
      <div className="replay-chrome" aria-hidden="true">
        <span /><span /><span />
      </div>
      <div className="replay" ref={containerRef} />
      {failed && <p className="operation-error" role="alert">{errorLabel}</p>}
    </div>
  )
}

// ---- Shared pieces

function Section({ title, actions, help, children }: { title: string; actions?: ReactNode; help?: ReactNode; children: ReactNode }) {
  return (
    <section className="page-section">
      <div className="section-heading">
        <h2>{title}</h2>
        {actions && <div className="row-btns">{actions}</div>}
      </div>
      {help && <p className="field-help">{help}</p>}
      {children}
    </section>
  )
}

// CriticalMark is the mark of a critical machine: only those who name it reach it. It is not an alert's
// severity, so it reads "critical machine" in its own colour.
function CriticalMark({ t }: { t: Label }) {
  return (
    <span className="machine-mark" title={t('criticalMachine')}>
      <Icon name="lock" size="xs" />
      <span>{t('criticalMark')}</span>
    </span>
  )
}

function WhoKind({ kind, t }: { kind?: string; t: Label }) {
  if (kind === 'agent') return <span className="who-kind">{t('agentWord')}</span>
  if (kind === 'token') return <span className="who-kind">{t('tokenWord')}</span>
  return null
}

function sessionTone(s: { failed: boolean; open: boolean }): Tone {
  return s.failed ? 'danger' : s.open ? 'info' : 'success'
}

function SessionsTable({ rows, showMachine, details, t }: { rows: SessionRow[]; showMachine: boolean; details: boolean; t: Label }) {
  return (
    <div className="panel table-panel">
      <div className="table-scroll">
        <table className="resource-table">
          <thead>
            <tr>
              <th scope="col">{t('startedAt')}</th>
              <th scope="col">{t('who')}</th>
              {showMachine && <th scope="col">{t('machine')}</th>}
              <th scope="col">{t('what')}</th>
              <th scope="col">{t('duration')}</th>
              <th scope="col">{t('result')}</th>
              {details && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
            </tr>
          </thead>
          <tbody>
            {rows.map(s => (
              <tr key={s.id}>
                <td className="cell-when" title={s.ago}>{s.started}</td>
                <td className="cell-nowrap">
                  <span className="who-line"><strong>{s.who}</strong><WhoKind kind={s.whoKind} t={t} /></span>
                  <span className="row-sub">{s.via}</span>
                </td>
                {showMachine && (
                  <td className="cell-nowrap">
                    <Link href={`/workspace/machines/${encodeURIComponent(s.machine)}`}>{s.machine}</Link>
                  </td>
                )}
                <td className="cell-text">
                  <span>{s.what}</span>
                  {s.command && <code className="row-code">{s.command}</code>}
                </td>
                <td className="cell-when">{s.duration || '—'}</td>
                <td className="cell-nowrap"><Signal tone={sessionTone(s)}>{s.open ? t('sessionOpen') : s.exit || '—'}</Signal></td>
                {details && (
                  <td className="cell-actions">
                    {s.href && (
                      <Link className="button btn-sm" href={s.href}>
                        <Icon name="play" size="xs" />
                        <span>{t('replay')}</span>
                      </Link>
                    )}
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

// ---- Machines

export function MachinesView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const qParam = params.get('q') || ''
  const [rev, setRev] = useState(0)
  const resource = useResource<MachinesData>('/machines' + (qParam ? `?q=${encodeURIComponent(qParam)}` : ''), rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [addModal, setAddModal] = useState<{
    mode: 'direct' | 'connector'
    name: string
    address: string
    user: string
    critical: boolean
    note: string
    connectorKey: string
  } | null>(null)
  const [createdSetup, setCreatedSetup] = useState<{ name: string; script: string; connector: boolean } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  const ch = data.channel
  const searchList: ListMeta = {
    Path: '/workspace/machines', Query: qParam, SearchHint: '', On: qParam ? 1 : 0,
    Hidden: [], Tags: null, Facets: null, Pager: { Summary: '', Prev: '', Next: '' }, Empty: '',
  }

  async function togglePause(pause: boolean) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', pause ? '/ssh/pause' : '/ssh/resume', csrf)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  function openAdd() {
    setErrMsg('')
    setAddModal({ mode: 'direct', name: '', address: '', user: 'beacon', critical: false, note: '', connectorKey: '' })
  }

  async function submitAddMachine(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!addModal) return
    setBusy(true)
    setErrMsg('')
    try {
      const common = {
        name: addModal.name.trim(),
        user: addModal.user.trim() || 'beacon',
        critical: addModal.critical,
        note: addModal.note.trim(),
      }
      const payload = addModal.mode === 'connector'
        ? { ...common, address: 'connector', connector_key: addModal.connectorKey.trim() }
        : { ...common, address: addModal.address.trim() }
      const res = await mutate<{ setupScript?: string; connectorScript?: string }>('POST', '/machines', csrf, payload)
      const script = res.connectorScript || res.setupScript || ''
      setAddModal(null)
      if (script) setCreatedSetup({ name: addModal.name.trim(), script, connector: Boolean(res.connectorScript) })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={t('machines')}
        badge={ch.paused ? <Signal tone="danger">{t('sshPausedBanner')}</Signal> : undefined}
        actions={
          <>
            {ch.enabled && ch.paused && ch.canResume && (
              <button type="button" className="button primary" disabled={busy} onClick={() => void togglePause(false)}>
                <Icon name="play" size="xs" />
                <span>{t('resumeAgents')}</span>
              </button>
            )}
            {ch.enabled && !ch.paused && ch.canManage && (
              <button type="button" className="button danger" disabled={busy} title={t('pauseHint')} onClick={() => void togglePause(true)}>
                <Icon name="pause" size="xs" />
                <span>{t('pauseAgents')}</span>
              </button>
            )}
            {ch.enabled && ch.canManage && (data.machines.length > 0 || qParam !== '') && (
              <button type="button" className={ch.paused ? 'button' : 'button primary'} onClick={openAdd}>
                <Icon name="plus" size="xs" />
                <span>{t('addMachine')}</span>
              </button>
            )}
          </>
        }
      />

      {ch.paused && <p className="page-note">{ch.pausedSince ? `${t('pausedNote')} · ${ch.pausedSince}` : t('pausedNote')}</p>}
      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}

      {!ch.enabled ? (
        <Empty icon="server">{t('sshOff')}</Empty>
      ) : (
        <>
          {(data.machines.length > 0 || qParam) && <ListFilters list={searchList} t={t} />}
          {data.machines.length ? (
            <div className="panel table-panel">
              <div className="table-scroll">
                <table className="resource-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('name')}</th>
                      <th scope="col">{t('address')}</th>
                      <th scope="col">{t('osUser')}</th>
                      <th scope="col">{t('sessions24h')}</th>
                      <th scope="col">{t('lastSession')}</th>
                      <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.machines.map(m => (
                      <tr key={m.name}>
                        <td>
                          <div className="cell-signals">
                            <Link className="row-title" href={`/workspace/machines/${encodeURIComponent(m.name)}`}>{m.name}</Link>
                            {m.critical && <CriticalMark t={t} />}
                          </div>
                          {m.note && <span className="row-sub">{m.note}</span>}
                        </td>
                        <td className="cell-nowrap">
                          {m.connector
                            ? <Signal tone={m.connectorTone || (m.connected ? 'success' : 'warning')}>{m.displayAddress}</Signal>
                            : <code>{m.displayAddress}</code>}
                        </td>
                        <td><code>{m.user}</code></td>
                        <td className="cell-num">{m.sessions24h}</td>
                        <td className="cell-nowrap">
                          {m.last ? (
                            <>
                              {m.last.id
                                ? <Link href={`/workspace/sessions/${encodeURIComponent(m.last.id)}`}>{m.last.ago}</Link>
                                : <span>{m.last.ago}</span>}
                              <span className="row-sub who-line">
                                <span>{m.last.who}</span>
                                <WhoKind kind={m.last.whoKind} t={t} />
                                <span>· {m.last.what}</span>
                              </span>
                            </>
                          ) : <span className="muted-dash">—</span>}
                        </td>
                        <td className="cell-actions">
                          <div className="row-btns">
                            {m.canTerminal && (
                              <Link className="button btn-sm primary" href={`/workspace/machines/${encodeURIComponent(m.name)}/terminal`}>
                                <Icon name="terminal" size="xs" />
                                <span>{t('browserTerminal')}</span>
                              </Link>
                            )}
                            <Link className="button btn-sm" href={`/workspace/machines/${encodeURIComponent(m.name)}`}>
                              {t('details')}
                            </Link>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          ) : qParam ? (
            <Empty icon="search">{t('noMatches')}</Empty>
          ) : (
            <div className="empty-action">
              <Empty icon="server">{t('machinesEmpty')}</Empty>
              {ch.canManage && (
                <button type="button" className="button primary" onClick={openAdd}>
                  <Icon name="plus" size="xs" />
                  <span>{t('addMachine')}</span>
                </button>
              )}
            </div>
          )}
        </>
      )}

      <Modal open={!!addModal} title={t('addMachine')} onClose={() => setAddModal(null)}>
        {addModal && (
          <form className="ws-form" onSubmit={e => void submitAddMachine(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <fieldset className="choice-list">
              <legend>{t('howToConnect')}</legend>
              <label className="choice">
                <input type="radio" name="mode" checked={addModal.mode === 'direct'} onChange={() => setAddModal({ ...addModal, mode: 'direct' })} />
                <span>{t('modeDirectText')}</span>
              </label>
              <label className="choice">
                <input type="radio" name="mode" checked={addModal.mode === 'connector'} onChange={() => setAddModal({ ...addModal, mode: 'connector' })} />
                <span>{t('modeConnectorText')}</span>
              </label>
            </fieldset>
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input value={addModal.name} onChange={e => setAddModal({ ...addModal, name: e.target.value })} placeholder="edge-la" required />
              </label>
              <label className="field">
                <span>{t('osUser')}</span>
                <input value={addModal.user} onChange={e => setAddModal({ ...addModal, user: e.target.value })} placeholder="beacon" required />
              </label>
            </div>
            {addModal.mode === 'direct' ? (
              <label className="field">
                <span>{t('address')}</span>
                <input value={addModal.address} onChange={e => setAddModal({ ...addModal, address: e.target.value })} placeholder="203.0.113.10:22" required />
              </label>
            ) : (
              <label className="field">
                <span>{t('connectorKey')}</span>
                <textarea
                  rows={3}
                  value={addModal.connectorKey}
                  onChange={e => setAddModal({ ...addModal, connectorKey: e.target.value })}
                  placeholder="ssh-ed25519 AAAA..."
                  spellCheck={false}
                  required
                />
              </label>
            )}
            <label className="field">
              <span>{t('note')}</span>
              <input value={addModal.note} onChange={e => setAddModal({ ...addModal, note: e.target.value })} />
            </label>
            <label className="choice">
              <input type="checkbox" checked={addModal.critical} onChange={e => setAddModal({ ...addModal, critical: e.target.checked })} />
              <span>{t('criticalMachine')}</span>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setAddModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('add')}</button>
            </div>
          </form>
        )}
      </Modal>

      <Modal open={!!createdSetup} title={createdSetup?.connector ? t('connectMachine') : t('trustBeacon')} wide onClose={() => setCreatedSetup(null)}>
        {createdSetup && (
          <div className="ws-form">
            <p className="field-help">{t('setupHelp')}</p>
            <CopyBlock title={createdSetup.name} code={createdSetup.script} copyLabel={t('copy')} copiedLabel={t('copied')} />
            <div className="modal-actions">
              <button type="button" className="button primary" onClick={() => setCreatedSetup(null)}>{t('close')}</button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}

// ---- One machine: summary, then its sessions, recent commands and settings history, one under another

export function MachineDetailView({ name, csrf, t }: { name: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<MachineDetailData>(`/machines/${encodeURIComponent(name)}`, rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [checkResult, setCheckResult] = useState<{ ready: boolean; title: string; detail: string } | null>(null)
  const [cliOpen, setCliOpen] = useState(false)
  const [setupOpen, setSetupOpen] = useState(false)
  const [editModal, setEditModal] = useState<{ user: string; critical: boolean; note: string } | null>(null)
  const [connModal, setConnModal] = useState('')
  const [connOpen, setConnOpen] = useState(false)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  const m = data.machine
  const sessionsHref = `/workspace/sessions?machine=${encodeURIComponent(m.name)}`

  async function run(action: () => Promise<void>) {
    setBusy(true)
    setErrMsg('')
    try {
      await action()
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  const verifySSH = () => run(async () => {
    const res = await mutate<{ ready: boolean; title: string; detail: string }>(
      'POST', `/machines/${encodeURIComponent(name)}/check`, csrf, { registration: m.registration },
    )
    setCheckResult(res)
  })

  const repinHostKey = () => run(async () => {
    await mutate('POST', `/machines/${encodeURIComponent(name)}/replace-key`, csrf)
    setRev(n => n + 1)
  })

  const restoreVersion = (version: number) => run(async () => {
    await mutate('POST', `/machines/${encodeURIComponent(name)}/restore`, csrf, { version, if_version: m.version })
    setRev(n => n + 1)
  })

  const removeMachine = () => {
    if (!window.confirm(t('removeMachineConfirm').replace('{name}', m.name))) return
    void run(async () => {
      await mutate('DELETE', `/machines/${encodeURIComponent(name)}`, csrf)
      navigate('/workspace/machines')
    })
  }

  function saveEdit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!editModal) return
    void run(async () => {
      await mutate('PATCH', `/machines/${encodeURIComponent(name)}`, csrf, {
        if_version: m.version,
        user: editModal.user.trim(),
        critical: editModal.critical,
        note: editModal.note.trim(),
      })
      setEditModal(null)
      setRev(n => n + 1)
    })
  }

  function saveConnectorKey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    void run(async () => {
      await mutate('PUT', `/machines/${encodeURIComponent(name)}/connector`, csrf, { key: connModal.trim() })
      setConnOpen(false)
      setRev(n => n + 1)
    })
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={m.name}
        backHref="/workspace/machines"
        backLabel={t('machines')}
        badge={
          <>
            {m.critical && <CriticalMark t={t} />}
            <Signal tone={m.connector ? (m.connectorTone || (m.connected ? 'success' : 'warning')) : (m.reachable ? 'success' : 'warning')}>
              {m.displayAddress}
            </Signal>
          </>
        }
        actions={
          <>
            {m.canTerminal && (
              <Link className="button primary" href={`/workspace/machines/${encodeURIComponent(m.name)}/terminal`}>
                <Icon name="terminal" size="xs" />
                <span>{t('browserTerminal')}</span>
              </Link>
            )}
            <button type="button" className="button" onClick={() => setCliOpen(true)}>
              <Icon name="key-round" size="xs" />
              <span>{t('useOwnSsh')}</span>
            </button>
            {data.canCheck && (
              <button type="button" className="button" disabled={busy} onClick={() => void verifySSH()}>
                <Icon name="shield-check" size="xs" />
                <span>{t('checkSsh')}</span>
              </button>
            )}
            {data.canWrite && (
              <>
                <button
                  type="button"
                  className="button"
                  onClick={() => {
                    setErrMsg('')
                    setEditModal({ user: m.user, critical: m.critical, note: m.note || '' })
                  }}
                >
                  <Icon name="edit" size="xs" />
                  <span>{t('edit')}</span>
                </button>
                <button type="button" className="button danger" disabled={busy} onClick={removeMachine}>
                  {t('remove')}
                </button>
              </>
            )}
          </>
        }
      />

      {errMsg && !editModal && !connOpen && <div className="operation-error" role="alert">{errMsg}</div>}
      {checkResult && (
        <div className={checkResult.ready ? 'operation-result' : 'operation-error'} role="status">
          <strong>{checkResult.title}</strong>
          {checkResult.detail ? ` — ${checkResult.detail}` : ''}
        </div>
      )}

      <dl className="facts">
        <div>
          <dt>{t('address')}</dt>
          <dd>{m.connector ? m.displayAddress : <code>{m.displayAddress}</code>}</dd>
          {m.connector && data.canWrite && (
            <button type="button" className="link-btn fact-action" onClick={() => { setErrMsg(''); setConnModal(''); setConnOpen(true) }}>
              {t('replaceConnectorKey')}
            </button>
          )}
        </div>
        <div>
          <dt>{t('osUser')}</dt>
          <dd><code>{m.user}</code></dd>
          {data.setupScript && (
            <button type="button" className="link-btn fact-action" onClick={() => setSetupOpen(true)}>{t('trustBeacon')}</button>
          )}
        </div>
        <div className="fact-wide">
          <dt>{t('hostKey')}</dt>
          <dd className="fact-mono">{m.hostKey || '—'}</dd>
          {!m.connector && data.canWrite && (
            <button type="button" className="link-btn fact-action" disabled={busy} onClick={() => void repinHostKey()}>{t('repinHostKey')}</button>
          )}
        </div>
        <div>
          <dt>{t('added')}</dt>
          <dd>{m.added}</dd>
          {m.addedBy && <span className="fact-sub">{actorName(m.addedBy, t)}</span>}
        </div>
        {m.note && <div><dt>{t('note')}</dt><dd>{m.note}</dd></div>}
      </dl>

      <Section
        title={t('sessions')}
        actions={data.sessions.length > 0 && (
          <Link className="text-action" href={sessionsHref}>
            <span>{t('allSessionsHere')}</span>
            <Icon name="chevron-right" size="xs" />
          </Link>
        )}
      >
        {data.sessions.length
          ? <SessionsTable rows={data.sessions.slice(0, 10)} showMachine={false} details={data.sessionDetails} t={t} />
          : <Empty icon="terminal">{t('machineNoSessions')}</Empty>}
      </Section>

      {data.sessionDetails && (
        <Section title={t('recentCommands')}>
          {data.commands.length ? (
            <div className="panel table-panel">
              <div className="table-scroll">
                <table className="resource-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('time')}</th>
                      <th scope="col">{t('who')}</th>
                      <th scope="col">{t('command')}</th>
                      <th scope="col">{t('result')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.commands.map((c, idx) => (
                      <tr key={`${c.Href}-${idx}`}>
                        <td className="cell-when"><Link href={c.Href}>{c.At}</Link></td>
                        <td className="cell-nowrap">{c.Agent}</td>
                        <td className="cell-text"><code>{c.Command}</code></td>
                        <td className="cell-nowrap">
                          <Signal tone={c.Failed ? 'danger' : 'success'}>{c.Exit || '—'}</Signal>
                          {c.Took && <span className="row-sub">{c.Took}</span>}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          ) : <Empty icon="scroll-text">{t('noCommands')}</Empty>}
        </Section>
      )}

      <Section title={t('machineHistory')}>
        {data.history?.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('version')}</th>
                    <th scope="col">{t('whatChanged')}</th>
                    <th scope="col">{t('who')}</th>
                    <th scope="col">{t('osUser')}</th>
                    <th scope="col">{t('criticalMachineCol')}</th>
                    <th scope="col">{t('note')}</th>
                    {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
                  </tr>
                </thead>
                <tbody>
                  {data.history.map(row => (
                    <tr key={row.version}>
                      <td className="cell-nowrap">
                        <strong>{t('versionN').replace('{n}', String(row.version))}</strong>
                        {row.version === m.version && <span className="row-sub">{t('currentVersion')}</span>}
                      </td>
                      <td className="cell-nowrap">{row.change}</td>
                      <td className="cell-nowrap">
                        <strong>{actorName(row.who, t)}</strong>
                        <span className="row-sub">{row.time}</span>
                      </td>
                      <td><code>{row.user}</code></td>
                      <td>{row.critical ? t('yes') : t('no')}</td>
                      <td className="cell-text">{row.note || '—'}</td>
                      {data.canWrite && (
                        <td className="cell-actions">
                          {row.version < m.version && (
                            <button type="button" className="button btn-sm" disabled={busy} onClick={() => void restoreVersion(row.version)}>
                              {t('restoreVersion')}
                            </button>
                          )}
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="history">{t('noMatches')}</Empty>}
      </Section>

      <Modal open={cliOpen} title={t('useOwnSsh')} wide onClose={() => setCliOpen(false)}>
        <div className="ws-form">
          {data.cliCommand && data.cliConfig ? (
            <>
              <CopyBlock title={t('command')} code={data.cliCommand} copyLabel={t('copy')} copiedLabel={t('copied')} />
              <CopyBlock title={t('localSshConfig')} code={data.cliConfig} copyLabel={t('copy')} copiedLabel={t('copied')} />
            </>
          ) : (
            <>
              <p className="field-help">{t('noOwnKey')}</p>
              <div className="modal-actions">
                <Link className="button primary" href="/workspace/ssh-keys">{t('addSshKey')}</Link>
              </div>
            </>
          )}
        </div>
      </Modal>

      <Modal open={setupOpen} title={t('trustBeacon')} wide onClose={() => setSetupOpen(false)}>
        <div className="ws-form">
          <p className="field-help">{t('setupHelp')}</p>
          <CopyBlock title={m.name} code={data.setupScript} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <div className="modal-actions">
            <button type="button" className="button primary" onClick={() => setSetupOpen(false)}>{t('close')}</button>
          </div>
        </div>
      </Modal>

      <Modal open={!!editModal} title={t('machineSettings')} onClose={() => setEditModal(null)}>
        {editModal && (
          <form className="ws-form" onSubmit={saveEdit}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('osUser')}</span>
              <input value={editModal.user} onChange={e => setEditModal({ ...editModal, user: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('note')}</span>
              <input value={editModal.note} onChange={e => setEditModal({ ...editModal, note: e.target.value })} />
            </label>
            <label className="choice">
              <input type="checkbox" checked={editModal.critical} onChange={e => setEditModal({ ...editModal, critical: e.target.checked })} />
              <span>{t('criticalMachine')}</span>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setEditModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      <Modal open={connOpen} title={t('replaceConnectorKey')} onClose={() => setConnOpen(false)}>
        <form className="ws-form" onSubmit={saveConnectorKey}>
          {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
          <label className="field">
            <span>{t('connectorKey')}</span>
            <textarea
              rows={3}
              value={connModal}
              onChange={e => setConnModal(e.target.value)}
              placeholder="ssh-ed25519 AAAA..."
              spellCheck={false}
              required
            />
          </label>
          <div className="modal-actions">
            <button type="button" className="button" onClick={() => setConnOpen(false)}>{t('cancel')}</button>
            <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
          </div>
        </form>
      </Modal>
    </div>
  )
}

// ---- Sessions

export function SessionsView({ query, t }: { query: string; t: Label }) {
  const resource = useResource<SessionsListData>('/sessions' + query)
  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  return (
    <div className="page-stack">
      <PageHeading title={t('sessions')} />
      {(data.sessions.length > 0 || data.list.On > 0) && <ListFilters list={data.list} t={t} />}
      {data.sessions.length
        ? <SessionsTable rows={data.sessions} showMachine details={data.details} t={t} />
        : <Empty icon="terminal">{data.list.On ? t('noMatches') : t('sessionsEmpty')}</Empty>}
      <PagerBar list={data.list} t={t} />
    </div>
  )
}

export function SessionDetailView({ id, csrf, t }: { id: string; csrf: string; t: Label }) {
  const resource = useResource<SessionDetailData>(`/sessions/${encodeURIComponent(id)}`)
  const [shareOpen, setShareOpen] = useState(false)
  const [sharedLink, setSharedLink] = useState<{ url: string; expires_at: string } | null>(null)
  const [busy, setBusy] = useState(false)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const p = resource.data
  if (!p) return <Loading t={t} />

  async function createShare() {
    setBusy(true)
    try {
      const res = await mutate<{ url: string; expires_at: string }>('POST', `/sessions/${encodeURIComponent(id)}/share-links`, csrf)
      setSharedLink(res)
    } finally {
      setBusy(false)
    }
  }

  async function revokeShares() {
    setBusy(true)
    try {
      await mutate('DELETE', `/sessions/${encodeURIComponent(id)}/share-links`, csrf)
      setSharedLink(null)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={p.heading || `${p.agent} @ ${p.machine}`}
        backHref="/workspace/sessions"
        backLabel={t('sessions')}
        badge={<Signal tone={sessionTone(p)}>{p.open ? t('sessionOpen') : p.exit || p.kind}</Signal>}
        actions={
          <>
            {p.recordingUrl && (
              <a className="button" href={p.recordingUrl} download={`${p.id}.cast`}>
                <Icon name="download" size="xs" />
                <span>{t('downloadRecording')}</span>
              </a>
            )}
            {p.canShare && (
              <button type="button" className="button" onClick={() => setShareOpen(true)}>
                <Icon name="external-link" size="xs" />
                <span>{t('shareLink')}</span>
              </button>
            )}
          </>
        }
      />

      <dl className="facts">
        <div>
          <dt>{t('who')}</dt>
          <dd className="who-line">{p.agent}<WhoKind kind={p.whoKind} t={t} /></dd>
        </div>
        <div><dt>{t('machine')}</dt><dd><Link href={`/workspace/machines/${encodeURIComponent(p.machine)}`}>{p.machine}</Link></dd></div>
        <div><dt>{t('what')}</dt><dd>{p.kind}</dd></div>
        <div><dt>{t('viaWord')}</dt><dd>{p.via}</dd></div>
        <div><dt>{t('startedAt')}</dt><dd>{p.started}</dd></div>
        <div>
          <dt>{t('endedAt')}</dt>
          <dd>{p.ended || t('sessionOpen')}</dd>
          {p.duration && <span className="fact-sub">{`${t('duration')} ${p.duration}`}</span>}
        </div>
      </dl>

      <Section
        title={t('recording')}
        actions={<Signal tone={p.recordingState.Tone}>{p.recordingState.Text}</Signal>}
        help={p.recordingNote}
      >
        {p.recordingUrl
          ? <SessionPlayer key={p.recordingUrl} src={p.recordingUrl} errorLabel={t('loadError')} />
          : <Empty icon="terminal">{p.recordingReadNote || p.recordingState.Text}</Empty>}
      </Section>

      <Section
        title={t('transcript')}
        actions={<Signal tone={p.transcriptState.Tone}>{p.transcriptState.Text}</Signal>}
        help={p.transcriptNote}
      >
        {p.command && <CopyBlock title={t('command')} code={p.command} copyLabel={t('copy')} copiedLabel={t('copied')} />}
        {p.commands?.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('command')}</th>
                    <th scope="col">{t('result')}</th>
                    <th scope="col">{t('duration')}</th>
                  </tr>
                </thead>
                <tbody>
                  {p.commands.map((c, idx) => (
                    <tr key={idx}>
                      <td className="cell-text"><code>{c.Command}</code></td>
                      <td className="cell-nowrap"><Signal tone={c.Failed ? 'danger' : 'success'}>{c.Exit || '—'}</Signal></td>
                      <td className="cell-when">{c.Took || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : null}
        {p.outputs?.map(out => (
          <CopyBlock key={out.K} title={out.K} code={out.V} copyLabel={t('copy')} copiedLabel={t('copied')} />
        ))}
        {!p.command && !p.commands?.length && !p.outputs?.length && <Empty icon="scroll-text">{p.transcriptState.Text}</Empty>}
      </Section>

      <Modal open={shareOpen} title={t('shareLink')} onClose={() => setShareOpen(false)}>
        <div className="ws-form">
          {sharedLink && (
            <CopyBlock title={t('shareLink')} label={sharedLink.expires_at} code={sharedLink.url} copyLabel={t('copy')} copiedLabel={t('copied')} />
          )}
          <div className="modal-actions">
            <button type="button" className="button danger" disabled={busy} onClick={() => void revokeShares()}>
              {t('revokeShareLinks')}
            </button>
            <button type="button" className="button primary" disabled={busy} onClick={() => void createShare()}>
              {t('createShareLink')}
            </button>
          </div>
        </div>
      </Modal>
    </div>
  )
}

// ---- SSH keys: yours, your agents', and what makes ssh and machines trust Beacon

// knownHostsLine is the line ~/.ssh/known_hosts needs for Beacon at address (host:port).
function knownHostsLine(address: string, key: string): string {
  const match = /^(.*):(\d+)$/.exec(address)
  if (!match) return `${address} ${key}`
  if (match[2] === '22') return `${match[1]} ${key}`
  return `[${match[1]}]:${match[2]} ${key}`
}

export function SSHKeysView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<SSHKeysData>('/ssh-keys', rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [addModal, setAddModal] = useState<{ agent: string; key: string; comment: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  function openAdd(agent: string) {
    setErrMsg('')
    setAddModal({ agent, key: '', comment: '' })
  }

  async function submitAddKey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!addModal) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', '/ssh-keys', csrf, { agent: addModal.agent, key: addModal.key.trim(), comment: addModal.comment.trim() })
      setAddModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function removeKey(fp: string, agent?: string) {
    setBusy(true)
    setErrMsg('')
    try {
      const qs = new URLSearchParams({ fingerprint: fp })
      if (agent) qs.set('agent', agent)
      await mutate('DELETE', `/ssh-keys?${qs.toString()}`, csrf)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  // With no key of one's own the empty list offers to add one; otherwise the heading does.
  const canAddAny = data.canAddPersonal || data.agentChoices.length > 0
  const offerInList = data.canAddPersonal && data.personalKeys.length === 0

  return (
    <div className="page-stack">
      <PageHeading
        title={t('sshKeys')}
        actions={canAddAny && !offerInList && (
          <button type="button" className="button primary" onClick={() => openAdd(data.canAddPersonal ? '' : data.agentChoices[0] || '')}>
            <Icon name="plus" size="xs" />
            <span>{t('addSshKey')}</span>
          </button>
        )}
      />

      {errMsg && !addModal && <div className="operation-error" role="alert">{errMsg}</div>}

      <Section title={t('personalSshKeys')}>
        {data.personalKeys.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('fingerprint')}</th>
                    <th scope="col">{t('note')}</th>
                    <th scope="col">{t('added')}</th>
                    <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>
                  </tr>
                </thead>
                <tbody>
                  {data.personalKeys.map(k => (
                    <tr key={k.fingerprint}>
                      <td><code>{k.fingerprint}</code></td>
                      <td>{k.comment || '—'}</td>
                      <td className="cell-when">{k.added || '—'}</td>
                      <td className="cell-actions">
                        {k.canRemove && (
                          <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void removeKey(k.fingerprint)}>
                            {t('remove')}
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : (
          <div className="empty-action">
            <Empty icon="key-round">{t('personalKeysEmpty')}</Empty>
            {offerInList && (
              <button type="button" className="button primary" onClick={() => openAdd('')}>
                <Icon name="plus" size="xs" />
                <span>{t('addSshKey')}</span>
              </button>
            )}
          </div>
        )}
      </Section>

      <Section title={t('agentSshKeys')}>
        {data.agentKeys.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('agentWord')}</th>
                    <th scope="col">{t('fingerprint')}</th>
                    <th scope="col">{t('note')}</th>
                    <th scope="col">{t('added')}</th>
                    <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>
                  </tr>
                </thead>
                <tbody>
                  {data.agentKeys.map(k => (
                    <tr key={`${k.agent}-${k.fingerprint}`}>
                      <td className="cell-nowrap">
                        {k.agent ? <Link className="row-title" href={`/workspace/agents/${encodeURIComponent(k.agent)}`}>{k.agent}</Link> : <strong>{k.holder}</strong>}
                        {k.owner && <span className="row-sub">{k.owner}</span>}
                      </td>
                      <td><code>{k.fingerprint}</code></td>
                      <td>{k.comment || '—'}</td>
                      <td className="cell-when">{k.added || '—'}</td>
                      <td className="cell-actions">
                        {k.canRemove && (
                          <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void removeKey(k.fingerprint, k.agent)}>
                            {t('remove')}
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="bot">{t('agentKeysEmpty')}</Empty>}
      </Section>

      {data.hostPublicKey && (
        <Section
          title={t('trustBeaconLocal')}
          help={data.sshAddress
            ? t('trustBeaconLocalHelp').replace('{address}', data.sshAddress)
            : <>{t('sshAddressMissing')} <Link href="/workspace/settings#ssh">{t('settings')}</Link></>}
        >
          <CopyBlock
            title={data.sshAddress ? '~/.ssh/known_hosts' : t('hostKey')}
            label={data.hostKeyFP}
            code={data.sshAddress ? knownHostsLine(data.sshAddress, data.hostPublicKey) : data.hostPublicKey}
            copyLabel={t('copy')}
            copiedLabel={t('copied')}
          />
        </Section>
      )}

      {data.caPublicKey && (
        <Section title={t('trustBeaconMachines')} help={t('trustBeaconMachinesHelp')}>
          <CopyBlock title="TrustedUserCAKeys" label={data.caKeyFP} code={data.caPublicKey} copyLabel={t('copy')} copiedLabel={t('copied')} />
        </Section>
      )}

      {data.jumpConfig && (
        <Section title={t('localSshConfig')} help={t('localSshConfigHelp').replaceAll('{path}', data.jumpConfigPath)}>
          <CopyBlock title={data.jumpConfigPath} code={data.jumpConfig} copyLabel={t('copy')} copiedLabel={t('copied')} />
        </Section>
      )}

      <Modal open={!!addModal} title={t('addSshKey')} onClose={() => setAddModal(null)}>
        {addModal && (
          <form className="ws-form" onSubmit={e => void submitAddKey(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('keyFor')}</span>
              <select value={addModal.agent} onChange={e => setAddModal({ ...addModal, agent: e.target.value })}>
                {data.canAddPersonal && <option value="">{t('forMe')}</option>}
                {data.agentChoices.map(ag => <option key={ag} value={ag}>{`${t('agentWord')} ${ag}`}</option>)}
              </select>
            </label>
            <label className="field">
              <span>{t('publicKey')}</span>
              <textarea
                rows={4}
                value={addModal.key}
                onChange={e => setAddModal({ ...addModal, key: e.target.value })}
                placeholder="ssh-ed25519 AAAA..."
                spellCheck={false}
                required
              />
              <small className="field-help">{t('publicKeyHint')}</small>
            </label>
            <label className="field">
              <span>{t('note')}</span>
              <input value={addModal.comment} onChange={e => setAddModal({ ...addModal, comment: e.target.value })} />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setAddModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('add')}</button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}
