// Machines' collectors (beacon-probe on a machine): the state each is in, as the machines' list and a machine's
// page show it; installing, upgrading and removing them for the machines chosen, each a job whose outcome is said
// per machine when it ends; and the collection configuration, a dialog for the default, a machine group or a
// machine: how often, which plugins, which processes, which security events, with its history.
import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { refusal } from '../../lib/refusals'
import { msg, useI18n } from '../../lib/i18n'
import { percentText, toneOf } from '../../lib/metrics'
import { DataTable, Dialog, Field, Fold, Moment, SkeletonRows, Who, toast } from '../../ui'
import type { Column, MenuItem } from '../../ui'
import type { ConfirmRequest } from '../../ui/Modal'
import { enc } from './types'
import type { Collector, Job, Machine } from './types'

type T = (text: string, vars?: Record<string, string | number>) => string

const states: Record<Collector['state'], { word: string; tone: string }> = {
  reporting: { word: msg('Reporting now'), tone: 'success' },
  silent: { word: msg('No reports'), tone: 'danger' },
  installing: { word: msg('Installing'), tone: 'warning' },
  none: { word: msg('Not installed'), tone: 'neutral' },
}

// collectorWord is a collector's state in a word.
export const collectorWord = (t: T, c?: Collector) => t(states[c?.state ?? 'none'].word)

// CollectorState is a collector's state as a dot and a word, with its version beside it where there is room.
export function CollectorState({ c, version }: { c?: Collector; version?: boolean }) {
  const { t, format } = useI18n()
  const s = states[c?.state ?? 'none']
  if (!c || c.state === 'none') return <span className="muted-text">{t(s.word)}</span>
  const title = c.last_seen ? t('Last reported {when}', { when: format.relative(c.last_seen) }) : undefined
  return (
    <span className="collector-cell" data-version={version && c.version ? 'true' : undefined}>
      <span className={'pill-status ' + s.tone} title={title}>{c.pending === 'remove' ? t('Removing') : t(s.word)}</span>
      {version && c.version && <small>{c.version}</small>}
    </span>
  )
}

// Share is a percentage in a list's cell, in the state's colour once it is high; nothing while the collector says
// nothing.
export function Share({ value, critical }: { value?: number | null; critical?: boolean }) {
  if (value === undefined || value === null) return <span className="muted-text">–</span>
  return <span className="metric-figure" data-tone={toneOf(value, critical)}>{percentText(value)}</span>
}

type Action = 'install' | 'upgrade' | 'remove'

// followJob waits for a job to end, asking every two seconds for at most a quarter of an hour.
async function followJob(id: string): Promise<Job> {
  for (let i = 0; i < 450; i++) {
    const job = await api.get<Job>('/jobs/' + enc(id))
    if (job.state !== 'running') return job
    await new Promise(r => setTimeout(r, 2000))
  }
  return api.get<Job>('/jobs/' + enc(id))
}

const well = (state: string) => state === 'ok' || state === 'done'

// reportJob says what came of a collector job: how many machines it was done on, and each one it was not, with why.
function reportJob(t: T, action: Action, job: Job) {
  const failed = job.results.filter(r => !well(r.state))
  const done = job.results.length - failed.length
  if (done > 0) {
    toast(action === 'remove' ? t('Collector removed from {count} machines', { count: done })
      : action === 'upgrade' ? t('Collector upgraded on {count} machines', { count: done })
        : t('Collector installed on {count} machines', { count: done }))
  }
  if (failed.length > 0) {
    toast(t('{failed} of {count} machines did not finish: {why}', {
      failed: failed.length, count: job.results.length,
      why: failed.map(r => r.machine + ' (' + refusal(0, r.code ?? '', r.error ?? r.state) + ')').join(t(', ')),
    }), 'danger')
  }
}

