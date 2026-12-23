// Quick command and sending a file, as JumpServer's: the machines ticked at the left, what to do at the
// right, and each machine's answer in the output under it as it comes. The page keeps what was run, so that it can be
// changed and run again; the address keeps the run (?job=ID), so that a reload, or Run again in the history,
// brings it back with its command and machines. ?machines=a,b ticks machines to begin with.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, ensureOK, errorText } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { useI18n } from '../../lib/i18n'
import { setQuery, useQueryParam } from '../../lib/router'
import { useMe } from '../../lib/session'
import { Card, EmptyState, PageHeader, useOpen } from '../../ui'
import { MachinePicker, machinesOf, useJobMachines } from './job-machines'
import type { Picked } from './job-machines'
import { Outcome, outcomeOf, RunResults, stopRun, useMayStop, useRun } from './job-runs'
import { JobForm } from './saved-jobs'
import type { Job, Machine } from './types'

const MaxFile = 64 << 20

// useDesk is what both pages keep: the machines ticked, the account, and the run in the address. fill puts
// a run opened from its address back in the fields.
function useDesk(files: boolean, fill: (j: Job) => void) {
  const all = useJobMachines(files)
  const id = useQueryParam('job')
  const asked = useQueryParam('machines')
  const [picked, setPicked] = useState<Picked>(() => ({ machines: asked.split(',').filter(Boolean), groups: [] }))
  const [account, setAccount] = useState('')
  const [started, setStarted] = useState<Job>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const run = useRun(id, started)
  const filled = useRef('')
  const names = useMemo(() => [...new Set([...machinesOf(picked, all.machines ?? [], all.groups)])], [picked, all.machines, all.groups])

  const found = run.data
  useEffect(() => {
    if (!found || filled.current === found.id || !!found.file !== files) return
    filled.current = found.id
    setPicked({ machines: found.results.map(r => r.machine), groups: [] })
    const accounts = new Set(found.results.map(r => r.account).filter(Boolean))
    setAccount(accounts.size === 1 ? [...accounts][0]! : '')
    fill(found)
  }, [found?.id])

  async function start(go: () => Promise<Job>) {
    setBusy(true)
    setError('')
    try {
      const j = await go()
      filled.current = j.id // the fields already say it
      setStarted(j)
      setQuery({ job: j.id, machines: null })
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return { all, picked, setPicked, names, account, setAccount, run: found && !!found.file === files ? found : undefined, error: error || (run.error && !found ? errorText(run.error) : ''), setError, busy, start }
}

type Desk = ReturnType<typeof useDesk>

// AccountInput names the account on each machine, offering those the person may use on the machines ticked.
function AccountInput({ desk }: { desk: Desk }) {
  const { t } = useI18n()
  const accounts = [...new Set((desk.all.machines ?? []).filter(m => desk.names.length === 0 || desk.names.includes(m.name)).flatMap((m: Machine) => m.access.map(a => a.account)))].sort()
  return (
    <label className="job-field"><span>{t('Account')}</span>
      <input list="job-accounts" value={desk.account} spellCheck={false} autoComplete="off" placeholder={t('Default')} onChange={e => desk.setAccount(e.target.value.trim())} />
      <datalist id="job-accounts">{accounts.map(a => <option key={a} value={a} />)}</datalist>
    </label>
  )
}

// JobDesk is the page of both: the machines, the controls over what is run (children), and the run.
function JobDesk({ title, action, icon, ready, desk, controls, children, onSubmit, tools }: {
  title: string
  action: string
  icon: string
  ready: boolean
  desk: Desk
  controls: ReactNode
  tools?: ReactNode
  children: ReactNode
  onSubmit: () => void
}) {
  const { t, format } = useI18n()
  const mayStop = useMayStop()
  const { run } = desk
  const going = run?.state === 'running'
  const can = ready && desk.names.length > 0 && !desk.busy && !going
  if (desk.all.machines?.length === 0) {
    return <div className="page-stack"><PageHeader title={title} /><EmptyState icon="server" title={t('No usable machine')} /></div>
  }
  return (
    <div className="with-side">
      <aside className="side-list job-machines" aria-label={t('Machines')}>
        {desk.all.machines && <MachinePicker machines={desk.all.machines} groups={desk.all.groups} value={desk.picked} onChange={desk.setPicked} />}
      </aside>
      <div className="page-stack">
        <PageHeader title={title} actions={tools} />
        <form className="card job-desk" data-free="" onSubmit={(e: FormEvent) => { e.preventDefault(); if (can) onSubmit() }}
          onKeyDown={e => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && can) { e.preventDefault(); onSubmit() } }}>
          <div className="job-bar">
            <button type="submit" className="button primary" disabled={!can}><Icon name={icon} size="xs" /><span>{action}</span></button>
            <button type="button" className="button" disabled={!run || !mayStop(run)} onClick={() => run && void stopRun(t, run.id)}><Icon name="x" size="xs" /><span>{t('Stop')}</span></button>
            {controls}
          </div>
          {children}
        </form>
        {(desk.error || desk.all.error) && <p className="operation-error" role="alert">{desk.error || errorText(desk.all.error)}</p>}
        <Card title={t('Result')} actions={run && <><Outcome of={outcomeOf(run)} /><time dateTime={run.created} title={format.dateTime(run.created)}>{format.relative(run.created)}</time></>}>
          {run ? <RunResults key={run.id} run={run} /> : <EmptyState icon="terminal" title={t('Not run yet')} />}
        </Card>
      </div>
    </div>
  )
}

