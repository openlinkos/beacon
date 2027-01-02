// The exceptions of the security events' detections, which are settings of this function: the sources a login may
// come from, the processes left out, the ports a machine may listen on (the settings' section security), and which
// of the five detections raise an alert (own_alerts_off in the section alerting). They are a dialog of the security
// events' page, for whoever may change the system's settings. An unfolded event adds the one source, process or port
// it names, after saying what will be added.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { can, useMe } from '../../lib/session'
import { Dialog, toast, useConfirm } from '../../ui'
import type { Section } from '../platform/settings-form'
import { everyMachine, excepted, exceptionOf, securityPatch, withException } from './security-event'
import type { Security, SecurityEvent } from './security-event'
import { detections, detectionText } from './security-events'

export type Exceptions = {
  may: boolean // whoever is signed in may change them
  ready: boolean // they are read
  version: number
  security: Security
  off: string[] // the detections that raise no alert
  reload: () => Promise<void>
}

// useExceptions reads the exceptions, for whoever may change them (on: false reads nothing, for a list that was given
// them).
export function useExceptions(on = true): Exceptions {
  const me = useMe()
  const may = me.features.settings && can(me, 'accounts:write') && can(me, 'config:write') && (me.kind === 'token' || me.admin)
  const security = useResource<Section>(on && may ? '/settings/security' : null)
  const alerting = useResource<Section>(on && may ? '/settings/alerting' : null)
  const s = (security.data?.settings.security ?? {}) as Partial<Security>
  return {
    may,
    ready: !!security.data && !!alerting.data,
    version: security.data?.version ?? 0,
    security: { trusted_sources: s.trusted_sources ?? [], ignore_processes: s.ignore_processes ?? [], allowed_ports: s.allowed_ports ?? {} },
    off: ((alerting.data?.settings.own_alerts_off as string[] | null | undefined) ?? []),
    reload: async () => { await Promise.all([security.reload(), alerting.reload()]) },
  }
}

// saveSecurity keeps the exceptions as they are given.
const saveSecurity = (version: number, had: Security, security: Security) => api.patch('/settings/security', { if_version: version, settings: { security: securityPatch(had, security) } })

// ---- one event's exception

// AddException adds what an event names to the exceptions of the detection it joined: the source of a login, a
// process's executable (its name where the machine gave no path), the port that began to listen on its machine.
export function AddException({ e, exceptions }: { e: SecurityEvent; exceptions: Exceptions }) {
  const { t } = useI18n()
  const [confirm, confirmDialog] = useConfirm()
  if (!exceptions.may || !exceptions.ready || !e.alert) return null
  const s = exceptions.security
  const adds = exceptionOf(e)
  if (!adds) return null
  const { value } = adds
  const there = excepted(s, adds)
  const next = withException(s, adds)
  const [label, title, consequence] = adds.list === 'trusted_sources' ? [t('Trust source'), t('Add {value} to the trusted sources?', { value }), t('Logins from it raise no alert.')]
    : adds.list === 'ignore_processes' ? [t('Ignore process'), t('Add {value} to the ignored processes?', { value }), t('Its starts raise no alert.')]
      : [t('Allow port'), t('Allow {value} on {machine}?', { value, machine: e.machine }), t('Its opening raises no alert.')]
  const add = () => confirm({
    title, consequence, confirmLabel: t('Add exception'), danger: false,
    run: async () => {
      await saveSecurity(exceptions.version, s, next)
      await exceptions.reload()
      toast(t('Exception added'))
    },
  })
  return (
    <div className="event-does">
      {there ? <span className="muted-text">{t('Already an exception')}</span>
        : <button type="button" className="button btn-sm" onClick={add}><Icon name="plus" size="xs" /><span>{label}</span></button>}
      {confirmDialog}
    </div>
  )
}

// ---- the dialog

type PortRow = { machine: string; port: string }

// Rows are the values of one exception, one to a line, with the button that adds a line.
function Rows({ label, add, values, placeholder, onChange }: { label: string; add: string; values: string[]; placeholder: string; onChange: (values: string[]) => void }) {
  const { t } = useI18n()
  return (
    <div className="exception-rows">
      {values.map((v, i) => (
        <div key={i} className="exception-row">
          <input value={v} placeholder={placeholder} aria-label={label} autoComplete="off" spellCheck={false} onChange={e => onChange(values.map((x, j) => (j === i ? e.target.value : x)))} />
          <button type="button" className="icon-btn" aria-label={t('Remove')} title={t('Remove')} onClick={() => onChange(values.filter((_, j) => j !== i))}><Icon name="x" size="sm" /></button>
        </div>
      ))}
      <button type="button" className="button btn-sm" onClick={() => onChange([...values, ''])}><Icon name="plus" size="xs" /><span>{add}</span></button>
    </div>
  )
}

