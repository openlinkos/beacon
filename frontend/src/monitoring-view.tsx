import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { Label, OptionItem, Probe, Tone } from './api'
import { APIError, mutate } from './api'
import { CopyBlock, Empty, Loading, Modal, PageHeading, Signal } from './components'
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

function EmptyWithAction({ icon, text, action }: { icon: string; text: string; action?: ReactNode }) {
  return (
    <div className="empty empty-action">
      <Icon name={icon} size="md" className="empty-icon" />
      <span>{text}</span>
      {action}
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

// TokenModal shows a newly issued write token once, with how the probe or the job uses it.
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

// TokenCell is a probe's or a job's write token: when it expires, and the one action on it.
function TokenCell({ enrolled, expires, canEnroll, busy, onIssue, sayMissing = true, t }: {
  enrolled: boolean
  expires?: string
  canEnroll: boolean
  busy: boolean
  onIssue: () => void
  sayMissing?: boolean
  t: Label
}) {
  return (
    <div className="token-cell">
      {enrolled ? (
        <span className="cell-when">{t('expires')} {expires || '—'}</span>
      ) : (sayMissing || !canEnroll) && (
        <span className="muted-text">{sayMissing ? t('notEnrolled') : '—'}</span>
      )}
      {canEnroll && (
        <button type="button" className="button btn-sm" disabled={busy} onClick={onIssue}>
          {enrolled ? t('rotateToken') : t('enrol')}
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

function useEnrol(csrf: string, t: Label, refresh: () => void) {
  const [result, setResult] = useState<EnrollResult | null>(null)
  const changes = useChanges(t, refresh)
  function issue(kind: 'probe' | 'heartbeat', subject: string, rotate: boolean) {
    void changes.run(async () => {
      const res = await mutate<EnrollResult>('POST', '/enrolments', csrf, { kind, subject, rotate })
      setResult({ ...res, subject })
    })
  }
  return { result, close: () => setResult(null), issue, busy: changes.busy, errMsg: changes.errMsg }
}

type HttpForm = { mode: 'add' | 'edit'; data: MonitorEdit }
type HeartbeatForm = { edit: boolean; name: string; maxAge: string; severity: string; machine: string; description: string }
type ExpiringForm = { edit: boolean; name: string; kind: string; expires: string; note: string }

const monitorTypes = ['http', 'heartbeats', 'expiring'] as const

// MonitorsView manages what Beacon watches: HTTP monitors, heartbeats and expiring resources, one
// type at a time.
export function MonitorsView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const requested = params.get('type') || 'http'
  const type = (monitorTypes as readonly string[]).includes(requested) ? requested : 'http'
  const [rev, setRev] = useState(0)
  const refresh = () => setRev(n => n + 1)
  const resource = useResource<MonitoringData>('/monitors', rev)
  const changes = useChanges(t, refresh)
  const enrol = useEnrol(csrf, t, refresh)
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

  const counts: Record<string, number> = { http: data.services.length, heartbeats: data.heartbeats.length, expiring: data.resources.length }
  const typeLabels: Record<string, string> = { http: t('typeHttp'), heartbeats: t('heartbeats'), expiring: t('expiringResources') }
  const addAction: Record<string, ReactNode> = {
    http: <AddButton label={t('addHttpMonitor')} onClick={openHttp} />,
    heartbeats: <AddButton label={t('addHeartbeat')} onClick={openHeartbeat} />,
    expiring: <AddButton label={t('addExpiring')} onClick={openExpiring} />,
  }
  const canAdd = data.canWrite && (type !== 'http' || data.scopes.length > 0)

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
                {data.canWrite && <th scope="col">{t('actions')}</th>}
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
                  <td>
                    <Signal tone={svc.tone} pulse={svc.tone === 'danger'}>{svc.state}</Signal>
                    {svc.reason && <span className="row-sub">{svc.reason}</span>}
                  </td>
                  <td>
                    <code className="mono-text">{svc.target}</code>
                    {svc.more && <span className="row-sub">{svc.more}</span>}
                  </td>
                  <td>
                    {scopeLabel(svc.scope)}
                    <span className="row-sub mono-text">{svc.module}</span>
                  </td>
                  <td><Signal tone={svc.severityTone}>{svc.severity}</Signal></td>
                  <td className="cell-when">{svc.checked || svc.since || '—'}</td>
                  {data.canWrite && (
                    <td>
                      {svc.editable && svc.editInput && (
                        <RowActions
                          t={t}
                          busy={changes.busy}
                          onEdit={() => { changes.setErrMsg(''); setHttpForm({ mode: 'edit', data: { ...svc.editInput! } }) }}
                          onDelete={() => void changes.run(() => mutate('DELETE', `/monitors/${encodeURIComponent(svc.service)}?if_version=${version}`, csrf))}
                        />
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    ) : (
      <EmptyWithAction
        icon="activity"
        text={t(data.scopes.length ? 'noHttpMonitors' : 'noHttpMonitorsNoLocations')}
        action={canAdd ? addAction.http : data.canWrite ? <Link className="button" href="/workspace/locations">{t('addProbeLocation')}</Link> : undefined}
      />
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
                <th scope="col">{t('tokenCol')}</th>
                {data.canWrite && <th scope="col">{t('actions')}</th>}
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
                  <td><Signal tone={hb.tone}>{hb.state}</Signal></td>
                  <td className="nowrap">{hb.maxAge}</td>
                  <td className="cell-when">{hb.last || '—'}</td>
                  <td><Signal tone={hb.severityTone}>{hb.severity}</Signal></td>
                  <td>
                    <TokenCell
                      t={t}
                      enrolled={hb.enrolled}
                      expires={hb.tokenExpires}
                      canEnroll={data.canEnroll}
                      busy={enrol.busy}
                      onIssue={() => enrol.issue('heartbeat', hb.name, hb.enrolled)}
                    />
                  </td>
                  {data.canWrite && (
                    <td>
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
                        onDelete={() => void changes.run(() => deleteConfig(csrf, version, 'heartbeat', hb.name))}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    ) : <EmptyWithAction icon="clock" text={t('noHeartbeatsYet')} action={canAdd ? addAction.heartbeats : undefined} />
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
                {data.canWrite && <th scope="col">{t('actions')}</th>}
              </tr>
            </thead>
            <tbody>
              {data.resources.map(res => (
                <tr key={res.name}>
                  <td><strong>{res.name}</strong></td>
                  <td>{res.kindLabel}</td>
                  <td>
                    <span className="cell-when">{res.expires}</span>
                    {res.left && (
                      <span className="row-sub">
                        {res.tone ? <Signal tone={res.tone}>{res.left}</Signal> : res.left}
                      </span>
                    )}
                  </td>
                  <td>{res.note || '—'}</td>
                  {data.canWrite && (
                    <td>
                      <RowActions
                        t={t}
                        busy={changes.busy}
                        onEdit={() => {
                          changes.setErrMsg('')
                          setResForm({ edit: true, name: res.name, kind: res.kind, expires: res.expires, note: res.note || '' })
                        }}
                        onDelete={() => void changes.run(() => deleteConfig(csrf, version, 'resource', res.name))}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    ) : <EmptyWithAction icon="calendar-clock" text={t('noExpiringYet')} action={canAdd ? addAction.expiring : undefined} />
  }

  const pageError = changes.errMsg && !httpForm && !hbForm && !resForm ? changes.errMsg : enrol.errMsg

  return (
    <div className="page-stack">
      <PageHeading title={t('monitors')} actions={canAdd && counts[type] > 0 ? addAction[type] : undefined} />

      <nav className="segmented-tabs" aria-label={t('filters')}>
        {monitorTypes.map(key => (
          <Link
            key={key}
            href={key === 'http' ? '/workspace/monitors' : `/workspace/monitors?type=${key}`}
            aria-current={type === key ? 'page' : undefined}
          >
            <span>{typeLabels[key]}</span>
            {counts[key] > 0 && <span className="tab-count">{counts[key]}</span>}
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
            <div className="form-grid">
              <label className="field">
                <span>{t('severity')}</span>
                <select value={httpForm.data.severity} onChange={e => setHttpForm({ ...httpForm, data: { ...httpForm.data, severity: e.target.value } })}>
                  <SeverityOptions t={t} />
                </select>
              </label>
              {data.machines?.length ? (
                <label className="field">
                  <span>{t('designatedMachineOptional')}</span>
                  <select value={httpForm.data.machine} onChange={e => setHttpForm({ ...httpForm, data: { ...httpForm.data, machine: e.target.value } })}>
                    {data.machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
                  </select>
                </label>
              ) : null}
            </div>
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
              <label className="field">
                <span>{t('maxInterval')}</span>
                <input value={hbForm.maxAge} onChange={e => setHbForm({ ...hbForm, maxAge: e.target.value })} placeholder="26h" required />
              </label>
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
    </div>
  )
}

// The form edits a location's name, region and network; anything else it has (a rotation, probe settings) is kept.
type LocationForm = { edit: boolean; id: string; name: string; region: string; network: string; raw: Record<string, unknown> }

function locationState(loc: LocationRow, t: Label): { label: string; tone: Tone } {
  if (loc.reporting) return { label: t('reporting'), tone: 'success' }
  if (loc.standby) return { label: t('standby'), tone: 'info' }
  if (!loc.enrolled) return { label: t('notEnrolled'), tone: '' }
  return { label: t('notReporting'), tone: 'warning' }
}

// LocationsView manages the probe locations: where they are, whether they report, and the token each
// probe writes with.
export function LocationsView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const refresh = () => setRev(n => n + 1)
  const resource = useResource<MonitoringData>('/monitors', rev)
  const changes = useChanges(t, refresh)
  const enrol = useEnrol(csrf, t, refresh)
  const [form, setForm] = useState<LocationForm | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const version = data.version

  function openAdd() {
    changes.setErrMsg('')
    setForm({ edit: false, id: '', name: '', region: 'mainland', network: '', raw: {} })
  }
  const add = data.canWrite ? <AddButton label={t('addProbeLocation')} onClick={openAdd} /> : undefined
  const pageError = changes.errMsg && !form ? changes.errMsg : enrol.errMsg

  return (
    <div className="page-stack">
      <PageHeading title={t('locations')} actions={data.locations.length ? add : undefined} />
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
                  <th scope="col">{t('tokenCol')}</th>
                  {data.canWrite && <th scope="col">{t('actions')}</th>}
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
                      <td>
                        {loc.region}
                        {loc.network && <span className="row-sub">{loc.network}</span>}
                      </td>
                      <td>
                        <Signal tone={st.tone}>{st.label}</Signal>
                        {loc.lastReport && <span className="row-sub">{t('lastReport')} {loc.lastReport}</span>}
                      </td>
                      <td>
                        <TokenCell
                          t={t}
                          enrolled={loc.enrolled}
                          expires={loc.tokenExpires}
                          canEnroll={data.canEnroll}
                          busy={enrol.busy}
                          sayMissing={false}
                          onIssue={() => enrol.issue('probe', loc.id, loc.enrolled)}
                        />
                      </td>
                      {data.canWrite && (
                        <td>
                          <RowActions
                            t={t}
                            busy={changes.busy}
                            onEdit={() => {
                              changes.setErrMsg('')
                              setForm({ edit: true, id: loc.id, name: loc.name, region: loc.regionRaw || loc.region, network: loc.network || '', raw: (loc.raw || {}) as Record<string, unknown> })
                            }}
                            onDelete={() => void changes.run(() => deleteConfig(csrf, version, 'location', loc.id))}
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
      ) : <EmptyWithAction icon="radar" text={t('noLocationsYet')} action={add} />}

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
    </div>
  )
}

type JsonForm = { kind: 'module' | 'targets'; edit: boolean; key: string; json: string; title: string }

// ProbingSettings is how probes check: the check profiles, then the target sets that say what each
// group of probe locations checks. Settings renders it as one of its sections.
export function ProbingSettings({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const refresh = () => setRev(n => n + 1)
  const resource = useResource<MonitoringData>('/monitors', rev)
  const changes = useChanges(t, refresh)
  const [form, setForm] = useState<JsonForm | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  const version = data.version
  const targetKeys = Object.keys(data.targets || {}).sort()

  function openModule(edit?: ModuleRow) {
    changes.setErrMsg('')
    setForm({
      kind: 'module',
      edit: !!edit,
      key: edit?.name || '',
      title: edit ? `${t('editCheckProfile')}: ${edit.name}` : t('addCheckProfile'),
      json: JSON.stringify(edit ? edit.raw : { prober: 'http', timeout: '10s', http: { method: 'GET', valid_status_codes: [200] } }, null, 2),
    })
  }
  function openTargets(key?: string) {
    changes.setErrMsg('')
    setForm({
      kind: 'targets',
      edit: !!key,
      key: key || 'all/services',
      title: key ? `${t('editTargetSet')}: ${key}` : t('addTargetSet'),
      json: JSON.stringify(key ? data?.targets[key] : [{ targets: ['https://example.com/healthz'], labels: { service: 'example.com', module: 'http_2xx', severity: 'critical' } }], null, 2),
    })
  }
  const addProfile = data.canWrite ? <AddButton primary={false} label={t('addCheckProfile')} onClick={() => openModule()} /> : undefined
  const addTargets = data.canWrite ? <AddButton primary={false} label={t('addTargetSet')} onClick={() => openTargets()} /> : undefined
  const pageError = changes.errMsg && !form ? changes.errMsg : ''

  return (
    <div className="section-stack">
      {pageError && <div className="operation-error" role="alert">{pageError}</div>}

      <section className="panel table-panel" aria-labelledby="check-profiles">
        <div className="panel-head">
          <h2 id="check-profiles">{t('checkProfiles')}</h2>
          {data.modules.length > 0 && addProfile}
        </div>
        {data.modules.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('kind')}</th>
                  <th scope="col">{t('timeout')}</th>
                  {data.canWrite && <th scope="col">{t('actions')}</th>}
                </tr>
              </thead>
              <tbody>
                {data.modules.map(mod => (
                  <tr key={mod.name}>
                    <td><code className="mono-text">{mod.name}</code></td>
                    <td><span className="mono-text">{[mod.prober, mod.method].filter(Boolean).join(' · ') || '—'}</span></td>
                    <td>{mod.timeout || '—'}</td>
                    {data.canWrite && (
                      <td>
                        <RowActions
                          t={t}
                          busy={changes.busy}
                          onEdit={() => openModule(mod)}
                          onDelete={() => void changes.run(() => deleteConfig(csrf, version, 'module', mod.name))}
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : <div className="panel-pad"><EmptyWithAction icon="sliders" text={t('noCheckProfiles')} action={addProfile} /></div>}
      </section>

      <section className="panel table-panel" aria-labelledby="target-sets">
        <div className="panel-head">
          <h2 id="target-sets">{t('targetSets')}</h2>
          {targetKeys.length > 0 && addTargets}
        </div>
        {targetKeys.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('checkedTargets')}</th>
                  {data.canWrite && <th scope="col">{t('actions')}</th>}
                </tr>
              </thead>
              <tbody>
                {targetKeys.map(key => {
                  const groups = Array.isArray(data.targets[key]) ? data.targets[key] as { targets?: string[] }[] : []
                  const targets = groups.flatMap(g => g.targets || [])
                  return (
                    <tr key={key}>
                      <td><code className="mono-text">{key}</code></td>
                      <td>
                        {targets.slice(0, 2).map(u => <span key={u} className="row-sub mono-text">{u}</span>)}
                        {targets.length > 2 && <span className="row-sub">+{targets.length - 2}</span>}
                      </td>
                      {data.canWrite && (
                        <td>
                          <RowActions
                            t={t}
                            busy={changes.busy}
                            onEdit={() => openTargets(key)}
                            onDelete={() => void changes.run(() => deleteConfig(csrf, version, 'targets', key))}
                          />
                        </td>
                      )}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        ) : <div className="panel-pad"><EmptyWithAction icon="layers" text={t('noTargetSets')} action={addTargets} /></div>}
      </section>

      <Modal open={!!form} title={form?.title || ''} wide onClose={() => setForm(null)}>
        {form && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              let parsed: unknown
              try {
                parsed = JSON.parse(form.json)
              } catch (parseErr) {
                changes.setErrMsg(parseErr instanceof Error ? parseErr.message : t('failed'))
                return
              }
              const key = form.key.trim()
              void changes.run(() => putConfig(csrf, version, form.kind, key, parsed, `Save ${form.kind} ${key}`), () => setForm(null))
            }}
          >
            <FormError message={changes.errMsg} />
            <label className="field">
              <span>{t('name')}</span>
              <input value={form.key} disabled={form.edit} onChange={e => setForm({ ...form, key: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('configJson')}</span>
              <textarea
                className="mono-textarea"
                rows={12}
                value={form.json}
                onChange={e => setForm({ ...form, json: e.target.value })}
                spellCheck={false}
                required
              />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}

// MonitorDetailView is one HTTP monitor: what each probe location sees, its targets and its alerts.
export function MonitorDetailView({ service, csrf, t }: { service: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<MonitorDetailData>(`/monitors/${encodeURIComponent(service)}`, rev)
  const changes = useChanges(t, () => setRev(n => n + 1))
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

  async function deleteMonitor() {
    const ok = await changes.run(() => mutate('DELETE', `/monitors/${encodeURIComponent(service)}?if_version=${version}`, csrf))
    if (ok) navigate('/workspace/monitors')
  }

  function changeTargetMachine(tg: TargetGroupView, selection: string) {
    const [name, registration] = [selection.slice(0, selection.indexOf('/')), selection.slice(selection.indexOf('/') + 1)]
    const body = selection ? { if_version: version, machine: { name, registration } } : { if_version: version, clear: true }
    void changes.run(() => mutate('PUT', `/monitors/${encodeURIComponent(service)}/targets/${encodeURIComponent(tg.set)}/${tg.group}/machine`, csrf, body))
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={data.service}
        backHref="/workspace/monitors"
        backLabel={t('monitors')}
        badge={<Signal tone={data.tone} pulse={data.tone === 'danger'}>{data.state}</Signal>}
        actions={
          data.editable && data.editInput && (
            <>
              <button type="button" className="button" onClick={() => { changes.setErrMsg(''); setForm({ ...data.editInput! }) }}>
                <Icon name="sliders" size="xs" />
                <span>{t('edit')}</span>
              </button>
              <button type="button" className="button danger" disabled={changes.busy} onClick={() => void deleteMonitor()}>
                <span>{t('delete')}</span>
              </button>
            </>
          )
        }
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
                    <td><Signal tone={p.Tone}>{p.State}</Signal></td>
                    <td><code className="mono-text">{p.Instance}</code></td>
                    <td><span className="mono-text">{p.Module}</span></td>
                    <td>{p.Reason || p.Detail || p.Since || '—'}</td>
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
                    <td>{tg.scope || '—'}</td>
                    <td><span className="mono-text">{tg.module}</span></td>
                    <td>
                      {tg.canEditMachine && data.machines?.length ? (
                        <select
                          value={tg.machineSelection || ''}
                          disabled={changes.busy}
                          onChange={e => changeTargetMachine(tg, e.target.value)}
                          aria-label={t('designatedMachineCol')}
                        >
                          {data.machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
                        </select>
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
                    <td><Signal tone={a.SeverityTone}>{a.Severity}</Signal></td>
                    <td><Signal tone={a.StatusTone}>{a.Status}</Signal></td>
                    <td className="cell-when">{a.Since}</td>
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
            <div className="form-grid">
              <label className="field">
                <span>{t('severity')}</span>
                <select value={form.severity} onChange={e => setForm({ ...form, severity: e.target.value })}>
                  <SeverityOptions t={t} />
                </select>
              </label>
              {data.machines?.length ? (
                <label className="field">
                  <span>{t('designatedMachineOptional')}</span>
                  <select value={form.machine} onChange={e => setForm({ ...form, machine: e.target.value })}>
                    {data.machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
                  </select>
                </label>
              ) : null}
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setForm(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={changes.busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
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