export function QuickCommandPage() {
  const { t } = useI18n()
  const me = useMe()
  const [command, setCommand] = useState('')
  const [cwd, setCwd] = useState('')
  const [timeout, setTimeoutSecs] = useState(120)
  const [saving, toggleSaving, closeSaving] = useOpen()
  const desk = useDesk(false, j => { setCommand(j.command); setCwd(j.cwd ?? ''); setTimeoutSecs(j.timeout || 120) })
  return (
    <>
      <JobDesk title={t('Quick command')} action={t('Run')} icon="play" ready={command.trim() !== '' && timeout > 0} desk={desk}
        onSubmit={() => void desk.start(() => api.post<Job>('/jobs', { command, machines: desk.names, account: desk.account || undefined, cwd: cwd || undefined, timeout }))}
        tools={me.kind === 'person' && <button type="button" className="button" aria-expanded={saving !== null} disabled={!saving && !command.trim()} onClick={() => toggleSaving()}><Icon name="calendar-clock" size="xs" /><span>{t('Save as job')}</span></button>}
        controls={<>
          <AccountInput desk={desk} />
          <label className="job-field"><span>{t('Working directory')}</span><input className="mono-input" value={cwd} spellCheck={false} placeholder="~" onChange={e => setCwd(e.target.value.trim())} /></label>
          <label className="job-field job-timeout"><span>{t('Timeout (seconds)')}</span><input type="number" min={1} max={600} required value={timeout || ''} onChange={e => setTimeoutSecs(Number(e.target.value))} /></label>
        </>}>
        <textarea className="mono-textarea job-command" rows={6} value={command} autoFocus spellCheck={false} aria-label={t('Command')} placeholder="df -h" onChange={e => setCommand(e.target.value)} />
      </JobDesk>
      {saving && <JobForm from={{ command, cwd, timeout, account: desk.account, ...desk.picked }} onClose={closeSaving} onSaved={closeSaving} />}
    </>
  )
}

export function SendFilePage() {
  const { t } = useI18n()
  const [file, setFile] = useState<File | null>(null)
  const [target, setTarget] = useState('/tmp/')
  const [dragging, setDragging] = useState(false)
  const desk = useDesk(true, j => setTarget(j.file!.path))
  const tooLarge = !!file && file.size > MaxFile
  const send = async (f: File) => {
    const r = await fetch(apiURL('/jobs/files', { path: target, name: f.name, machines: desk.names.join(','), account: desk.account }), {
      method: 'POST', body: f, credentials: 'same-origin', headers: { 'X-CSRF-Token': csrf(), 'Content-Type': 'application/octet-stream' },
    })
    await ensureOK(r)
    return await r.json() as Job
  }
  return (
    <JobDesk title={t('Send a file')} action={t('Send file')} icon="upload" ready={!!file && !tooLarge && target.startsWith('/')} desk={desk}
      onSubmit={() => void desk.start(() => send(file!))}
      controls={<>
        <AccountInput desk={desk} />
        <label className="job-field job-path"><span>{t('Path on each machine')}</span>
          <input className="mono-input" value={target} required spellCheck={false} placeholder="/tmp/" onChange={e => setTarget(e.target.value.trim())} />
        </label>
      </>}>
      <label className="job-drop" data-dragging={dragging || undefined} data-chosen={file ? true : undefined}
        onDragOver={e => { e.preventDefault(); setDragging(true) }} onDragLeave={() => setDragging(false)}
        onDrop={e => { e.preventDefault(); setDragging(false); if (e.dataTransfer.files[0]) setFile(e.dataTransfer.files[0]) }}>
        <Icon name={file ? 'file-text' : 'upload'} size="sm" />
        <span>{file ? file.name : t('Choose a file, or drop it here')}</span>
        <small className={tooLarge ? 'exit bad' : 'muted-text'}>{file && !tooLarge ? bytesText(file.size) : t('At most 64 MiB')}</small>
        <input type="file" className="sr-only" aria-label={t('File')} onChange={e => { const f = e.target.files?.[0]; if (f) setFile(f) }} />
      </label>
      {file && target.endsWith('/') && <p className="job-where"><code>{target + file.name}</code></p>}
    </JobDesk>
  )
}