// useCollectorActions installs, upgrades and removes the collectors of machines: each asks first, starts its job,
// and says each machine's outcome when the job ends. changed is called when it starts and when it ends, for the
// list to read the states again.
export function useCollectorActions(confirm: (request: ConfirmRequest) => void, changed: () => void | Promise<void>) {
  const { t } = useI18n()
  function run(action: Action, machines: Machine[], clear?: () => void) {
    // install is for the machines without a collector, upgrade and remove for those with one
    const has = (m: Machine) => !!m.collector && m.collector.state !== 'none'
    const names = machines.filter(m => m.protocol !== 'telnet' && (action === 'install' ? !has(m) : has(m))).map(m => m.name)
    if (names.length === 0) {
      toast(action === 'install' ? t('The machines chosen have a collector already') : t('The machines chosen have no collector'), 'info')
      return
    }
    const one = names.length === 1
    const root = t('It runs as root on each machine, or with sudo without a password.')
    confirm({
      title: action === 'remove'
        ? (one ? t('Remove the collector of {name}?', { name: names[0] }) : t('Remove the collector of {count} machines?', { count: names.length }))
        : action === 'upgrade'
          ? (one ? t('Upgrade the collector of {name}?', { name: names[0] }) : t('Upgrade the collector of {count} machines?', { count: names.length }))
          : (one ? t('Install the collector on {name}?', { name: names[0] }) : t('Install the collector on {count} machines?', { count: names.length })),
      consequence: action === 'remove' ? t('Their metrics stop, and what was collected stays.') : root,
      confirmLabel: action === 'remove' ? t('Remove collector') : action === 'upgrade' ? t('Upgrade collector') : t('Install collector'),
      danger: action === 'remove',
      run: async () => {
        const job = await api.post<Job>('/machines/collectors', { action: action === 'remove' ? 'remove' : 'install', machines: names })
        clear?.()
        toast(t('Started on {count} machines', { count: names.length }), 'info')
        void changed()
        void followJob(job.id).then(j => { reportJob(t, action, j); void changed() }, err => toast(errorText(err), 'danger'))
      },
    })
  }
  const items = (machines: Machine[], clear?: () => void): MenuItem[] => [
    { label: t('Install collector'), icon: 'download', onSelect: () => run('install', machines, clear) },
    { label: t('Upgrade collector'), icon: 'refresh-cw', onSelect: () => run('upgrade', machines, clear) },
    { label: t('Remove collector'), icon: 'trash', danger: true, onSelect: () => run('remove', machines, clear) },
  ]
  return { run, items }
}

// ---- the collection configuration

export type Collection = {
  interval_seconds: number
  plugins?: Record<string, boolean>
  processes?: { name: string; comm?: string; cmdline?: string }[]
  security?: { logins?: boolean; processes?: boolean; ports?: boolean; files?: string[] }
}
type Scope = 'default' | 'group' | 'machine'
type View = { scope: Scope; name?: string; override: Collection | null; in_force: { collection: Collection; scope: Scope; name?: string } }
type Change = { version: number; time: string; actor: string; via?: string; before?: Collection; after?: Collection }

// The plugins in the order they are shown, each with what it collects.
const plugins: [string, string][] = [
  ['cpu', 'CPU'], ['memory', msg('Memory')], ['filesystem', msg('Filesystems')], ['disk', msg('Disks')], ['network', msg('Network')],
  ['pressure', msg('Pressure')], ['time', msg('Clock')], ['filefd', msg('File descriptors')], ['vmstat', msg('Paging')],
  ['netstat', msg('TCP counters')], ['sockstat', msg('Sockets')], ['conntrack', msg('Connection tracking')], ['stat', msg('Context switches')],
  ['processes', msg('Processes')], ['systemd', msg('systemd units')],
]
const events: ['logins' | 'processes' | 'ports', string][] = [['logins', msg('Logins')], ['processes', msg('Process starts')], ['ports', msg('Listening ports')]]

// factsOf is a configuration as lines a person compares, for what a change in the history set.
function factsOf(t: T, c: Collection | undefined, seconds: (n: number) => string): Record<string, string> {
  if (!c) return {}
  return {
    [t('Collection interval')]: seconds(c.interval_seconds),
    [t('Collector plugins')]: plugins.filter(([key]) => c.plugins?.[key]).map(([key]) => key).join(', '),
    [t('Followed processes')]: (c.processes ?? []).map(p => p.name).join(', '),
    [t('Security events')]: events.filter(([key]) => c.security?.[key]).map(([, name]) => t(name)).join(t(', ')),
    [t('Watched paths')]: (c.security?.files ?? []).join(', '),
  }
}

