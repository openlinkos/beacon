import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import type { Label, ListMeta, Tone } from './api'
import { APIError, mutate } from './api'
import { CopyBlock, Empty, Loading, Modal, PageHeading, PagerBar, Signal, Tabs } from './components'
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
  lastSession?: string
  lastSessionId?: string
}

type MachinesData = {
  channel: ChannelState
  machines: MachineRow[]
}

type SessionRow = {
  ID: string
  Href: string
  Agent: string
  Via: string
  Machine: string
  MachineHref: string
  Kind: string
  Command: string
  Started: string
  Duration: string
  Exit: string
  Failed: boolean
  Open: boolean
}

type MachineRevision = {
  version: number
  changed_at: string
  changed_by: string
  via: string
  action: string
  restored_from?: number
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
  agent: string
  actorLabel: string
  via: string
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
        inst = lib.create(src, el, { fit: 'both', preload: true, idleTimeLimit: 2, controls: true })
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
  const [createdSetup, setCreatedSetup] = useState<{ name: string; script: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  const ch = data.channel

  function onSearch(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const val = String(new FormData(e.currentTarget).get('q') || '').trim()
    navigate(val ? `/workspace/machines?q=${encodeURIComponent(val)}` : '/workspace/machines')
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

  async function submitAddMachine(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!addModal) return
    setBusy(true)
    setErrMsg('')
    try {
      const payload = addModal.mode === 'connector'
        ? {
            name: addModal.name.trim(),
            address: 'connector',
            user: addModal.user.trim() || 'beacon',
            critical: addModal.critical,
            note: addModal.note.trim(),
            connector_key: addModal.connectorKey.trim(),
          }
        : {
            name: addModal.name.trim(),
            address: addModal.address.trim(),
            user: addModal.user.trim() || 'beacon',
            critical: addModal.critical,
            note: addModal.note.trim(),
          }
      const res = await mutate<{ setupScript?: string; connectorScript?: string }>(
        'POST',
        '/machines',
        csrf,
        payload,
      )
      const script = res.connectorScript || res.setupScript || ''
      setAddModal(null)
      if (script) setCreatedSetup({ name: addModal.name.trim(), script })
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
        badge={
          ch.paused
            ? <Signal tone="danger">{t('sshPausedBanner')}</Signal>
            : undefined
        }
        actions={
          <>
            {ch.enabled && ch.paused && ch.canResume && (
              <button type="button" className="button primary" disabled={busy} onClick={() => void togglePause(false)}>
                <span>{t('resumeSsh')}</span>
              </button>
            )}
            {ch.enabled && !ch.paused && ch.canManage && (
              <button type="button" className="button danger" disabled={busy} onClick={() => void togglePause(true)}>
                <span>{t('pauseSsh')}</span>
              </button>
            )}
            {ch.enabled && ch.canManage && (
              <button
                type="button"
                className="button primary"
                onClick={() => {
                  setErrMsg('')
                  setAddModal({ mode: 'direct', name: '', address: '', user: 'beacon', critical: false, note: '', connectorKey: '' })
                }}
              >
                <Icon name="plus" size="xs" />
                <span>{t('addMachine')}</span>
              </button>
            )}
          </>
        }
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}

      <div className="toolbar-row">
        <form className="search-bar" role="search" onSubmit={onSearch} key={qParam}>
          <div className="search-input-wrap">
            <Icon name="search" size="xs" />
            <input type="search" name="q" defaultValue={qParam} placeholder={t('search')} aria-label={t('search')} />
          </div>
          <button type="submit" className="button">{t('search')}</button>
        </form>
      </div>

      {data.machines.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('address')}</th>
                  <th scope="col">{t('osUser')}</th>
                  <th scope="col">{t('kpiSessionsToday')}</th>
                  <th scope="col">{t('recentSessions')}</th>
                  <th scope="col">{t('actions')}</th>
                </tr>
              </thead>
              <tbody>
                {data.machines.map(m => (
                  <tr key={m.name}>
                    <td>
                      <div className="cell-signals">
                        <Link className="row-title" href={`/workspace/machines/${encodeURIComponent(m.name)}`}>
                          {m.name}
                        </Link>
                        {m.critical && <span className="r-critical">{t('critical')}</span>}
                      </div>
                      {m.note && <span className="row-sub">{m.note}</span>}
                    </td>
                    <td>
                      {m.connector ? (
                        <Signal tone={m.connectorTone || (m.connected ? 'success' : 'warning')}>
                          {m.displayAddress}
                        </Signal>
                      ) : (
                        <code>{m.displayAddress}</code>
                      )}
                    </td>
                    <td><code>{m.user}</code></td>
                    <td>{m.sessions24h}</td>
                    <td className="cell-when">
                      {m.lastSessionId ? (
                        <Link href={`/workspace/sessions/${encodeURIComponent(m.lastSessionId)}`}>
                          {m.lastSession}
                        </Link>
                      ) : (m.lastSession || '—')}
                    </td>
                    <td>
                      <div className="row-btns">
                        {m.canTerminal && (
                          <Link
                            className="button btn-sm primary"
                            href={`/workspace/machines/${encodeURIComponent(m.name)}/terminal`}
                          >
                            <Icon name="terminal" size="xs" />
                            <span>{t('openTerminal')}</span>
                          </Link>
                        )}
                        <Link className="button btn-sm" href={`/workspace/machines/${encodeURIComponent(m.name)}`}>
                          <span>{t('openAlert')}</span>
                        </Link>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : <Empty icon="server">{t('noMachines')}</Empty>}

      {/* Add Machine Modal */}
      <Modal open={!!addModal} title={t('addMachine')} onClose={() => setAddModal(null)}>
        {addModal && (
          <form className="ws-form" onSubmit={e => void submitAddMachine(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('connectionMode')}</span>
              <select
                value={addModal.mode}
                onChange={e => setAddModal({ ...addModal, mode: e.target.value as 'direct' | 'connector' })}
              >
                <option value="direct">{t('modeDirect')}</option>
                <option value="connector">{t('modeConnector')}</option>
              </select>
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input
                  value={addModal.name}
                  onChange={e => setAddModal({ ...addModal, name: e.target.value })}
                  placeholder="hk-edge-01"
                  required
                />
              </label>
              <label className="field">
                <span>{t('osUser')}</span>
                <input
                  value={addModal.user}
                  onChange={e => setAddModal({ ...addModal, user: e.target.value })}
                  placeholder="beacon"
                  required
                />
              </label>
            </div>
            {addModal.mode === 'direct' ? (
              <label className="field">
                <span>{t('address')}</span>
                <input
                  value={addModal.address}
                  onChange={e => setAddModal({ ...addModal, address: e.target.value })}
                  placeholder="203.0.113.10:22"
                  required
                />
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
              <input
                type="checkbox"
                checked={addModal.critical}
                onChange={e => setAddModal({ ...addModal, critical: e.target.checked })}
              />
              <span>{t('critical')}</span>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setAddModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('add')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Setup Script Modal */}
      <Modal open={!!createdSetup} title={t('setupScript')} wide onClose={() => setCreatedSetup(null)}>
        {createdSetup && (
          <div className="ws-form">
            <CopyBlock
              title={createdSetup.name}
              code={createdSetup.script}
              copyLabel={t('copy')}
              copiedLabel={t('copied')}
            />
            <div className="modal-actions">
              <button type="button" className="button primary" onClick={() => setCreatedSetup(null)}>{t('close')}</button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}

export function MachineDetailView({ name, csrf, t }: { name: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<MachineDetailData>(`/machines/${encodeURIComponent(name)}`, rev)

  const [tab, setTab] = useState<'sessions' | 'commands' | 'history'>('sessions')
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

  async function verifySSH() {
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<{ ready: boolean; title: string; detail: string }>(
        'POST',
        `/machines/${encodeURIComponent(name)}/check`,
        csrf,
        { registration: m.registration },
      )
      setCheckResult(res)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function saveEdit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!editModal) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('PATCH', `/machines/${encodeURIComponent(name)}`, csrf, {
        if_version: m.version,
        user: editModal.user.trim(),
        critical: editModal.critical,
        note: editModal.note.trim(),
      })
      setEditModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function repinHostKey() {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', `/machines/${encodeURIComponent(name)}/replace-key`, csrf)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function saveConnectorKey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('PUT', `/machines/${encodeURIComponent(name)}/connector`, csrf, { key: connModal.trim() })
      setConnOpen(false)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function restoreVersion(targetVer: number) {
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', `/machines/${encodeURIComponent(name)}/restore`, csrf, {
        version: targetVer,
        if_version: m.version,
      })
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function removeMachine() {
    setBusy(true)
    try {
      await mutate('DELETE', `/machines/${encodeURIComponent(name)}`, csrf)
      navigate('/workspace/machines')
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={m.name}
        backHref="/workspace/machines"
        backLabel={t('machines')}
        badge={
          <>
            {m.critical && <Signal tone="danger">{t('critical')}</Signal>}
            {m.connector ? (
              <Signal tone={m.connectorTone || (m.connected ? 'success' : 'warning')}>{m.displayAddress}</Signal>
            ) : (
              <Signal tone={m.reachable ? 'success' : 'warning'}>{m.displayAddress}</Signal>
            )}
          </>
        }
        actions={
          <>
            {m.canTerminal && (
              <Link className="button primary" href={`/workspace/machines/${encodeURIComponent(m.name)}/terminal`}>
                <Icon name="terminal" size="xs" />
                <span>{t('openTerminal')}</span>
              </Link>
            )}
            <button type="button" className="button" onClick={() => setCliOpen(true)}>
              <Icon name="key-round" size="xs" />
              <span>{t('cliSsh')}</span>
            </button>
            {data.canCheck && (
              <button type="button" className="button" disabled={busy} onClick={() => void verifySSH()}>
                <Icon name="shield-check" size="xs" />
                <span>{t('checkSsh')}</span>
              </button>
            )}
            {data.setupScript && (
              <button type="button" className="button" onClick={() => setSetupOpen(true)}>
                <span>{t('setupScript')}</span>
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
                  {t('edit')}
                </button>
                {m.connector ? (
                  <button
                    type="button"
                    className="button"
                    onClick={() => {
                      setErrMsg('')
                      setConnModal('')
                      setConnOpen(true)
                    }}
                  >
                    {t('connectorKey')}
                  </button>
                ) : (
                  <button type="button" className="button" disabled={busy} onClick={() => void repinHostKey()}>
                    {t('repinHostKey')}
                  </button>
                )}
                <button type="button" className="button danger" disabled={busy} onClick={() => void removeMachine()}>
                  {t('remove')}
                </button>
              </>
            )}
          </>
        }
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}
      {checkResult && (
        <div className={checkResult.ready ? 'operation-result' : 'operation-error'} role="status">
          <strong>{checkResult.title}</strong>
          {checkResult.detail ? ` — ${checkResult.detail}` : ''}
        </div>
      )}

      <dl className="facts">
        <div><dt>{t('address')}</dt><dd><code>{m.displayAddress}</code></dd></div>
        <div><dt>{t('osUser')}</dt><dd><code>{m.user}</code></dd></div>
        <div><dt>{t('hostKey')}</dt><dd><code>{m.hostKey || '—'}</code></dd></div>
        <div><dt>{t('created')}</dt><dd>{m.added}{m.addedBy ? ` · ${m.addedBy}` : ''}</dd></div>
        {m.note && <div><dt>{t('note')}</dt><dd>{m.note}</dd></div>}
      </dl>

      <Tabs
        active={tab}
        onChange={id => setTab(id as 'sessions' | 'commands' | 'history')}
        tabs={[
          { id: 'sessions', label: t('sessions'), icon: 'terminal', count: data.sessions.length },
          { id: 'commands', label: t('recentCommands'), icon: 'scroll-text', count: data.commands.length },
          { id: 'history', label: t('machineHistory'), icon: 'history', count: data.history?.length || 0 },
        ]}
      />

      {tab === 'sessions' && (
        data.sessions.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('actor')}</th>
                    <th scope="col">{t('kind')}</th>
                    {data.sessionDetails && <th scope="col">{t('command')}</th>}
                    <th scope="col">{t('startedAt')}</th>
                    <th scope="col">{t('duration')}</th>
                    <th scope="col">{t('exitCode')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.sessions.map(s => (
                    <tr key={s.ID}>
                      <td>
                        {s.Href ? <Link className="row-title" href={s.Href}>{s.Agent}</Link> : <strong>{s.Agent}</strong>}
                        <span className="row-sub">{s.Via}</span>
                      </td>
                      <td>{s.Kind}</td>
                      {data.sessionDetails && <td><code>{s.Command || '—'}</code></td>}
                      <td className="cell-when">{s.Started}</td>
                      <td className="cell-when">{s.Duration || '—'}</td>
                      <td><Signal tone={s.Failed ? 'danger' : s.Open ? 'info' : 'success'}>{s.Exit || '—'}</Signal></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="terminal">{t('noSessions')}</Empty>
      )}

      {tab === 'commands' && (
        data.commands.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('time')}</th>
                    <th scope="col">{t('actor')}</th>
                    <th scope="col">{t('command')}</th>
                    <th scope="col">{t('exitCode')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.commands.map((c, idx) => (
                    <tr key={`${c.Href}-${idx}`}>
                      <td className="cell-when"><Link href={c.Href}>{c.At}</Link></td>
                      <td>{c.Agent}</td>
                      <td><code>{c.Command}</code></td>
                      <td><Signal tone={c.Failed ? 'danger' : 'success'}>{c.Exit}{c.Took ? ` (${c.Took})` : ''}</Signal></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="scroll-text">{t('noMatches')}</Empty>
      )}

      {tab === 'history' && (
        data.history?.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('version')}</th>
                    <th scope="col">{t('actor')}</th>
                    <th scope="col">{t('osUser')}</th>
                    <th scope="col">{t('critical')}</th>
                    <th scope="col">{t('note')}</th>
                    {data.canWrite && <th scope="col">{t('actions')}</th>}
                  </tr>
                </thead>
                <tbody>
                  {data.history.map(revRow => (
                    <tr key={revRow.version}>
                      <td><code>#{revRow.version}</code></td>
                      <td>
                        <strong>{revRow.changed_by}</strong>
                        <span className="row-sub">{revRow.changed_at}</span>
                      </td>
                      <td><code>{revRow.user}</code></td>
                      <td>{revRow.critical ? t('yes') : t('no')}</td>
                      <td>{revRow.note || '—'}</td>
                      {data.canWrite && (
                        <td>
                          {revRow.version < m.version ? (
                            <button
                              type="button"
                              className="button btn-sm"
                              disabled={busy}
                              onClick={() => void restoreVersion(revRow.version)}
                            >
                              {t('restoreVersion')}
                            </button>
                          ) : <span className="muted-dash">—</span>}
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="history">{t('noMatches')}</Empty>
      )}

      {/* CLI SSH Modal */}
      <Modal open={cliOpen} title={t('cliSsh')} wide onClose={() => setCliOpen(false)}>
        <div className="ws-form">
          {data.cliCommand && data.cliConfig ? (
            <>
              <CopyBlock title={t('command')} code={data.cliCommand} copyLabel={t('copy')} copiedLabel={t('copied')} />
              <CopyBlock title={t('sshJumpConfig')} code={data.cliConfig} copyLabel={t('copy')} copiedLabel={t('copied')} />
            </>
          ) : (
            <div className="ws-form">
              <Empty icon="key-round">{t('noSshKeys')}</Empty>
              <div className="modal-actions">
                <Link className="button primary" href="/workspace/ssh-keys">{t('addSshKey')}</Link>
              </div>
            </div>
          )}
        </div>
      </Modal>

      {/* Host Trust Setup Script Modal */}
      <Modal open={setupOpen} title={t('setupScript')} wide onClose={() => setSetupOpen(false)}>
        <div className="ws-form">
          <CopyBlock title={m.name} code={data.setupScript} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <div className="modal-actions">
            <button type="button" className="button primary" onClick={() => setSetupOpen(false)}>{t('close')}</button>
          </div>
        </div>
      </Modal>

      {/* Edit Machine Modal */}
      <Modal open={!!editModal} title={t('edit')} onClose={() => setEditModal(null)}>
        {editModal && (
          <form className="ws-form" onSubmit={e => void saveEdit(e)}>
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
              <input
                type="checkbox"
                checked={editModal.critical}
                onChange={e => setEditModal({ ...editModal, critical: e.target.checked })}
              />
              <span>{t('critical')}</span>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setEditModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Rotate Connector Key Modal */}
      <Modal open={connOpen} title={t('connectorKey')} onClose={() => setConnOpen(false)}>
        <form className="ws-form" onSubmit={e => void saveConnectorKey(e)}>
          {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
          <label className="field">
            <span>{t('publicKey')}</span>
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

export function SessionsView({ query, t }: { query: string; t: Label }) {
  const resource = useResource<SessionsListData>('/sessions' + query)
  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  const list = data.list

  function onSearch(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const next = new URLSearchParams(query)
    next.delete('page')
    const val = String(new FormData(e.currentTarget).get('q') || '').trim()
    if (val) next.set('q', val)
    else next.delete('q')
    const qs = next.toString()
    navigate('/workspace/sessions' + (qs ? `?${qs}` : ''))
  }

  return (
    <div className="page-stack">
      <PageHeading title={t('sessions')} />

      <div className="toolbar-row">
        <form className="search-bar" role="search" onSubmit={onSearch} key={list.Query}>
          <div className="search-input-wrap">
            <Icon name="search" size="xs" />
            <input type="search" name="q" defaultValue={list.Query} placeholder={t('search')} aria-label={t('search')} />
          </div>
          <button type="submit" className="button">{t('search')}</button>
        </form>
      </div>

      {list.Facets?.length ? (
        <div className="facet-bar">
          {list.Facets.map(f => (
            <div className="facet-group" key={f.Title}>
              <span className="facet-title">{f.Title}:</span>
              {f.Values.slice(0, 6).map(v => (
                <Link
                  key={v.Href}
                  href={v.Href}
                  className={`facet-chip${v.On ? ' is-active' : ''}`}
                >
                  <span>{v.Label}</span>
                  {v.Count && <span className="facet-count">{v.Count}</span>}
                </Link>
              ))}
            </div>
          ))}
        </div>
      ) : null}

      {list.Tags?.length ? (
        <div className="filter-tags">
          {list.Tags.map(tag => (
            <Link key={tag.Href} href={tag.Href}>{tag.Label} ×</Link>
          ))}
        </div>
      ) : null}

      {data.sessions.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('actor')}</th>
                  <th scope="col">{t('machines')}</th>
                  <th scope="col">{t('kind')}</th>
                  {data.details && <th scope="col">{t('command')}</th>}
                  <th scope="col">{t('startedAt')}</th>
                  <th scope="col">{t('duration')}</th>
                  <th scope="col">{t('exitCode')}</th>
                  <th scope="col">{t('actions')}</th>
                </tr>
              </thead>
              <tbody>
                {data.sessions.map(s => (
                  <tr key={s.ID}>
                    <td>
                      {s.Href ? <Link className="row-title" href={s.Href}>{s.Agent}</Link> : <strong>{s.Agent}</strong>}
                      <span className="row-sub">{s.Via}</span>
                    </td>
                    <td>
                      {s.MachineHref ? <Link href={s.MachineHref}>{s.Machine}</Link> : <code>{s.Machine}</code>}
                    </td>
                    <td>{s.Kind}</td>
                    {data.details && <td><code>{s.Command || '—'}</code></td>}
                    <td className="cell-when">{s.Started}</td>
                    <td className="cell-when">{s.Duration || '—'}</td>
                    <td><Signal tone={s.Failed ? 'danger' : s.Open ? 'info' : 'success'}>{s.Exit || '—'}</Signal></td>
                    <td>
                      {s.Href ? (
                        <Link className="button btn-sm" href={s.Href}>
                          <Icon name="terminal" size="xs" />
                          <span>{t('replay')}</span>
                        </Link>
                      ) : <span className="muted-dash">—</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : <Empty icon="terminal">{t('noSessions')}</Empty>}

      <PagerBar list={list} t={t} />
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
        title={`${p.agent} @ ${p.machine}`}
        backHref="/workspace/sessions"
        backLabel={t('sessions')}
        badge={<Signal tone={p.failed ? 'danger' : p.open ? 'info' : 'success'}>{p.exit || p.kind}</Signal>}
        actions={
          <>
            {p.recordingUrl && (
              <a className="button" href={p.recordingUrl} download={`${p.id}.cast`}>
                <span>{t('downloadCast')}</span>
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
        <div><dt>{p.actorLabel || t('actor')}</dt><dd>{p.agent}</dd></div>
        <div><dt>{t('machines')}</dt><dd><Link href={`/workspace/machines/${encodeURIComponent(p.machine)}`}>{p.machine}</Link></dd></div>
        <div><dt>{t('kind')}</dt><dd>{p.kind} · {p.via}</dd></div>
        <div><dt>{t('startedAt')}</dt><dd>{p.started}</dd></div>
        {p.ended && <div><dt>{t('endedAt')}</dt><dd>{p.ended}</dd></div>}
        {p.duration && <div><dt>{t('duration')}</dt><dd>{p.duration}</dd></div>}
      </dl>

      <section className="panel">
        <div className="panel-head">
          <h2>{t('replay')}</h2>
          <Signal tone={p.recordingState.Tone}>{p.recordingState.Text}</Signal>
        </div>
        {p.recordingUrl ? (
          <SessionPlayer key={p.recordingUrl} src={p.recordingUrl} errorLabel={t('loadError')} />
        ) : (
          <Empty icon="terminal">{p.recordingState.Text}</Empty>
        )}
      </section>

      <section className="panel table-panel">
        <div className="panel-head">
          <h2>{t('transcript')}</h2>
          <Signal tone={p.transcriptState.Tone}>{p.transcriptState.Text}</Signal>
        </div>
        {p.command && (
          <div className="panel-pad">
            <CopyBlock title={t('command')} code={p.command} copyLabel={t('copy')} copiedLabel={t('copied')} />
          </div>
        )}
        {p.commands?.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('command')}</th>
                  <th scope="col">{t('exitCode')}</th>
                  <th scope="col">{t('duration')}</th>
                </tr>
              </thead>
              <tbody>
                {p.commands.map((c, idx) => (
                  <tr key={idx}>
                    <td><code>{c.Command}</code></td>
                    <td><Signal tone={c.Failed ? 'danger' : 'success'}>{c.Exit}</Signal></td>
                    <td className="cell-when">{c.Took || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
        {p.outputs?.map(out => (
          <div className="panel-pad" key={out.K}>
            <CopyBlock title={out.K} code={out.V} copyLabel={t('copy')} copiedLabel={t('copied')} />
          </div>
        ))}
      </section>

      <Modal open={shareOpen} title={t('shareLink')} onClose={() => setShareOpen(false)}>
        <div className="ws-form">
          {sharedLink && (
            <CopyBlock
              title={t('shareLink')}
              label={sharedLink.expires_at}
              code={sharedLink.url}
              copyLabel={t('copy')}
              copiedLabel={t('copied')}
            />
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

export function SSHKeysView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<SSHKeysData>('/ssh-keys', rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [addModal, setAddModal] = useState<{ agent: string; key: string; comment: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  async function submitAddKey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!addModal) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', '/ssh-keys', csrf, {
        agent: addModal.agent,
        key: addModal.key.trim(),
        comment: addModal.comment.trim(),
      })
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

  return (
    <div className="page-stack">
      <PageHeading
        title={t('sshKeys')}
        actions={
          (data.canAddPersonal || data.agentChoices.length > 0) && (
            <button
              type="button"
              className="button primary"
              onClick={() => {
                setErrMsg('')
                setAddModal({
                  agent: data.canAddPersonal ? '' : (data.agentChoices[0] || ''),
                  key: '',
                  comment: '',
                })
              }}
            >
              <Icon name="plus" size="xs" />
              <span>{t('addSshKey')}</span>
            </button>
          )
        }
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}

      <section className="panel table-panel">
        <div className="panel-head">
          <h2>{t('personalSshKeys')}</h2>
        </div>
        {data.personalKeys.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('holder')}</th>
                  <th scope="col">{t('fingerprint')}</th>
                  <th scope="col">{t('note')}</th>
                  <th scope="col">{t('created')}</th>
                  <th scope="col">{t('actions')}</th>
                </tr>
              </thead>
              <tbody>
                {data.personalKeys.map(k => (
                  <tr key={k.fingerprint}>
                    <td><strong>{k.holder}</strong></td>
                    <td><code>{k.fingerprint}</code></td>
                    <td>{k.comment || '—'}</td>
                    <td className="cell-when">{k.added || '—'}</td>
                    <td>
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
        ) : <Empty icon="key-round">{t('noSshKeys')}</Empty>}
      </section>

      <section className="panel table-panel">
        <div className="panel-head">
          <h2>{t('agentSshKeys')}</h2>
        </div>
        {data.agentKeys.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('holder')}</th>
                  <th scope="col">{t('fingerprint')}</th>
                  <th scope="col">{t('note')}</th>
                  <th scope="col">{t('created')}</th>
                  <th scope="col">{t('actions')}</th>
                </tr>
              </thead>
              <tbody>
                {data.agentKeys.map(k => (
                  <tr key={`${k.agent}-${k.fingerprint}`}>
                    <td><strong>{k.holder}</strong></td>
                    <td><code>{k.fingerprint}</code></td>
                    <td>{k.comment || '—'}</td>
                    <td className="cell-when">{k.added || '—'}</td>
                    <td>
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
        ) : <Empty icon="bot">{t('noSshKeys')}</Empty>}
      </section>

      <div className="two-col-grid">
        <section className="panel">
          <div className="panel-head">
            <h2>{t('platformSshCa')}</h2>
            {data.sshAddress && <code className="mono-chip">{data.sshAddress}</code>}
          </div>
          <div className="ws-form">
            {data.hostPublicKey && (
              <CopyBlock
                title={t('hostKey')}
                label={data.hostKeyFP}
                code={data.hostPublicKey}
                copyLabel={t('copy')}
                copiedLabel={t('copied')}
              />
            )}
            {data.caPublicKey && (
              <CopyBlock
                title="TrustedUserCAKeys"
                label={data.caKeyFP}
                code={data.caPublicKey}
                copyLabel={t('copy')}
                copiedLabel={t('copied')}
              />
            )}
          </div>
        </section>

        {data.jumpConfig && (
          <section className="panel">
            <div className="panel-head">
              <h2>{t('sshJumpConfig')}</h2>
            </div>
            <CopyBlock
              title={data.jumpConfigPath}
              code={data.jumpConfig}
              copyLabel={t('copy')}
              copiedLabel={t('copied')}
            />
          </section>
        )}
      </div>

      <Modal open={!!addModal} title={t('addSshKey')} onClose={() => setAddModal(null)}>
        {addModal && (
          <form className="ws-form" onSubmit={e => void submitAddKey(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('holder')}</span>
              <select
                value={addModal.agent}
                onChange={e => setAddModal({ ...addModal, agent: e.target.value })}
              >
                {data.canAddPersonal && <option value="">{t('personalSshKeys')}</option>}
                {data.agentChoices.map(ag => <option key={ag} value={ag}>{`Agent: ${ag}`}</option>)}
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