export function ExceptionsDialog({ exceptions, onClose }: { exceptions: Exceptions; onClose: () => void }) {
  const { t } = useI18n()
  const machines = useResource<{ machines: { name: string }[] }>('/machines')
  const [sources, setSources] = useState(exceptions.security.trusted_sources)
  const [processes, setProcesses] = useState(exceptions.security.ignore_processes)
  const [ports, setPorts] = useState<PortRow[]>(() => Object.entries(exceptions.security.allowed_ports)
    .sort(([a], [b]) => (a === everyMachine ? -1 : b === everyMachine ? 1 : a.localeCompare(b)))
    .flatMap(([machine, list]) => list.map(port => ({ machine, port }))))
  const [off, setOff] = useState(exceptions.off)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const names = [...new Set([...(machines.data?.machines ?? []).map(m => m.name), ...ports.map(p => p.machine)])].filter(n => n !== everyMachine).sort()
  const setPort = (i: number, change: Partial<PortRow>) => setPorts(ports.map((p, j) => (j === i ? { ...p, ...change } : p)))

  const save = async (e: FormEvent) => {
    e.preventDefault()
    const tidy = (list: string[]) => [...new Set(list.map(x => x.trim()).filter(Boolean))]
    const allowed: Record<string, string[]> = {}
    for (const p of ports) if (p.port.trim()) allowed[p.machine] = tidy([...(allowed[p.machine] ?? []), p.port])
    setBusy(true)
    setProblem('')
    try {
      await saveSecurity(exceptions.version, exceptions.security, { trusted_sources: tidy(sources), ignore_processes: tidy(processes), allowed_ports: allowed })
      const had = [...exceptions.off].sort().join(' ')
      if ([...off].sort().join(' ') !== had) {
        const alerting = await api.get<Section>('/settings/alerting')
        await api.patch('/settings/alerting', { if_version: alerting.version, settings: { own_alerts_off: [...off].sort() } })
      }
      await exceptions.reload()
      toast(t('Exceptions saved'))
      onClose()
    } catch (err) {
      setProblem(errorText(err))
      void exceptions.reload()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Exceptions')} onClose={onClose} footer={<>
      <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
      <button type="submit" form="exceptions-form" className="button primary" disabled={busy}>{t('Save')}</button>
    </>}>
      <form id="exceptions-form" className="ws-form" onSubmit={e => void save(e)}>
        <fieldset className="mon-form-section">
          <legend className="mon-section-title">{t('Detections')}</legend>
          <div className="choice-list">
            {detections.map(d => (
              <label key={d} className="choice">
                <input type="checkbox" checked={!off.includes(d)} onChange={e => setOff(e.target.checked ? off.filter(x => x !== d) : [...off, d])} />
                <span>{detectionText(t, d)}</span>
              </label>
            ))}
          </div>
        </fieldset>
        <fieldset className="mon-form-section">
          <legend className="mon-section-title">{t('Trusted sources')}</legend>
          <p className="form-field-help">{t('An address or a CIDR range, such as 198.51.100.0/24')}</p>
          <Rows label={t('Trusted sources')} add={t('Add source')} values={sources} placeholder="198.51.100.0/24" onChange={setSources} />
        </fieldset>
        <fieldset className="mon-form-section">
          <legend className="mon-section-title">{t('Ignored processes')}</legend>
          <p className="form-field-help">{t('A process name, or an executable’s path, where * stands for any part of a name')}</p>
          <Rows label={t('Ignored processes')} add={t('Add process')} values={processes} placeholder="/opt/build/*/cc1" onChange={setProcesses} />
        </fieldset>
        <fieldset className="mon-form-section">
          <legend className="mon-section-title">{t('Allowed ports')}</legend>
          <p className="form-field-help">{t('tcp/8080, udp/53, tcp/8000-8100, or 8080 for both protocols')}</p>
          <div className="exception-rows">
            {ports.map((p, i) => (
              <div key={i} className="exception-row">
                <select value={p.machine} aria-label={t('Machine')} onChange={e => setPort(i, { machine: e.target.value })}>
                  <option value={everyMachine}>{t('All machines')}</option>
                  {names.map(n => <option key={n} value={n}>{n}</option>)}
                </select>
                <input value={p.port} placeholder="tcp/8080" aria-label={t('Allowed ports')} autoComplete="off" spellCheck={false} onChange={e => setPort(i, { port: e.target.value })} />
                <button type="button" className="icon-btn" aria-label={t('Remove')} title={t('Remove')} onClick={() => setPorts(ports.filter((_, j) => j !== i))}><Icon name="x" size="sm" /></button>
              </div>
            ))}
            <button type="button" className="button btn-sm" onClick={() => setPorts([...ports, { machine: everyMachine, port: '' }])}><Icon name="plus" size="xs" /><span>{t('Add port')}</span></button>
          </div>
        </fieldset>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Dialog>
  )
}
