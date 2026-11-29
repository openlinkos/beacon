import { useEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { Label, OptionItem, Probe, Tone } from './api'
import { APIError, mutate } from './api'
import type { ConfirmRequest } from './components'
import { CopyBlock, DurationInput, Empty, Loading, Modal, PageHeading, Signal, useConfirm } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

type MonitorEdit = {
  service: string
  url: string
  scope: string
  module: string
  severity: string
  machine: string
}

type MonitorServiceRow = {
  service: string
  state: string
  tone: Tone
  since?: string
  reason?: string
  checked?: string
  target: string
  more?: string
  scope: string
  module: string
  severity: string
  severityRaw: string
  severityTone: Tone
  machine?: string
  alert?: string
  alertId?: string
  pages?: { Title: string; Href: string }[]
  editable: boolean
  editInput?: MonitorEdit
  sets?: string[]
}

type HeartbeatRow = {
  name: string
  machine?: string
  maxAge: string
  maxAgeRaw: string
  last?: string
  state: string
  tone: Tone
  severity: string
  severityRaw: string
  severityTone: Tone
  description?: string
  enrolled: boolean
  tokenExpires?: string
}

type ResourceRow = {
  name: string
  kind: string
  kindLabel: string
  expires: string
  left?: string
  tone?: Tone
  note?: string
}

type LocationRow = {
  id: string
  name: string
  region: string
  regionRaw?: string
  network?: string
  standby: boolean
  expected: boolean
  reporting: boolean
  lastReport?: string
  enrolled: boolean
  tokenExpires?: string
  raw: unknown
}

type ModuleRow = {
  name: string
  prober: string
  timeout?: string
  method?: string
  raw: unknown
}

type MonitoringData = {
  version: number
  canWrite: boolean
  canEnroll: boolean
  probeError: string
  heartbeatError: string
  services: MonitorServiceRow[]
  heartbeats: HeartbeatRow[]
  resources: ResourceRow[]
  locations: LocationRow[]
  modules: ModuleRow[]
  targets: Record<string, unknown>
  scopes: OptionItem[]
  httpModules: string[]
  machines: OptionItem[] | null
}

type EnrollResult = {
  name: string
  token: string
  kind: string
  subject?: string
  expires: string
}

type TargetGroupView = {
  set: string
  group: number
  scope: string
  module: string
  targets: string[]
  machine?: string
  machineHref?: string
  canEditMachine: boolean
  machineSelection: string
}

type MonitorDetailData = {
  service: string
  version: number
  state: string
  tone: Tone
  fresh: number
  expected: number
  probeError: string
  probes: Probe[]
  targets: TargetGroupView[]
  pages: { Title: string; Href: string }[]
  alerts: { Title: string; Href: string; Severity: string; SeverityTone: Tone; Since: string; Status: string; StatusTone: Tone }[]
  editable: boolean
  editInput?: MonitorEdit
  sets?: string[] | null
  machines: OptionItem[] | null
}

// useChanges runs one change at a time and keeps its error for the page or the open form.
function useChanges(t: Label, refresh: () => void) {
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  async function run(change: () => Promise<unknown>, after?: () => void): Promise<boolean> {
    setBusy(true)
    setErrMsg('')
    try {
      await change()
      after?.()
      refresh()
      return true
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
      return false
    } finally {
      setBusy(false)
    }
  }
  return { busy, errMsg, setErrMsg, run }
}

function putConfig(csrf: string, version: number, kind: string, key: string, value: unknown, note: string) {
  return mutate('PUT', `/config/${encodeURIComponent(kind)}/${encodeURIComponent(key)}`, csrf, { value, note, if_version: version })
}

function deleteConfig(csrf: string, version: number, kind: string, key: string) {
  return mutate('DELETE', `/config/${encodeURIComponent(kind)}/${encodeURIComponent(key)}?if_version=${version}`, csrf)
}

// named fills a label's {name} (or another placeholder) with a value.
function named(text: string, value: string, key = 'name') {
  return text.replace(`{${key}}`, value)
}

// askDelete asks before deleting something: its title names it, the consequence says what stops.
function askDelete(confirm: (request: ConfirmRequest) => void, t: Label, title: string, consequence: string, run: () => Promise<unknown>) {
  confirm({ title, consequence, confirmLabel: t('delete'), run: async () => { await run() } })
}

function SeverityOptions({ t }: { t: Label }) {
  return (
    <>
      <option value="critical">{t('severityCritical')}</option>
      <option value="warning">{t('severityWarning')}</option>
      <option value="info">{t('severityInfo')}</option>
    </>
  )
}

function FormError({ message }: { message: string }) {
  return message ? <p className="operation-error" role="alert">{message}</p> : null
}

// EmptyState says what a list is for and, when the viewer may add one, repeats the header's add action
// as a link.
function EmptyState({ icon, text, actionLabel, onAction }: { icon: string; text: string; actionLabel?: string; onAction?: () => void }) {
  return (
    <div className="empty">
      <Icon name={icon} size="md" className="empty-icon" />
      <span>{text}</span>
      {actionLabel && onAction && (
        <button type="button" className="link-btn empty-link" onClick={onAction}>{actionLabel}</button>
      )}
    </div>
  )
}

function AddButton({ label, onClick, primary = true }: { label: string; onClick: () => void; primary?: boolean }) {
  return (
    <button type="button" className={primary ? 'button primary' : 'button'} onClick={onClick}>
      <Icon name="plus" size="xs" />
      <span>{label}</span>
    </button>
  )
}

// AddMenu is one add button for several kinds of thing: it opens a short list to choose from.
function AddMenu({ label, items }: { label: string; items: { key: string; label: string; onClick: () => void; disabled?: boolean; hint?: string }[] }) {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const outside = (event: MouseEvent) => { if (!ref.current?.contains(event.target as Node)) setOpen(false) }
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') setOpen(false) }
    document.addEventListener('mousedown', outside)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('mousedown', outside)
      document.removeEventListener('keydown', escape)
    }
  }, [open])
  return (
    <div className="add-menu" ref={ref}>
      <button type="button" className="button primary" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(o => !o)}>
        <Icon name="plus" size="xs" />
        <span>{label}</span>
        <Icon name="chevron-right" size="xs" className="add-menu-caret" />
      </button>
      {open && (
        <div className="add-menu-list" role="menu">
          {items.map(item => (
            <button
              key={item.key}
              type="button"
              role="menuitem"
              disabled={item.disabled}
              title={item.hint}
              onClick={() => { setOpen(false); item.onClick() }}
            >
              {item.label}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

// TokenModal shows a newly issued reporting token once, with how the probe location or the job uses it.
function TokenModal({ result, t, onClose }: { result: EnrollResult | null; t: Label; onClose: () => void }) {
  const gateway = `${window.location.protocol}//${window.location.hostname}:17006`
  return (
    <Modal open={!!result} title={t('newToken')} wide onClose={onClose}>
      {result && (
        <div className="ws-form">
          <p className="form-note">{t('tokenOnce')}</p>
          <CopyBlock
            title={result.name}
            label={`${t('expires')} ${result.expires}`}
            code={result.token}
            copyLabel={t('copy')}
            copiedLabel={t('copied')}
          />
          {result.kind === 'probe' && (
            <>
              <p className="form-note">{t('probeInstallHint')}</p>
              <CopyBlock
                code={`beacon-probe agent -gateway ${gateway} -token-file /etc/beacon-probe/token`}
                copyLabel={t('copy')}
                copiedLabel={t('copied')}
              />
            </>
          )}
          {result.kind === 'heartbeat' && (
            <>
              <p className="form-note">{t('heartbeatReportHint')}</p>
              <CopyBlock
                code={[
                  'curl -fsS \\',
                  `  -H "Authorization: Bearer ${result.token}" \\`,
                  `  --data-binary "beacon_heartbeat_last_success_timestamp_seconds{heartbeat=\\"${result.subject || ''}\\"} $(date +%s)" \\`,
                  `  ${gateway}/api/v1/import/prometheus`,
                ].join('\n')}
                copyLabel={t('copy')}
                copiedLabel={t('copied')}
              />
            </>
          )}
          <div className="modal-actions">
            <button type="button" className="button primary" onClick={onClose}>{t('close')}</button>
          </div>
        </div>
      )}
    </Modal>
  )
}

// TokenCell is a probe location's or a job's reporting token: when it expires, and the one action on it.
function TokenCell({ enrolled, expires, canEnroll, busy, onIssue, t }: {
  enrolled: boolean
  expires?: string
  canEnroll: boolean
  busy: boolean
  onIssue: () => void
  t: Label
}) {
  return (
    <div className="token-cell">
      {enrolled
        ? <span className="cell-when">{t('expires')} {expires || '—'}</span>
        : <span className="muted-text">{t('notIssued')}</span>}
      {canEnroll && (
        <button type="button" className="button btn-sm" disabled={busy} onClick={onIssue}>
          {enrolled ? t('rotateToken') : t('issueToken')}
        </button>
      )}
    </div>
  )
}

function RowActions({ onEdit, onDelete, busy, t }: { onEdit: () => void; onDelete: () => void; busy: boolean; t: Label }) {
  return (
    <div className="row-btns">
      <button type="button" className="button btn-sm" onClick={onEdit}>{t('edit')}</button>
      <button type="button" className="button btn-sm danger" disabled={busy} onClick={onDelete}>{t('delete')}</button>
    </div>
  )
}

// ManagedInSet says where a monitor the console does not edit is managed: its target set in Settings.
function ManagedInSet({ sets, t }: { sets: string[]; t: Label }) {
  return (
    <Link className="text-action managed-in-set" href="/workspace/settings#probing">
      <span>{named(t('managedInSet'), sets.join(', '), 'set')}</span>
    </Link>
  )
}

// useEnrol issues a reporting token, and asks first before rotating one: the old token stops at once.
function useEnrol(csrf: string, t: Label, refresh: () => void, confirm: (request: ConfirmRequest) => void) {
  const [result, setResult] = useState<EnrollResult | null>(null)
  const changes = useChanges(t, refresh)
  async function enrol(kind: 'probe' | 'heartbeat', subject: string, rotate: boolean) {
    const res = await mutate<EnrollResult>('POST', '/enrolments', csrf, { kind, subject, rotate })
    setResult({ ...res, subject })
    refresh()
  }
  function issue(kind: 'probe' | 'heartbeat', subject: string, label: string, rotate: boolean) {
    if (!rotate) {
      void changes.run(() => enrol(kind, subject, false))
      return
    }
    confirm({
      title: named(t('rotateTokenTitle'), label),
      consequence: t(kind === 'probe' ? 'rotateLocationTokenConfirm' : 'rotateHeartbeatTokenConfirm'),
      confirmLabel: t('rotateToken'),
      run: () => enrol(kind, subject, true),
    })
  }
  return { result, close: () => setResult(null), issue, busy: changes.busy, errMsg: changes.errMsg }
}

type HttpForm = { mode: 'add' | 'edit'; data: MonitorEdit }
type HeartbeatForm = { edit: boolean; name: string; maxAge: string; severity: string; machine: string; description: string }
type ExpiringForm = { edit: boolean; name: string; kind: string; expires: string; note: string }

const monitorTypes = ['http', 'heartbeats', 'expiring'] as const

// MachineField chooses the machine a monitored service runs on, and says what that is for.
function MachineField({ machines, value, onChange, t }: { machines: OptionItem[]; value: string; onChange: (next: string) => void; t: Label }) {
  return (
    <label className="field">
      <span>{t('designatedMachineOptional')}</span>
      <select value={value} onChange={e => onChange(e.target.value)}>
        {machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
      </select>
      <small className="field-help">{t('designatedMachineHelp')}</small>
    </label>
  )
}

// MonitorsView manages what Beacon watches: HTTP monitors, heartbeats and expiring resources, one
// type at a time. One add button in the header offers all three.
export function MonitorsView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const requested = params.get('type') || 'http'
  const type = (monitorTypes as readonly string[]).includes(requested) ? requested : 'http'
  const [rev, setRev] = useState(0)
  const refresh = () => setRev(n => n + 1)
  const resource = useResource<MonitoringData>('/monitors', rev)
  const changes = useChanges(t, refresh)
  const [confirm, confirmDialog] = useConfirm(t)
  const enrol = useEnrol(csrf, t, refresh, confirm)
  const [httpForm, setHttpForm] = useState<HttpForm | null>(null)
  const [hbForm, setHbForm] = useState<HeartbeatForm | null>(null)
  const [resForm, setResForm] = useState<ExpiringForm | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const version = data.version

  const scopeLabel = (value: string) => data.scopes.find(o => o.Value === value)?.Label || value

  function openHttp() {
    changes.setErrMsg('')
    setHttpForm({
      mode: 'add',
      data: {
        service: '',
        url: 'https://',
        scope: data?.scopes?.[0]?.Value || 'all',
        module: data?.httpModules?.[0] || 'http_2xx',
        severity: 'critical',
        machine: '',
      },
    })
  }
  function openHeartbeat() {
    changes.setErrMsg('')
    setHbForm({ edit: false, name: '', maxAge: '24h', severity: 'warning', machine: '', description: '' })
  }
  function openExpiring() {
    changes.setErrMsg('')
    setResForm({ edit: false, name: '', kind: 'domain', expires: '', note: '' })
  }

  function saveHttp(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!httpForm) return
    const payload = { version, ...httpForm.data }
    void changes.run(
      () => httpForm.mode === 'edit'
        ? mutate('PUT', `/monitors/${encodeURIComponent(httpForm.data.service)}`, csrf, payload)
        : mutate('POST', '/monitors', csrf, payload),
      () => setHttpForm(null),
    )
  }

  // a deletion asked in the dialog reports its error there; the page then reloads
  const remove = (change: () => Promise<unknown>) => async () => { await change(); refresh() }

  const counts: Record<string, number> = { http: data.services.length, heartbeats: data.heartbeats.length, expiring: data.resources.length }
  const typeLabels: Record<string, string> = { http: t('typeHttp'), heartbeats: t('heartbeats'), expiring: t('expiringResources') }
  const canHttp = data.scopes.length > 0
  const addMenu = data.canWrite ? (
    <AddMenu
      label={t('addMonitor')}
      items={[
        { key: 'http', label: t('typeHttp'), onClick: openHttp, disabled: !canHttp, hint: canHttp ? undefined : t('noHttpMonitorsNoLocations') },
        { key: 'heartbeats', label: t('heartbeats'), onClick: openHeartbeat },
        { key: 'expiring', label: t('expiringResources'), onClick: openExpiring },
      ]}
    />
  ) : undefined

  let body: ReactNode
  if (type === 'http') {
    body = data.services.length ? (
      <div className="panel table-panel">
        <div className="table-scroll">
          <table className="resource-table">
            <thead>
              <tr>
                <th scope="col">{t('service')}</th>
                <th scope="col">{t('state')}</th>
                <th scope="col">{t('endpointUrl')}</th>
                <th scope="col">{t('locations')}</th>
                <th scope="col">{t('severity')}</th>
                <th scope="col">{t('lastCheckedAt')}</th>
                {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
              </tr>
            </thead>
            <tbody>
              {data.services.map(svc => (
                <tr key={svc.service}>
                  <td>
                    <Link className="row-title" href={`/workspace/monitors/${encodeURIComponent(svc.service)}`}>{svc.service}</Link>
                    {svc.alertId && (
                      <Link className="row-sub" href={`/workspace/alerts/${encodeURIComponent(svc.alertId)}`}>{svc.alert}</Link>
                    )}
                  </td>
                  <td data-label={t('state')}>
                    <Signal tone={svc.tone} pulse={svc.tone === 'danger'}>{svc.state}</Signal>
                    {svc.reason && <span className="row-sub">{svc.reason}</span>}
                  </td>
                  <td data-label={t('endpointUrl')}>
                    <code className="mono-text">{svc.target}</code>
                    {svc.more && <span className="row-sub">{svc.more}</span>}
                  </td>
                  <td data-label={t('locations')}>
                    {scopeLabel(svc.scope)}
                    <span className="row-sub mono-text">{svc.module}</span>
                  </td>
                  <td data-label={t('severity')}><Signal tone={svc.severityTone}>{svc.severity}</Signal></td>
                  <td data-label={t('lastCheckedAt')} className="cell-when">{svc.checked || svc.since || '—'}</td>
                  {data.canWrite && (
                    <td className="cell-actions">
                      {svc.editable && svc.editInput ? (
                        <RowActions
                          t={t}
                          busy={changes.busy}
                          onEdit={() => { changes.setErrMsg(''); setHttpForm({ mode: 'edit', data: { ...svc.editInput! } }) }}
                          onDelete={() => askDelete(confirm, t, named(t('deleteMonitorTitle'), svc.service), t('deleteHttpConfirm'),
                            remove(() => mutate('DELETE', `/monitors/${encodeURIComponent(svc.service)}?if_version=${version}`, csrf)))}
                        />
                      ) : svc.sets?.length ? <ManagedInSet sets={svc.sets} t={t} /> : null}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    ) : canHttp ? (
      <EmptyState icon="activity" text={t('noHttpMonitors')} actionLabel={data.canWrite ? t('addHttpMonitor') : undefined} onAction={openHttp} />
    ) : (
      <div className="empty">
        <Icon name="activity" size="md" className="empty-icon" />
        <span>{t('noHttpMonitorsNoLocations')}</span>
        {data.canWrite && <Link className="text-action empty-link" href="/workspace/locations">{t('addProbeLocation')}</Link>}
      </div>
    )
  } else if (type === 'heartbeats') {
    body = data.heartbeats.length ? (
      <div className="panel table-panel">
        <div className="table-scroll">
          <table className="resource-table">
            <thead>
              <tr>
                <th scope="col">{t('name')}</th>
                <th scope="col">{t('state')}</th>
                <th scope="col">{t('maxInterval')}</th>
                <th scope="col">{t('lastSuccessAt')}</th>
                <th scope="col">{t('severity')}</th>
                <th scope="col">{t('reportingToken')}</th>
                {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
              </tr>
            </thead>
            <tbody>
              {data.heartbeats.map(hb => (
                <tr key={hb.name}>
                  <td>
                    <strong>{hb.name}</strong>
                    {(hb.description || hb.machine) && (
                      <span className="row-sub">{[hb.description, hb.machine].filter(Boolean).join(' · ')}</span>
                    )}
                  </td>
                  <td data-label={t('state')}><Signal tone={hb.tone}>{hb.state}</Signal></td>
                  <td data-label={t('maxInterval')} className="nowrap">{hb.maxAge}</td>
                  <td data-label={t('lastSuccessAt')} className="cell-when">{hb.last || '—'}</td>
                  <td data-label={t('severity')}><Signal tone={hb.severityTone}>{hb.severity}</Signal></td>
                  <td data-label={t('reportingToken')}>
                    <TokenCell
                      t={t}
                      enrolled={hb.enrolled}
                      expires={hb.tokenExpires}
                      canEnroll={data.canEnroll}
                      busy={enrol.busy}
                      onIssue={() => enrol.issue('heartbeat', hb.name, hb.name, hb.enrolled)}
                    />
                  </td>
                  {data.canWrite && (
                    <td className="cell-actions">
                      <RowActions
                        t={t}
                        busy={changes.busy}
                        onEdit={() => {
                          changes.setErrMsg('')
                          setHbForm({
                            edit: true,
                            name: hb.name,
                            maxAge: hb.maxAgeRaw,
                            severity: hb.severityRaw || 'warning',
                            machine: hb.machine || '',
                            description: hb.description || '',
                          })
                        }}
                        onDelete={() => askDelete(confirm, t, named(t('deleteHeartbeatTitle'), hb.name), t('deleteHeartbeatConfirm'),
                          remove(() => deleteConfig(csrf, version, 'heartbeat', hb.name)))}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    ) : <EmptyState icon="clock" text={t('noHeartbeatsYet')} actionLabel={data.canWrite ? t('addHeartbeat') : undefined} onAction={openHeartbeat} />
  } else {
    body = data.resources.length ? (
      <div className="panel table-panel">
        <div className="table-scroll">
          <table className="resource-table">
            <thead>
              <tr>
                <th scope="col">{t('name')}</th>
                <th scope="col">{t('kind')}</th>
                <th scope="col">{t('expiryDate')}</th>
                <th scope="col">{t('note')}</th>
                {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
              </tr>
            </thead>
            <tbody>
              {data.resources.map(res => (
                <tr key={res.name}>
                  <td><strong>{res.name}</strong></td>
                  <td data-label={t('kind')}>{res.kindLabel}</td>
                  <td data-label={t('expiryDate')}>
                    <span className="cell-when">{res.expires}</span>
                    {res.left && (
                      <span className="row-sub">
                        {res.tone ? <Signal tone={res.tone}>{res.left}</Signal> : res.left}
                      </span>
                    )}
                  </td>
                  <td data-label={t('note')}>{res.note || '—'}</td>
                  {data.canWrite && (
                    <td className="cell-actions">
                      <RowActions
                        t={t}
                        busy={changes.busy}
                        onEdit={() => {
                          changes.setErrMsg('')
                          setResForm({ edit: true, name: res.name, kind: res.kind, expires: res.expires, note: res.note || '' })
                        }}
                        onDelete={() => askDelete(confirm, t, named(t('deleteExpiringTitle'), res.name), t('deleteExpiringConfirm'),
                          remove(() => deleteConfig(csrf, version, 'resource', res.name)))}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    ) : <EmptyState icon="calendar-clock" text={t('noExpiringYet')} actionLabel={data.canWrite ? t('addExpiring') : undefined} onAction={openExpiring} />
  }

  const pageError = changes.errMsg && !httpForm && !hbForm && !resForm ? changes.errMsg : enrol.errMsg

  return (
    <div className="page-stack">
      <PageHeading title={t('monitors')} actions={addMenu} />

      <nav className="segmented-tabs monitor-types" aria-label={t('filters')}>
        {monitorTypes.map(key => (
          <Link
            key={key}
            href={key === 'http' ? '/workspace/monitors' : `/workspace/monitors?type=${key}`}
            aria-current={type === key ? 'page' : undefined}
          >
            <span>{typeLabels[key]}</span>
            <span className="tab-count">{counts[key]}</span>
          </Link>
        ))}
      </nav>

      {type === 'http' && data.probeError && <MetricsUnavailable detail={data.probeError} t={t} />}
      {type === 'heartbeats' && data.heartbeatError && <MetricsUnavailable detail={data.heartbeatError} t={t} />}
      {pageError && <div className="operation-error" role="alert">{pageError}</div>}

      {body}

      <Modal open={!!httpForm} title={httpForm?.mode === 'edit' ? t('editHttpMonitor') : t('addHttpMonitor')} onClose={() => setHttpForm(null)}>
        {httpForm && (
          <form className="ws-form" onSubmit={saveHttp}>
            <FormError message={changes.errMsg} />
            <label className="field">
              <span>{t('serviceName')}</span>
              <input
                value={httpForm.data.service}
                disabled={httpForm.mode === 'edit'}
                onChange={e => setHttpForm({ ...httpForm, data: { ...httpForm.data, service: e.target.value } })}
                placeholder="api.example.com"
                required
              />
            </label>
            <label className="field">
              <span>{t('endpointUrl')}</span>
              <input
                type="url"
                value={httpForm.data.url}
                onChange={e => setHttpForm({ ...httpForm, data: { ...httpForm.data, url: e.target.value } })}
                placeholder="https://api.example.com/healthz"
                required
              />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('locations')}</span>
                <select value={httpForm.data.scope} onChange={e => setHttpForm({ ...httpForm, data: { ...httpForm.data, scope: e.target.value } })}>
                  {data.scopes.map(sc => <option key={sc.Value} value={sc.Value}>{sc.Label}</option>)}
                </select>
              </label>
              <label className="field">
                <span>{t('checkProfile')}</span>
                <select value={httpForm.data.module} onChange={e => setHttpForm({ ...httpForm, data: { ...httpForm.data, module: e.target.value } })}>
                  {data.httpModules.map(m => <option key={m} value={m}>{m}</option>)}
                </select>
              </label>
            </div>
            <label className="field">
              <span>{t('severity')}</span>
              <select value={httpForm.data.severity} onChange={e => setHttpForm({ ...httpForm, data: { ...httpForm.data, severity: e.target.value } })}>
                <SeverityOptions t={t} />
              </select>
            </label>
            {data.machines?.length ? (
              <MachineField
                machines={data.machines}
                value={httpForm.data.machine}
                onChange={machine => setHttpForm({ ...httpForm, data: { ...httpForm.data, machine } })}
                t={t}
              />
            ) : null}
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setHttpForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      <Modal open={!!hbForm} title={hbForm?.edit ? t('editHeartbeat') : t('addHeartbeat')} onClose={() => setHbForm(null)}>
        {hbForm && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              const name = hbForm.name.trim()
              void changes.run(
                () => putConfig(csrf, version, 'heartbeat', name, {
                  name,
                  max_age: hbForm.maxAge.trim(),
                  severity: hbForm.severity,
                  machine: hbForm.machine.trim() || undefined,
                  description: hbForm.description.trim() || undefined,
                }, `Save heartbeat ${name}`),
                () => setHbForm(null),
              )
            }}
          >
            <FormError message={changes.errMsg} />
            <label className="field">
              <span>{t('name')}</span>
              <input value={hbForm.name} disabled={hbForm.edit} onChange={e => setHbForm({ ...hbForm, name: e.target.value })} placeholder="nightly-backup" required />
            </label>
            <div className="form-grid">
              <div className="field">
                <span><label htmlFor="heartbeat-max-age">{t('maxInterval')}</label></span>
                <DurationInput id="heartbeat-max-age" value={hbForm.maxAge} onChange={maxAge => setHbForm({ ...hbForm, maxAge })} t={t} allowZero={false} />
                <small className="field-help">{t('maxIntervalHelp')}</small>
              </div>
              <label className="field">
                <span>{t('severity')}</span>
                <select value={hbForm.severity} onChange={e => setHbForm({ ...hbForm, severity: e.target.value })}>
                  <SeverityOptions t={t} />
                </select>
              </label>
            </div>
            <label className="field">
              <span>{t('machineOptional')}</span>
              <input value={hbForm.machine} onChange={e => setHbForm({ ...hbForm, machine: e.target.value })} placeholder="nas-1" />
            </label>
            <label className="field">
              <span>{t('description')}</span>
              <input value={hbForm.description} onChange={e => setHbForm({ ...hbForm, description: e.target.value })} />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setHbForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      <Modal open={!!resForm} title={resForm?.edit ? t('editExpiring') : t('addExpiring')} onClose={() => setResForm(null)}>
        {resForm && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              const name = resForm.name.trim()
              void changes.run(
                () => putConfig(csrf, version, 'resource', name, {
                  name,
                  kind: resForm.kind,
                  expires: resForm.expires.trim(),
                  note: resForm.note.trim() || undefined,
                }, `Save resource ${name}`),
                () => setResForm(null),
              )
            }}
          >
            <FormError message={changes.errMsg} />
            <label className="field">
              <span>{t('name')}</span>
              <input value={resForm.name} disabled={resForm.edit} onChange={e => setResForm({ ...resForm, name: e.target.value })} placeholder="example.com" required />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('kind')}</span>
                <select value={resForm.kind} onChange={e => setResForm({ ...resForm, kind: e.target.value })}>
                  <option value="domain">{t('resDomain')}</option>
                  <option value="cert">{t('resCert')}</option>
                  <option value="vps">{t('resServer')}</option>
                  <option value="token">{t('resToken')}</option>
                  <option value="service">{t('resService')}</option>
                </select>
              </label>
              <label className="field">
                <span>{t('expiryDate')}</span>
                <input type="date" value={resForm.expires} onChange={e => setResForm({ ...resForm, expires: e.target.value })} required />
              </label>
            </div>
            <label className="field">
              <span>{t('note')}</span>
              <input value={resForm.note} onChange={e => setResForm({ ...resForm, note: e.target.value })} />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setResForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      <TokenModal result={enrol.result} t={t} onClose={enrol.close} />
      {confirmDialog}
    </div>
  )
}

// The form edits a location's name, region and network; anything else it has (a rotation, probe settings) is kept.
type LocationForm = { edit: boolean; id: string; name: string; region: string; network: string; raw: Record<string, unknown> }

function locationState(loc: LocationRow, t: Label): { label: string; tone: Tone } {
  if (loc.reporting) return { label: t('reporting'), tone: 'success' }
  if (loc.standby) return { label: t('standby'), tone: 'info' }
  if (!loc.enrolled) return { label: t('notIssued'), tone: '' }
  return { label: t('notReporting'), tone: 'warning' }
}

// LocationsView manages the probe locations: where they are, whether they report, and the reporting
// token each one checks with.
export function LocationsView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const refresh = () => setRev(n => n + 1)
  const resource = useResource<MonitoringData>('/monitors', rev)
  const changes = useChanges(t, refresh)
  const [confirm, confirmDialog] = useConfirm(t)
  const enrol = useEnrol(csrf, t, refresh, confirm)
  const [form, setForm] = useState<LocationForm | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const version = data.version

  function openAdd() {
    changes.setErrMsg('')
    setForm({ edit: false, id: '', name: '', region: 'mainland', network: '', raw: {} })
  }
  const pageError = changes.errMsg && !form ? changes.errMsg : enrol.errMsg

  return (
    <div className="page-stack">
      <PageHeading title={t('locations')} actions={data.canWrite ? <AddButton label={t('addProbeLocation')} onClick={openAdd} /> : undefined} />
      {pageError && <div className="operation-error" role="alert">{pageError}</div>}

      {data.locations.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('location')}</th>
                  <th scope="col">{t('region')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('reportingToken')}</th>
                  {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
                </tr>
              </thead>
              <tbody>
                {data.locations.map(loc => {
                  const st = locationState(loc, t)
                  return (
                    <tr key={loc.id}>
                      <td>
                        <strong>{loc.name}</strong>
                        <span className="row-sub mono-text">{loc.id}</span>
                      </td>
                      <td data-label={t('region')}>
                        {loc.region}
                        {loc.network && <span className="row-sub">{loc.network}</span>}
                      </td>
                      <td data-label={t('state')}>
                        <Signal tone={st.tone}>{st.label}</Signal>
                        {loc.lastReport && <span className="row-sub">{t('lastReport')} {loc.lastReport}</span>}
                      </td>
                      <td data-label={t('reportingToken')}>
                        <TokenCell
                          t={t}
                          enrolled={loc.enrolled}
                          expires={loc.tokenExpires}
                          canEnroll={data.canEnroll}
                          busy={enrol.busy}
                          onIssue={() => enrol.issue('probe', loc.id, loc.name || loc.id, loc.enrolled)}
                        />
                      </td>
                      {data.canWrite && (
                        <td className="cell-actions">
                          <RowActions
                            t={t}
                            busy={changes.busy}
                            onEdit={() => {
                              changes.setErrMsg('')
                              setForm({ edit: true, id: loc.id, name: loc.name, region: loc.regionRaw || loc.region, network: loc.network || '', raw: (loc.raw || {}) as Record<string, unknown> })
                            }}
                            onDelete={() => askDelete(confirm, t, named(t('deleteLocationTitle'), loc.name || loc.id), t('deleteLocationConfirm'),
                              async () => { await deleteConfig(csrf, version, 'location', loc.id); refresh() })}
                          />
                        </td>
                      )}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </div>
      ) : <EmptyState icon="radar" text={t('noLocationsYet')} actionLabel={data.canWrite ? t('addProbeLocation') : undefined} onAction={openAdd} />}

      <Modal open={!!form} title={form?.edit ? t('editProbeLocation') : t('addProbeLocation')} onClose={() => setForm(null)}>
        {form && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              const id = form.id.trim()
              void changes.run(
                () => putConfig(csrf, version, 'location', id, {
                  ...form.raw,
                  id,
                  name: form.name.trim(),
                  region: form.region,
                  network: form.network.trim() || undefined,
                }, `Save probe location ${id}`),
                () => setForm(null),
              )
            }}
          >
            <FormError message={changes.errMsg} />
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} placeholder="Hong Kong BGP" required />
              </label>
              <label className="field">
                <span>{t('idField')}</span>
                <input value={form.id} disabled={form.edit} onChange={e => setForm({ ...form, id: e.target.value })} placeholder="hk-bgp" required />
              </label>
            </div>
            <div className="form-grid">
              <label className="field">
                <span>{t('region')}</span>
                <select value={form.region} onChange={e => setForm({ ...form, region: e.target.value })}>
                  <option value="mainland">{t('regionMainland')}</option>
                  <option value="overseas">{t('regionOverseas')}</option>
                </select>
              </label>
              <label className="field">
                <span>{t('network')}</span>
                <input value={form.network} onChange={e => setForm({ ...form, network: e.target.value })} placeholder="BGP" />
              </label>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      <TokenModal result={enrol.result} t={t} onClose={enrol.close} />
      {confirmDialog}
    </div>
  )
}

// A check profile in the module file's form: the fields people change most are a small form, and the
// whole of it is JSON under "Advanced".
type ProfileValue = Record<string, unknown> & {
  prober?: string
  timeout?: string
  http?: Record<string, unknown> & { method?: string; valid_status_codes?: number[] }
}

type ProfileForm = { edit: boolean; key: string; value: ProfileValue; json: string; jsonError: boolean }
type TargetsForm = { edit: boolean; key: string; json: string }

const probers = ['http', 'tcp', 'registry', 'git', 'rdap']
const httpMethods = ['GET', 'HEAD', 'POST', 'PUT', 'OPTIONS']

function proberLabel(prober: string, t: Label) {
  switch (prober) {
    case 'http': return 'HTTP'
    case 'tcp': return 'TCP'
    case 'git': return 'Git'
    case 'registry': return t('proberRegistry')
    case 'rdap': return t('proberRdap')
    default: return prober
  }
}

function timeoutSeconds(value?: string): string {
  const m = /^(\d+(?:\.\d+)?)s$/.exec(value || '')
  if (m) return m[1]
  const mins = /^(\d+)m$/.exec(value || '')
  return mins ? String(Number(mins[1]) * 60) : ''
}

function profileForm(edit: boolean, key: string, value: ProfileValue): ProfileForm {
  return { edit, key, value, json: JSON.stringify(value, null, 2), jsonError: false }
}

// ProbingSettings is how probe locations check: the check profiles, then the target sets that say what
// each group of probe locations checks. Settings renders it as one of its sections.
export function ProbingSettings({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const refresh = () => setRev(n => n + 1)
  const resource = useResource<MonitoringData>('/monitors', rev)
  const changes = useChanges(t, refresh)
  const [confirm, confirmDialog] = useConfirm(t)
  const [profile, setProfile] = useState<ProfileForm | null>(null)
  const [targets, setTargets] = useState<TargetsForm | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const version = data.version
  const targetKeys = Object.keys(data.targets || {}).sort()

  function openProfile(edit?: ModuleRow) {
    changes.setErrMsg('')
    const value = edit ? (edit.raw || {}) as ProfileValue : { prober: 'http', timeout: '10s', http: { method: 'GET', valid_status_codes: [200] } }
    setProfile(profileForm(!!edit, edit?.name || '', value))
  }
  function openTargets(key?: string) {
    changes.setErrMsg('')
    setTargets({
      edit: !!key,
      key: key || 'all-services',
      json: JSON.stringify(key ? data?.targets[key] : [{ targets: ['https://example.com/healthz'], labels: { service: 'example.com', module: 'http_2xx', severity: 'critical' } }], null, 2),
    })
  }

  // setField changes one field of the open profile and writes the JSON again.
  function setField(change: (value: ProfileValue) => ProfileValue) {
    if (!profile) return
    const value = change(structuredClone(profile.value))
    setProfile({ ...profile, value, json: JSON.stringify(value, null, 2), jsonError: false })
  }
  function setHttp(change: (http: NonNullable<ProfileValue['http']>) => void) {
    setField(value => {
      const http = { ...(value.http || {}) }
      change(http)
      return { ...value, http }
    })
  }

  const addProfile = data.canWrite ? <AddButton primary={false} label={t('addCheckProfile')} onClick={() => openProfile()} /> : undefined
  const addTargets = data.canWrite ? <AddButton primary={false} label={t('addTargetSet')} onClick={() => openTargets()} /> : undefined
  const pageError = changes.errMsg && !profile && !targets ? changes.errMsg : ''
  const http = profile?.value.http || {}

  return (
    <div className="section-stack">
      {pageError && <div className="operation-error" role="alert">{pageError}</div>}

      <section className="panel table-panel" aria-labelledby="check-profiles">
        <div className="panel-head">
          <h2 id="check-profiles">{t('checkProfiles')}</h2>
          {addProfile}
        </div>
        {data.modules.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('proberKind')}</th>
                  <th scope="col">{t('timeout')}</th>
                  {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
                </tr>
              </thead>
              <tbody>
                {data.modules.map(mod => (
                  <tr key={mod.name}>
                    <td><code className="mono-text">{mod.name}</code></td>
                    <td data-label={t('proberKind')}>{[proberLabel(mod.prober, t), mod.method].filter(Boolean).join(' · ') || '—'}</td>
                    <td data-label={t('timeout')}>{mod.timeout || '—'}</td>
                    {data.canWrite && (
                      <td className="cell-actions">
                        <RowActions
                          t={t}
                          busy={changes.busy}
                          onEdit={() => openProfile(mod)}
                          onDelete={() => askDelete(confirm, t, named(t('deleteProfileTitle'), mod.name), t('deleteProfileConfirm'),
                            async () => { await deleteConfig(csrf, version, 'module', mod.name); refresh() })}
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="panel-pad">
            <EmptyState icon="sliders" text={t('noCheckProfiles')} actionLabel={data.canWrite ? t('addCheckProfile') : undefined} onAction={() => openProfile()} />
          </div>
        )}
      </section>

      <section className="panel table-panel" aria-labelledby="target-sets">
        <div className="panel-head">
          <h2 id="target-sets">{t('targetSets')}</h2>
          {addTargets}
        </div>
        {targetKeys.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('checkedTargets')}</th>
                  {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
                </tr>
              </thead>
              <tbody>
                {targetKeys.map(key => {
                  const groups = Array.isArray(data.targets[key]) ? data.targets[key] as { targets?: string[] }[] : []
                  const urls = groups.flatMap(g => g.targets || [])
                  return (
                    <tr key={key} id={`target-set-${key}`}>
                      <td><code className="mono-text">{key}</code></td>
                      <td data-label={t('checkedTargets')}>
                        {urls.slice(0, 2).map(u => <span key={u} className="row-sub mono-text">{u}</span>)}
                        {urls.length > 2 && <span className="row-sub">+{urls.length - 2}</span>}
                      </td>
                      {data.canWrite && (
                        <td className="cell-actions">
                          <RowActions
                            t={t}
                            busy={changes.busy}
                            onEdit={() => openTargets(key)}
                            onDelete={() => askDelete(confirm, t, named(t('deleteTargetSetTitle'), key), t('deleteTargetSetConfirm'),
                              async () => { await deleteConfig(csrf, version, 'targets', key); refresh() })}
                          />
                        </td>
                      )}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="panel-pad">
            <EmptyState icon="layers" text={t('noTargetSets')} actionLabel={data.canWrite ? t('addTargetSet') : undefined} onAction={() => openTargets()} />
          </div>
        )}
      </section>

      <Modal
        open={!!profile}
        title={profile?.edit ? `${t('editCheckProfile')}: ${profile.key}` : t('addCheckProfile')}
        wide
        onClose={() => setProfile(null)}
      >
        {profile && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              let parsed: unknown
              try {
                parsed = JSON.parse(profile.json)
              } catch {
                setProfile({ ...profile, jsonError: true })
                changes.setErrMsg(t('profileJsonInvalid'))
                return
              }
              const key = profile.key.trim()
              void changes.run(() => putConfig(csrf, version, 'module', key, parsed, `Save module ${key}`), () => setProfile(null))
            }}
          >
            <FormError message={changes.errMsg} />
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input value={profile.key} disabled={profile.edit} onChange={e => setProfile({ ...profile, key: e.target.value })} placeholder="http_2xx" required />
              </label>
              <label className="field">
                <span>{t('proberKind')}</span>
                <select value={profile.value.prober || 'http'} onChange={e => setField(value => ({ ...value, prober: e.target.value }))}>
                  {probers.map(p => <option key={p} value={p}>{proberLabel(p, t)}</option>)}
                </select>
              </label>
            </div>
            <div className="form-grid">
              <label className="field">
                <span>{t('timeout')}</span>
                <span className="duration-input">
                  <input
                    type="number"
                    min={1}
                    max={120}
                    value={timeoutSeconds(profile.value.timeout)}
                    onChange={e => setField(value => ({ ...value, timeout: e.target.value ? `${e.target.value}s` : undefined }))}
                  />
                  <span className="muted-text">{t('unitSeconds')}</span>
                </span>
              </label>
              {(profile.value.prober || 'http') === 'http' && (
                <label className="field">
                  <span>{t('httpMethod')}</span>
                  <select value={http.method || 'GET'} onChange={e => setHttp(h => { h.method = e.target.value })}>
                    {httpMethods.map(m => <option key={m} value={m}>{m}</option>)}
                  </select>
                </label>
              )}
            </div>
            {(profile.value.prober || 'http') === 'http' && (
              <label className="field">
                <span>{t('validStatusCodes')}</span>
                <input
                  value={(http.valid_status_codes || []).join(', ')}
                  onChange={e => setHttp(h => {
                    const codes = e.target.value.split(/[\s,]+/).map(Number).filter(n => Number.isInteger(n) && n >= 100 && n <= 599)
                    if (codes.length) h.valid_status_codes = codes
                    else delete h.valid_status_codes
                  })}
                  placeholder="200, 204"
                />
                <small className="field-help">{t('validStatusCodesHelp')}</small>
              </label>
            )}
            <details className="advanced-json" open={profile.jsonError || undefined}>
              <summary>{t('advanced')}</summary>
              <p className="field-help">{t('profileJsonHelp')}</p>
              <textarea
                className="mono-textarea"
                rows={10}
                aria-label={t('advanced')}
                value={profile.json}
                onChange={e => {
                  const json = e.target.value
                  try {
                    const value = JSON.parse(json)
                    if (value && typeof value === 'object' && !Array.isArray(value)) {
                      setProfile({ ...profile, json, value: value as ProfileValue, jsonError: false })
                      return
                    }
                  } catch {
                    // keep what is typed; the form fields wait until the JSON is valid again
                  }
                  setProfile({ ...profile, json, jsonError: true })
                }}
                spellCheck={false}
              />
            </details>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setProfile(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      <Modal open={!!targets} title={targets?.edit ? `${t('editTargetSet')}: ${targets.key}` : t('addTargetSet')} wide onClose={() => setTargets(null)}>
        {targets && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              let parsed: unknown
              try {
                parsed = JSON.parse(targets.json)
              } catch (parseErr) {
                changes.setErrMsg(parseErr instanceof Error ? parseErr.message : t('failed'))
                return
              }
              const key = targets.key.trim()
              void changes.run(() => putConfig(csrf, version, 'targets', key, parsed, `Save targets ${key}`), () => setTargets(null))
            }}
          >
            <FormError message={changes.errMsg} />
            <label className="field">
              <span>{t('name')}</span>
              <input value={targets.key} disabled={targets.edit} onChange={e => setTargets({ ...targets, key: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('configJson')}</span>
              <textarea
                className="mono-textarea"
                rows={12}
                value={targets.json}
                onChange={e => setTargets({ ...targets, json: e.target.value })}
                spellCheck={false}
                required
              />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setTargets(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
      {confirmDialog}
    </div>
  )
}

// TargetMachine chooses the machine a target group's alerts point to, and saves only when asked.
function TargetMachine({ tg, machines, busy, onSave, t }: {
  tg: TargetGroupView
  machines: OptionItem[]
  busy: boolean
  onSave: (selection: string) => void
  t: Label
}) {
  const [choice, setChoice] = useState(tg.machineSelection || '')
  const changed = choice !== (tg.machineSelection || '')
  return (
    <div className="target-machine">
      <select value={choice} disabled={busy} onChange={e => setChoice(e.target.value)} aria-label={t('designatedMachineCol')}>
        {machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
      </select>
      {changed && (
        <>
          <button type="button" className="button btn-sm primary" disabled={busy} onClick={() => onSave(choice)}>{t('save')}</button>
          <button type="button" className="button btn-sm" disabled={busy} onClick={() => setChoice(tg.machineSelection || '')}>{t('cancel')}</button>
        </>
      )}
    </div>
  )
}

// MonitorDetailView is one HTTP monitor: what each probe location sees, its targets and its alerts.
export function MonitorDetailView({ service, csrf, t }: { service: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<MonitorDetailData>(`/monitors/${encodeURIComponent(service)}`, rev)
  const changes = useChanges(t, () => setRev(n => n + 1))
  const [confirm, confirmDialog] = useConfirm(t)
  const [form, setForm] = useState<MonitorEdit | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const version = data.version

  function saveEdit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!form) return
    void changes.run(() => mutate('PUT', `/monitors/${encodeURIComponent(service)}`, csrf, { version, ...form }), () => setForm(null))
  }

  function deleteMonitor() {
    askDelete(confirm, t, named(t('deleteMonitorTitle'), service), t('deleteHttpConfirm'), async () => {
      await mutate('DELETE', `/monitors/${encodeURIComponent(service)}?if_version=${version}`, csrf)
      navigate('/workspace/monitors')
    })
  }

  function changeTargetMachine(tg: TargetGroupView, selection: string) {
    const [name, registration] = [selection.slice(0, selection.indexOf('/')), selection.slice(selection.indexOf('/') + 1)]
    const body = selection ? { if_version: version, machine: { name, registration } } : { if_version: version, clear: true }
    void changes.run(() => mutate('PUT', `/monitors/${encodeURIComponent(service)}/targets/${encodeURIComponent(tg.set)}/${tg.group}/machine`, csrf, body))
  }

  let actions: ReactNode
  if (data.editable && data.editInput) {
    actions = (
      <>
        <button type="button" className="button" onClick={() => { changes.setErrMsg(''); setForm({ ...data.editInput! }) }}>
          <Icon name="sliders" size="xs" />
          <span>{t('edit')}</span>
        </button>
        <button type="button" className="button danger" disabled={changes.busy} onClick={deleteMonitor}>
          <span>{t('delete')}</span>
        </button>
      </>
    )
  } else if (data.sets?.length) {
    actions = <ManagedInSet sets={data.sets} t={t} />
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={data.service}
        backHref="/workspace/monitors"
        backLabel={t('monitors')}
        badge={<Signal tone={data.tone} pulse={data.tone === 'danger'}>{data.state}</Signal>}
        actions={actions}
      />

      {(data.probeError || (changes.errMsg && !form)) && <div className="operation-error" role="alert">{changes.errMsg || data.probeError}</div>}

      {data.expected > 0 && (
        <section className="panel">
          <div className="panel-head">
            <h2>{t('checkCoverage')}</h2>
            <Signal tone={data.fresh === data.expected ? 'success' : 'warning'}>{`${data.fresh} / ${data.expected}`}</Signal>
          </div>
          <div className="coverage">
            <meter value={data.fresh} min={0} max={data.expected} />
          </div>
        </section>
      )}

      <section className="panel table-panel">
        <div className="panel-head">
          <h2>{t('checkResults')}</h2>
        </div>
        {data.probes?.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('location')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('endpointUrl')}</th>
                  <th scope="col">{t('checkProfile')}</th>
                  <th scope="col">{t('reason')}</th>
                </tr>
              </thead>
              <tbody>
                {data.probes.map((p, i) => (
                  <tr key={`${p.Location}-${p.Instance}-${i}`}>
                    <td><strong>{p.Location}</strong></td>
                    <td data-label={t('state')}><Signal tone={p.Tone}>{p.State}</Signal></td>
                    <td data-label={t('endpointUrl')}><code className="mono-text">{p.Instance}</code></td>
                    <td data-label={t('checkProfile')}><span className="mono-text">{p.Module}</span></td>
                    <td data-label={t('reason')}>{p.Reason || p.Detail || p.Since || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : <div className="panel-pad"><Empty icon="globe">{t('noCheckResults')}</Empty></div>}
      </section>

      {data.targets?.length ? (
        <section className="panel table-panel">
          <div className="panel-head">
            <h2>{t('checkedTargets')}</h2>
          </div>
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('endpointUrl')}</th>
                  <th scope="col">{t('locations')}</th>
                  <th scope="col">{t('checkProfile')}</th>
                  <th scope="col">{t('designatedMachineCol')}</th>
                </tr>
              </thead>
              <tbody>
                {data.targets.map(tg => (
                  <tr key={`${tg.set}-${tg.group}`}>
                    <td>{tg.targets.map(u => <span key={u} className="mono-text row-block">{u}</span>)}</td>
                    <td data-label={t('locations')}>{tg.scope || '—'}</td>
                    <td data-label={t('checkProfile')}><span className="mono-text">{tg.module}</span></td>
                    <td data-label={t('designatedMachineCol')}>
                      {tg.canEditMachine && data.machines?.length ? (
                        <TargetMachine
                          key={`${tg.set}-${tg.group}-${tg.machineSelection}-${version}`}
                          tg={tg}
                          machines={data.machines}
                          busy={changes.busy}
                          onSave={selection => changeTargetMachine(tg, selection)}
                          t={t}
                        />
                      ) : tg.machineHref ? (
                        <Link href={tg.machineHref}>{tg.machine}</Link>
                      ) : (
                        <span>{tg.machine || '—'}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {data.alerts?.length ? (
        <section className="panel table-panel">
          <div className="panel-head">
            <h2>{t('alerts')}</h2>
          </div>
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('title')}</th>
                  <th scope="col">{t('severity')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('since')}</th>
                </tr>
              </thead>
              <tbody>
                {data.alerts.map(a => (
                  <tr key={a.Href}>
                    <td><Link className="row-title" href={a.Href}>{a.Title}</Link></td>
                    <td data-label={t('severity')}><Signal tone={a.SeverityTone}>{a.Severity}</Signal></td>
                    <td data-label={t('state')}><Signal tone={a.StatusTone}>{a.Status}</Signal></td>
                    <td data-label={t('since')} className="cell-when">{a.Since}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      <Modal open={!!form} title={t('editHttpMonitor')} onClose={() => setForm(null)}>
        {form && (
          <form className="ws-form" onSubmit={saveEdit}>
            <FormError message={changes.errMsg} />
            <label className="field">
              <span>{t('endpointUrl')}</span>
              <input type="url" value={form.url} onChange={e => setForm({ ...form, url: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('severity')}</span>
              <select value={form.severity} onChange={e => setForm({ ...form, severity: e.target.value })}>
                <SeverityOptions t={t} />
              </select>
            </label>
            {data.machines?.length ? (
              <MachineField machines={data.machines} value={form.machine} onChange={machine => setForm({ ...form, machine })} t={t} />
            ) : null}
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
      {confirmDialog}
    </div>
  )
}

// MetricsUnavailable says in words that results can't be read just now, with the technical reason small below.
function MetricsUnavailable({ detail, t }: { detail: string; t: Label }) {
  return (
    <div className="operation-error" role="alert">
      <div>{t('metricsUnavailable')}</div>
      <div className="scope-codes">{detail}</div>
    </div>
  )
}