// CollectionDialog shows and sets the collection configuration of all machines (the default), of a machine group
// or of a machine. A group's and a machine's show what is in force for them, say where it comes from, and become
// an override of their own when saved; Use the default takes the override away.
export function CollectionDialog({ scope, name, of, editable, onClose }: {
  scope: Scope
  name?: string // the group's ID or the machine's name
  of?: string // how the group is called
  editable: boolean
  onClose: () => void
}) {
  const { t, format } = useI18n()
  const path = scope === 'default' ? '/collection' : scope === 'group' ? '/machine-groups/' + enc(name!) + '/collection' : '/machines/' + enc(name!) + '/collection'
  const view = useResource<View>(path)
  const history = useResource<{ changes: Change[] }>(path + '/history')
  const [draft, setDraft] = useState<Collection | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const shown = view.data ? view.data.override ?? view.data.in_force.collection : null
  useEffect(() => { if (shown && !draft) setDraft(structuredClone(shown)) }, [shown])
  const seconds = (n: number) => format.duration(n * 1000)
  const c = draft
  const set = (patch: Partial<Collection>) => setDraft(d => (d ? { ...d, ...patch } : d))
  const own = scope !== 'default' && !!view.data?.override
  const from = view.data?.in_force
  // where what is in force comes from, for a group or a machine without its own
  const inherits = scope === 'default' || !from ? '' : own
    ? (scope === 'machine' ? t('This machine has its own configuration') : t('This machine group has its own configuration'))
    : from.scope === 'group' && from.name !== name ? t('Inherited from the machine group {name}', { name: from.name ?? '' }) : t('Inherited from the default')

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!c) return
    setBusy(true)
    setError('')
    try {
      const sent: Collection = {
        ...c,
        processes: (c.processes ?? []).filter(p => p.name.trim()).map(p => ({ name: p.name.trim(), comm: p.comm?.trim() || undefined, cmdline: p.cmdline?.trim() || undefined })),
        security: { ...c.security, files: (c.security?.files ?? []).map(f => f.trim()).filter(Boolean) },
      }
      const saved = await api.put<View>(path, sent)
      view.setData(saved)
      setDraft(structuredClone(saved.override ?? saved.in_force.collection))
      toast(t('Collection configuration saved'))
      await history.reload()
      onClose()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  async function reset() {
    setBusy(true)
    setError('')
    try {
      const saved = await api.del<View>(path)
      view.setData(saved)
      setDraft(structuredClone(saved.override ?? saved.in_force.collection))
      toast(scope === 'default' ? t('Built-in configuration restored') : t('The default is used again'))
      await history.reload()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  async function restore(to: Collection) {
    try {
      const saved = await api.put<View>(path, to)
      view.setData(saved)
      setDraft(structuredClone(saved.override ?? saved.in_force.collection))
      toast(t('Collection configuration saved'))
      await history.reload()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  const changes = history.data?.changes ?? []
  const columns: Column<Change>[] = [
    { key: 'what', header: t('Change'), primary: true, sortable: false, render: r => <span>{!r.after ? t('Override removed') : !r.before ? t('Configuration set') : t('Configuration changed')}</span> },
    { key: 'actor', header: t('Done by'), sortable: false, render: r => (r.actor ? <Who name={r.actor} /> : null) },
    { key: 'time', header: t('Time'), sortable: false, render: r => <Moment at={r.time} /> },
    {
      key: 'restore', header: '', align: 'end', width: '96px', sortable: false, className: 'row-does',
      render: (r) => (editable && r.after && r !== changes[0] ? <button type="button" className="button btn-sm" onClick={() => void restore(r.after!)}>{t('Restore')}</button> : null),
    },
  ]
  const diff = (r: Change) => {
    const was = factsOf(t, r.before, seconds)
    const now = factsOf(t, r.after, seconds)
    return [...new Set([...Object.keys(was), ...Object.keys(now)])].filter(k => was[k] !== now[k]).map(k => ({ what: k, from: r.before ? was[k] : undefined, to: now[k] }))
  }

  return (
    <Dialog title={t('Collection configuration')} subtitle={scope === 'default' ? undefined : of ?? name} wide onClose={onClose}
      footer={editable && c && <>
        {own && <button type="button" className="button" disabled={busy} onClick={() => void reset()}>{t('Use the default')}</button>}
        {scope === 'default' && <button type="button" className="button" disabled={busy} onClick={() => void reset()}>{t('Restore built-in')}</button>}
        <button type="submit" form="collection-form" className="button primary" disabled={busy}>{t('Save')}</button>
      </>}>
      {!c && (view.error ? <p className="operation-error" role="alert">{errorText(view.error)}</p> : <SkeletonRows rows={6} />)}
      {c && (
        <form id="collection-form" className="ws-form collection-form" onSubmit={e => void save(e)}>
          {inherits && <p className="collection-from" data-own={own ? 'true' : undefined}><Icon name={own ? 'sliders' : 'corner-down-left'} size="xs" />{inherits}</p>}
          <fieldset disabled={!editable || busy} className="collection-fields">
            <Field label={t('Collection interval')} htmlFor="collection-interval" help={t('From 5 to 300 seconds.')}>
              <input id="collection-interval" type="number" min={5} max={300} step={1} required className="input-short" value={c.interval_seconds}
                onChange={e => set({ interval_seconds: Number(e.target.value) })} />
            </Field>
            <Group title={t('Collector plugins')}>
              <div className="switch-grid">
                {plugins.map(([key, label]) => (
                  <Switch key={key} label={t(label)} note={key} on={c.plugins?.[key] ?? false} onChange={on => set({ plugins: { ...c.plugins, [key]: on } })} />
                ))}
              </div>
            </Group>
            <Group title={t('Processes')}>
              <div className="row-editor">
                {(c.processes ?? []).map((p, i) => {
                  const change = (patch: Partial<typeof p>) => set({ processes: c.processes!.map((x, k) => (k === i ? { ...x, ...patch } : x)) })
                  return (
                    <div key={i} className="row-editor-row">
                      <input aria-label={t('Name')} value={p.name} placeholder="nginx" spellCheck={false} onChange={e => change({ name: e.target.value })} />
                      <input aria-label={t('Executable')} value={p.comm ?? ''} placeholder={t('Executable')} spellCheck={false} onChange={e => change({ comm: e.target.value })} />
                      <input aria-label={t('Command line part')} value={p.cmdline ?? ''} placeholder={t('Command line part')} spellCheck={false} onChange={e => change({ cmdline: e.target.value })} />
                      <button type="button" className="button btn-sm icon-only" aria-label={t('Remove {name}', { name: p.name })} onClick={() => set({ processes: c.processes!.filter((_, k) => k !== i) })}><Icon name="x" size="xs" /></button>
                    </div>
                  )
                })}
                <button type="button" className="button btn-sm" onClick={() => set({ processes: [...(c.processes ?? []), { name: '' }] })}><Icon name="plus" size="xs" /><span>{t('Add process')}</span></button>
              </div>
            </Group>
            <Group title={t('Security events')}>
              <div className="switch-grid">
                {events.map(([key, label]) => (
                  <Switch key={key} label={t(label)} on={c.security?.[key] ?? false} onChange={on => set({ security: { ...c.security, [key]: on } })} />
                ))}
              </div>
              <Field label={t('Watched paths')}>
                <div className="row-editor">
                  {(c.security?.files ?? []).map((f, i) => (
                    <div key={i} className="row-editor-row" data-one="true">
                      <input aria-label={t('Path')} value={f} placeholder="/etc/passwd" spellCheck={false} className="mono-text"
                        onChange={e => set({ security: { ...c.security, files: c.security!.files!.map((x, k) => (k === i ? e.target.value : x)) } })} />
                      <button type="button" className="button btn-sm icon-only" aria-label={t('Remove {name}', { name: f })} onClick={() => set({ security: { ...c.security, files: c.security!.files!.filter((_, k) => k !== i) } })}><Icon name="x" size="xs" /></button>
                    </div>
                  ))}
                  <button type="button" className="button btn-sm" onClick={() => set({ security: { ...c.security, files: [...(c.security?.files ?? []), ''] } })}><Icon name="plus" size="xs" /><span>{t('Add path')}</span></button>
                </div>
              </Field>
            </Group>
          </fieldset>
          {error && <p className="operation-error" role="alert">{error}</p>}
        </form>
      )}
      {c && (
        <Fold title={t('History')} count={history.data ? changes.length : undefined}>
          <DataTable label={t('History')} rows={history.data ? changes : undefined} loading={history.loading} error={history.error && errorText(history.error)} columns={columns}
            rowKey={r => String(r.version)} search={false} pageSize={10}
            expand={r => (
              <dl className="facts">
                {diff(r).map(d => <div key={d.what}><dt>{d.what}</dt><dd>{d.from !== undefined && <><del>{d.from || t('None')}</del> → </>}{d.to || t('None')}</dd></div>)}
              </dl>
            )} />
        </Fold>
      )}
    </Dialog>
  )
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return <section className="collection-group"><h3>{title}</h3>{children}</section>
}

// Switch turns one thing on or off: its name, what it is called in the configuration, and the switch.
function Switch({ label, note, on, onChange }: { label: string; note?: string; on: boolean; onChange: (on: boolean) => void }) {
  return (
    <label className="switch-line">
      <input type="checkbox" role="switch" checked={on} onChange={e => onChange(e.target.checked)} />
      <span>{label}</span>
      {note && note.toLowerCase() !== label.toLowerCase() && <code>{note}</code>}
    </label>
  )
}
