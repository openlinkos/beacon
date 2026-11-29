import { useState } from 'react'
import type { FormEvent } from 'react'
import type { Label, OptionItem, Probe, Tone } from './api'
import { APIError, mutate } from './api'
import { CopyBlock, Empty, Loading, Modal, PageHeading, Signal, Tabs } from './components'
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
  description?: string
  enrolled: boolean
}

type ResourceRow = {
  name: string
  kind: string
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
  services: MonitorServiceRow[]
  heartbeats: HeartbeatRow[]
  resources: ResourceRow[]
  locations: LocationRow[]
  modules: ModuleRow[]
  targets: Record<string, unknown>
  scopes: OptionItem[]
  httpModules: string[]
  machines: OptionItem[]
}

type EnrollResult = {
  name: string
  token: string
  kind: string
  subject?: string
  expires: string
}

type TargetGroupView = {
  Set: string
  Group: number
  Module: string
  ProbedBy: string
  Severity: string
  Visibility: string
  Targets: string[]
  Machine: string
  MachineHref?: string
  CanEditMachine: boolean
  MachineSelection?: string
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
  machines: OptionItem[]
}

export function MonitorsView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const tab = params.get('tab') || 'http'
  const [rev, setRev] = useState(0)
  const resource = useResource<MonitoringData>('/monitors', rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [httpModal, setHttpModal] = useState<{ mode: 'add' | 'edit'; data: MonitorEdit } | null>(null)
  const [hbModal, setHbModal] = useState<{ edit: boolean; name: string; maxAge: string; severity: string; machine: string; description: string } | null>(null)
  const [resModal, setResModal] = useState<{ edit: boolean; name: string; kind: string; expires: string; note: string } | null>(null)
  const [locModal, setLocModal] = useState<{ edit: boolean; id: string; name: string; region: string; network: string; standby: boolean } | null>(null)
  const [jsonModal, setJsonModal] = useState<{ kind: 'module' | 'targets'; edit: boolean; key: string; json: string; title: string } | null>(null)
  const [secretModal, setSecretModal] = useState<EnrollResult | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  function switchTab(next: string) {
    navigate(next === 'http' ? '/workspace/monitors' : `/workspace/monitors?tab=${encodeURIComponent(next)}`)
  }

  function openAddHttp() {
    setErrMsg('')
    setHttpModal({
      mode: 'add',
      data: {
        service: '',
        url: 'https://',
        scope: data?.scopes?.[0]?.Value || 'external',
        module: data?.httpModules?.[0] || 'http_2xx',
        severity: 'critical',
        machine: '',
      },
    })
  }

  async function saveHttpMonitor(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!httpModal || !data) return
    setBusy(true)
    setErrMsg('')
    try {
      const payload = {
        version: data.version,
        service: httpModal.data.service,
        url: httpModal.data.url,
        scope: httpModal.data.scope,
        module: httpModal.data.module,
        severity: httpModal.data.severity,
        machine: httpModal.data.machine,
      }
      if (httpModal.mode === 'edit') {
        await mutate('PUT', `/monitors/${encodeURIComponent(httpModal.data.service)}`, csrf, payload)
      } else {
        await mutate('POST', '/monitors', csrf, payload)
      }
      setHttpModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function removeHttpMonitor(svc: string) {
    if (!data) return
    setBusy(true)
    try {
      await mutate('DELETE', `/monitors/${encodeURIComponent(svc)}?if_version=${data.version}`, csrf)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function putConfigItem(kind: string, key: string, value: unknown, note: string, close: () => void) {
    if (!data) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('PUT', `/config/${encodeURIComponent(kind)}/${encodeURIComponent(key)}`, csrf, {
        value,
        note,
        if_version: data.version,
      })
      close()
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function deleteConfigItem(kind: string, key: string) {
    if (!data) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('DELETE', `/config/${encodeURIComponent(kind)}/${encodeURIComponent(key)}?if_version=${data.version}`, csrf)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function issueNodeToken(kind: 'probe' | 'heartbeat', subject: string, rotate: boolean) {
    setBusy(true)
    setErrMsg('')
    try {
      const res = await mutate<EnrollResult>('POST', '/enrolments', csrf, { kind, subject, rotate })
      setSecretModal(res)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  const targetKeys = Object.keys(data.targets || {}).sort()

  return (
    <div className="page-stack">
      <PageHeading
        title={t('monitors')}
        actions={
          data.canWrite && (
            <>
              {tab === 'http' && (
                <button type="button" className="button primary" onClick={openAddHttp}>
                  <Icon name="plus" size="xs" />
                  <span>{t('addMonitor')}</span>
                </button>
              )}
              {tab === 'heartbeats' && (
                <button
                  type="button"
                  className="button primary"
                  onClick={() => {
                    setErrMsg('')
                    setHbModal({ edit: false, name: '', maxAge: '24h', severity: 'critical', machine: '', description: '' })
                  }}
                >
                  <Icon name="plus" size="xs" />
                  <span>{t('addHeartbeat')}</span>
                </button>
              )}
              {tab === 'resources' && (
                <button
                  type="button"
                  className="button primary"
                  onClick={() => {
                    setErrMsg('')
                    setResModal({ edit: false, name: '', kind: 'domain', expires: '', note: '' })
                  }}
                >
                  <Icon name="plus" size="xs" />
                  <span>{t('addResource')}</span>
                </button>
              )}
              {tab === 'locations' && (
                <button
                  type="button"
                  className="button primary"
                  onClick={() => {
                    setErrMsg('')
                    setLocModal({ edit: false, id: '', name: '', region: '', network: '', standby: false })
                  }}
                >
                  <Icon name="plus" size="xs" />
                  <span>{t('addLocation')}</span>
                </button>
              )}
              {tab === 'modules' && (
                <button
                  type="button"
                  className="button primary"
                  onClick={() => {
                    setErrMsg('')
                    setJsonModal({
                      kind: 'module',
                      edit: false,
                      key: '',
                      title: t('addModule'),
                      json: JSON.stringify({ prober: 'http', timeout: '10s', http: { method: 'GET', valid_status_codes: [200] } }, null, 2),
                    })
                  }}
                >
                  <Icon name="plus" size="xs" />
                  <span>{t('addModule')}</span>
                </button>
              )}
              {tab === 'targets' && (
                <button
                  type="button"
                  className="button primary"
                  onClick={() => {
                    setErrMsg('')
                    setJsonModal({
                      kind: 'targets',
                      edit: false,
                      key: 'external/services',
                      title: t('addTargetSet'),
                      json: JSON.stringify([{ targets: ['https://example.com/healthz'], labels: { service: 'example', module: 'http_2xx', severity: 'critical' } }], null, 2),
                    })
                  }}
                >
                  <Icon name="plus" size="xs" />
                  <span>{t('addTargetSet')}</span>
                </button>
              )}
            </>
          )
        }
      />

      <Tabs
        active={tab}
        onChange={switchTab}
        ariaLabel={t('monitors')}
        tabs={[
          { id: 'http', label: t('tabHttpMonitors'), icon: 'activity', count: data.services.length },
          { id: 'heartbeats', label: t('tabHeartbeats'), icon: 'clock', count: data.heartbeats.length },
          { id: 'resources', label: t('tabResources'), icon: 'shield', count: data.resources.length },
          { id: 'locations', label: t('tabLocations'), icon: 'globe', count: data.locations.length },
          { id: 'modules', label: t('tabModules'), icon: 'sliders', count: data.modules.length },
          { id: 'targets', label: t('tabTargetSets'), icon: 'layers', count: targetKeys.length },
        ]}
      />

      {(data.probeError || errMsg) && (
        <div className="operation-error" role="alert">{errMsg || data.probeError}</div>
      )}

      {tab === 'http' && (
        data.services.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('service')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('endpointUrl')}</th>
                    <th scope="col">{t('probeScope')}</th>
                    <th scope="col">{t('severity')}</th>
                    <th scope="col">{t('lastChecked')}</th>
                    {data.canWrite && <th scope="col">{t('actions')}</th>}
                  </tr>
                </thead>
                <tbody>
                  {data.services.map(svc => (
                    <tr key={svc.service}>
                      <td>
                        <Link className="row-title" href={`/workspace/monitors/${encodeURIComponent(svc.service)}`}>
                          {svc.service}
                        </Link>
                        {svc.alertId && (
                          <Link className="row-sub" href={`/workspace/alerts/${encodeURIComponent(svc.alertId)}`}>
                            {svc.alert}
                          </Link>
                        )}
                      </td>
                      <td>
                        <Signal tone={svc.tone} pulse={svc.tone === 'danger'}>{svc.state}</Signal>
                        {svc.reason && <span className="row-sub">{svc.reason}</span>}
                      </td>
                      <td>
                        <code>{svc.target}</code>
                        {svc.more && <span className="row-sub">{svc.more}</span>}
                      </td>
                      <td><span className="mono-chip">{svc.scope}</span> · <span className="mono-chip">{svc.module}</span></td>
                      <td><Signal tone={svc.severityTone}>{svc.severity}</Signal></td>
                      <td className="cell-when">{svc.checked || svc.since || '—'}</td>
                      {data.canWrite && (
                        <td>
                          <div className="row-btns">
                            {svc.editable && svc.editInput && (
                              <>
                                <button
                                  type="button"
                                  className="button btn-sm"
                                  onClick={() => {
                                    setErrMsg('')
                                    setHttpModal({ mode: 'edit', data: { ...svc.editInput! } })
                                  }}
                                >
                                  {t('edit')}
                                </button>
                                <button
                                  type="button"
                                  className="button btn-sm danger"
                                  disabled={busy}
                                  onClick={() => void removeHttpMonitor(svc.service)}
                                >
                                  {t('delete')}
                                </button>
                              </>
                            )}
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="activity">{t('noMonitors')}</Empty>
      )}

      {tab === 'heartbeats' && (
        data.heartbeats.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('maxAge')}</th>
                    <th scope="col">{t('lastSuccess')}</th>
                    <th scope="col">{t('severity')}</th>
                    <th scope="col">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.heartbeats.map(hb => (
                    <tr key={hb.name}>
                      <td>
                        <strong>{hb.name}</strong>
                        {hb.description && <span className="row-sub">{hb.description}</span>}
                      </td>
                      <td><Signal tone={hb.tone}>{hb.state}</Signal></td>
                      <td><code>{hb.maxAge}</code></td>
                      <td className="cell-when">{hb.last || '—'}</td>
                      <td>{hb.severity}</td>
                      <td>
                        <div className="row-btns">
                          {data.canEnroll && (
                            <button
                              type="button"
                              className="button btn-sm"
                              disabled={busy}
                              onClick={() => void issueNodeToken('heartbeat', hb.name, hb.enrolled)}
                            >
                              {hb.enrolled ? t('rotateNodeToken') : t('enrollNode')}
                            </button>
                          )}
                          {data.canWrite && (
                            <>
                              <button
                                type="button"
                                className="button btn-sm"
                                onClick={() => {
                                  setErrMsg('')
                                  setHbModal({
                                    edit: true,
                                    name: hb.name,
                                    maxAge: hb.maxAgeRaw,
                                    severity: hb.severityRaw || 'critical',
                                    machine: hb.machine || '',
                                    description: hb.description || '',
                                  })
                                }}
                              >
                                {t('edit')}
                              </button>
                              <button
                                type="button"
                                className="button btn-sm danger"
                                disabled={busy}
                                onClick={() => void deleteConfigItem('heartbeat', hb.name)}
                              >
                                {t('delete')}
                              </button>
                            </>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="clock">{t('noHeartbeats')}</Empty>
      )}

      {tab === 'resources' && (
        data.resources.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('kind')}</th>
                    <th scope="col">{t('expires')}</th>
                    <th scope="col">{t('note')}</th>
                    {data.canWrite && <th scope="col">{t('actions')}</th>}
                  </tr>
                </thead>
                <tbody>
                  {data.resources.map(res => (
                    <tr key={res.name}>
                      <td><strong>{res.name}</strong></td>
                      <td><code className="mono-chip">{res.kind}</code></td>
                      <td>
                        <Signal tone={res.tone || 'success'}>
                          {res.expires}{res.left ? ` (${res.left})` : ''}
                        </Signal>
                      </td>
                      <td>{res.note || '—'}</td>
                      {data.canWrite && (
                        <td>
                          <div className="row-btns">
                            <button
                              type="button"
                              className="button btn-sm"
                              onClick={() => {
                                setErrMsg('')
                                setResModal({ edit: true, name: res.name, kind: res.kind, expires: res.expires, note: res.note || '' })
                              }}
                            >
                              {t('edit')}
                            </button>
                            <button
                              type="button"
                              className="button btn-sm danger"
                              disabled={busy}
                              onClick={() => void deleteConfigItem('resource', res.name)}
                            >
                              {t('delete')}
                            </button>
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="shield">{t('noResources')}</Empty>
      )}

      {tab === 'locations' && (
        data.locations.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('locationId')}</th>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('region')}</th>
                    <th scope="col">{t('reporting')}</th>
                    <th scope="col">{t('expires')}</th>
                    <th scope="col">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.locations.map(loc => (
                    <tr key={loc.id}>
                      <td><code>{loc.id}</code></td>
                      <td>
                        <strong>{loc.name}</strong>
                        {loc.network && <span className="row-sub">{loc.network}</span>}
                      </td>
                      <td>{loc.region}</td>
                      <td>
                        <Signal tone={loc.reporting ? 'success' : loc.standby ? 'info' : 'warning'}>
                          {loc.reporting ? t('reporting') : loc.standby ? t('standby') : t('none')}
                        </Signal>
                        {loc.lastReport && <span className="row-sub">{loc.lastReport}</span>}
                      </td>
                      <td className="cell-when">{loc.tokenExpires || '—'}</td>
                      <td>
                        <div className="row-btns">
                          {data.canEnroll && (
                            <button
                              type="button"
                              className="button btn-sm"
                              disabled={busy}
                              onClick={() => void issueNodeToken('probe', loc.id, loc.enrolled)}
                            >
                              {loc.enrolled ? t('rotateNodeToken') : t('enrollNode')}
                            </button>
                          )}
                          {data.canWrite && (
                            <>
                              <button
                                type="button"
                                className="button btn-sm"
                                onClick={() => {
                                  setErrMsg('')
                                  setLocModal({
                                    edit: true,
                                    id: loc.id,
                                    name: loc.name,
                                    region: loc.regionRaw || loc.region,
                                    network: loc.network || '',
                                    standby: loc.standby,
                                  })
                                }}
                              >
                                {t('edit')}
                              </button>
                              <button
                                type="button"
                                className="button btn-sm danger"
                                disabled={busy}
                                onClick={() => void deleteConfigItem('location', loc.id)}
                              >
                                {t('delete')}
                              </button>
                            </>
                          )}
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="globe">{t('noLocations')}</Empty>
      )}

      {tab === 'modules' && (
        data.modules.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('prober')}</th>
                    <th scope="col">{t('timeout')}</th>
                    {data.canWrite && <th scope="col">{t('actions')}</th>}
                  </tr>
                </thead>
                <tbody>
                  {data.modules.map(mod => (
                    <tr key={mod.name}>
                      <td><code>{mod.name}</code></td>
                      <td><span className="mono-chip">{mod.prober}</span>{mod.method ? ` · ${mod.method}` : ''}</td>
                      <td>{mod.timeout || '—'}</td>
                      {data.canWrite && (
                        <td>
                          <div className="row-btns">
                            <button
                              type="button"
                              className="button btn-sm"
                              onClick={() => {
                                setErrMsg('')
                                setJsonModal({
                                  kind: 'module',
                                  edit: true,
                                  key: mod.name,
                                  title: `${t('editModule')}: ${mod.name}`,
                                  json: JSON.stringify(mod.raw, null, 2),
                                })
                              }}
                            >
                              {t('edit')}
                            </button>
                            <button
                              type="button"
                              className="button btn-sm danger"
                              disabled={busy}
                              onClick={() => void deleteConfigItem('module', mod.name)}
                            >
                              {t('delete')}
                            </button>
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="sliders">{t('noMatches')}</Empty>
      )}

      {tab === 'targets' && (
        targetKeys.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    {data.canWrite && <th scope="col">{t('actions')}</th>}
                  </tr>
                </thead>
                <tbody>
                  {targetKeys.map(key => (
                    <tr key={key}>
                      <td><code>{key}</code></td>
                      {data.canWrite && (
                        <td>
                          <div className="row-btns">
                            <button
                              type="button"
                              className="button btn-sm"
                              onClick={() => {
                                setErrMsg('')
                                setJsonModal({
                                  kind: 'targets',
                                  edit: true,
                                  key,
                                  title: `${t('editTargetSet')}: ${key}`,
                                  json: JSON.stringify(data.targets[key], null, 2),
                                })
                              }}
                            >
                              {t('edit')}
                            </button>
                            <button
                              type="button"
                              className="button btn-sm danger"
                              disabled={busy}
                              onClick={() => void deleteConfigItem('targets', key)}
                            >
                              {t('delete')}
                            </button>
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="layers">{t('noMatches')}</Empty>
      )}

      {/* HTTP Monitor Modal */}
      <Modal
        open={!!httpModal}
        title={httpModal?.mode === 'edit' ? t('editMonitor') : t('addMonitor')}
        onClose={() => setHttpModal(null)}
      >
        {httpModal && (
          <form className="ws-form" onSubmit={e => void saveHttpMonitor(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('service')}</span>
              <input
                value={httpModal.data.service}
                disabled={httpModal.mode === 'edit'}
                onChange={e => setHttpModal({ ...httpModal, data: { ...httpModal.data, service: e.target.value } })}
                placeholder="api.example.com"
                required
              />
            </label>
            <label className="field">
              <span>{t('endpointUrl')}</span>
              <input
                type="url"
                value={httpModal.data.url}
                onChange={e => setHttpModal({ ...httpModal, data: { ...httpModal.data, url: e.target.value } })}
                placeholder="https://api.example.com/healthz"
                required
              />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('probeScope')}</span>
                <select
                  value={httpModal.data.scope}
                  onChange={e => setHttpModal({ ...httpModal, data: { ...httpModal.data, scope: e.target.value } })}
                >
                  {data.scopes.map(sc => <option key={sc.Value} value={sc.Value}>{sc.Label}</option>)}
                </select>
              </label>
              <label className="field">
                <span>{t('checkModule')}</span>
                <select
                  value={httpModal.data.module}
                  onChange={e => setHttpModal({ ...httpModal, data: { ...httpModal.data, module: e.target.value } })}
                >
                  {data.httpModules.map(m => <option key={m} value={m}>{m}</option>)}
                </select>
              </label>
            </div>
            <div className="form-grid">
              <label className="field">
                <span>{t('severity')}</span>
                <select
                  value={httpModal.data.severity}
                  onChange={e => setHttpModal({ ...httpModal, data: { ...httpModal.data, severity: e.target.value } })}
                >
                  <option value="critical">{t('severityCritical')}</option>
                  <option value="warning">{t('severityWarning')}</option>
                  <option value="info">{t('severityInfo')}</option>
                </select>
              </label>
              <label className="field">
                <span>{t('designatedMachine')}</span>
                <select
                  value={httpModal.data.machine}
                  onChange={e => setHttpModal({ ...httpModal, data: { ...httpModal.data, machine: e.target.value } })}
                >
                  {data.machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
                </select>
              </label>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setHttpModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Heartbeat Modal */}
      <Modal
        open={!!hbModal}
        title={hbModal?.edit ? t('editHeartbeat') : t('addHeartbeat')}
        onClose={() => setHbModal(null)}
      >
        {hbModal && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              void putConfigItem(
                'heartbeat',
                hbModal.name.trim(),
                {
                  name: hbModal.name.trim(),
                  max_age: hbModal.maxAge.trim(),
                  severity: hbModal.severity,
                  machine: hbModal.machine.trim() || undefined,
                  description: hbModal.description.trim() || undefined,
                },
                `Save heartbeat ${hbModal.name.trim()}`,
                () => setHbModal(null),
              )
            }}
          >
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('name')}</span>
              <input
                value={hbModal.name}
                disabled={hbModal.edit}
                onChange={e => setHbModal({ ...hbModal, name: e.target.value })}
                placeholder="nightly-backup"
                required
              />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('maxAge')}</span>
                <input
                  value={hbModal.maxAge}
                  onChange={e => setHbModal({ ...hbModal, maxAge: e.target.value })}
                  placeholder="24h"
                  required
                />
              </label>
              <label className="field">
                <span>{t('severity')}</span>
                <select value={hbModal.severity} onChange={e => setHbModal({ ...hbModal, severity: e.target.value })}>
                  <option value="critical">{t('severityCritical')}</option>
                  <option value="warning">{t('severityWarning')}</option>
                  <option value="info">{t('severityInfo')}</option>
                </select>
              </label>
            </div>
            <label className="field">
              <span>{t('description')}</span>
              <input value={hbModal.description} onChange={e => setHbModal({ ...hbModal, description: e.target.value })} />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setHbModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Expiring Resource Modal */}
      <Modal
        open={!!resModal}
        title={resModal?.edit ? t('editResource') : t('addResource')}
        onClose={() => setResModal(null)}
      >
        {resModal && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              void putConfigItem(
                'resource',
                resModal.name.trim(),
                {
                  name: resModal.name.trim(),
                  kind: resModal.kind,
                  expires: resModal.expires.trim(),
                  note: resModal.note.trim() || undefined,
                },
                `Save resource ${resModal.name.trim()}`,
                () => setResModal(null),
              )
            }}
          >
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('name')}</span>
              <input
                value={resModal.name}
                disabled={resModal.edit}
                onChange={e => setResModal({ ...resModal, name: e.target.value })}
                placeholder="example.com"
                required
              />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('kind')}</span>
                <select value={resModal.kind} onChange={e => setResModal({ ...resModal, kind: e.target.value })}>
                  <option value="domain">{t('resDomain')}</option>
                  <option value="certificate">{t('resCert')}</option>
                  <option value="contract">{t('resContract')}</option>
                  <option value="license">{t('resLicense')}</option>
                </select>
              </label>
              <label className="field">
                <span>{t('expiresDate')}</span>
                <input
                  value={resModal.expires}
                  onChange={e => setResModal({ ...resModal, expires: e.target.value })}
                  placeholder="2027-12-31"
                  required
                />
              </label>
            </div>
            <label className="field">
              <span>{t('note')}</span>
              <input value={resModal.note} onChange={e => setResModal({ ...resModal, note: e.target.value })} />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setResModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Probe Location Modal */}
      <Modal
        open={!!locModal}
        title={locModal?.edit ? t('editLocation') : t('addLocation')}
        onClose={() => setLocModal(null)}
      >
        {locModal && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              void putConfigItem(
                'location',
                locModal.id.trim(),
                {
                  id: locModal.id.trim(),
                  name: locModal.name.trim(),
                  region: locModal.region.trim(),
                  network: locModal.network.trim() || undefined,
                  standby: locModal.standby || undefined,
                },
                `Save probe location ${locModal.id.trim()}`,
                () => setLocModal(null),
              )
            }}
          >
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <div className="form-grid">
              <label className="field">
                <span>{t('locationId')}</span>
                <input
                  value={locModal.id}
                  disabled={locModal.edit}
                  onChange={e => setLocModal({ ...locModal, id: e.target.value })}
                  placeholder="hk-bgp"
                  required
                />
              </label>
              <label className="field">
                <span>{t('name')}</span>
                <input
                  value={locModal.name}
                  onChange={e => setLocModal({ ...locModal, name: e.target.value })}
                  placeholder="Hong Kong BGP"
                  required
                />
              </label>
            </div>
            <div className="form-grid">
              <label className="field">
                <span>{t('region')}</span>
                <input
                  value={locModal.region}
                  onChange={e => setLocModal({ ...locModal, region: e.target.value })}
                  placeholder="international"
                  required
                />
              </label>
              <label className="field">
                <span>{t('network')}</span>
                <input
                  value={locModal.network}
                  onChange={e => setLocModal({ ...locModal, network: e.target.value })}
                  placeholder="bgp"
                />
              </label>
            </div>
            <label className="choice">
              <input
                type="checkbox"
                checked={locModal.standby}
                onChange={e => setLocModal({ ...locModal, standby: e.target.checked })}
              />
              <span>{t('standby')}</span>
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setLocModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Module / Target Set JSON Modal */}
      <Modal open={!!jsonModal} title={jsonModal?.title || ''} wide onClose={() => setJsonModal(null)}>
        {jsonModal && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              try {
                const parsed: unknown = JSON.parse(jsonModal.json)
                void putConfigItem(jsonModal.kind, jsonModal.key.trim(), parsed, `Save ${jsonModal.kind} ${jsonModal.key.trim()}`, () => setJsonModal(null))
              } catch (parseErr) {
                setErrMsg(parseErr instanceof Error ? parseErr.message : t('failed'))
              }
            }}
          >
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('name')}</span>
              <input
                value={jsonModal.key}
                disabled={jsonModal.edit}
                onChange={e => setJsonModal({ ...jsonModal, key: e.target.value })}
                required
              />
            </label>
            <label className="field">
              <span>{t('jsonConfig')}</span>
              <textarea
                className="mono-textarea"
                rows={12}
                value={jsonModal.json}
                onChange={e => setJsonModal({ ...jsonModal, json: e.target.value })}
                spellCheck={false}
                required
              />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setJsonModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* One-Time Node Token Modal */}
      <Modal open={!!secretModal} title={t('oneTimeSecret')} wide onClose={() => setSecretModal(null)}>
        {secretModal && (
          <div className="ws-form">
            <CopyBlock
              title={secretModal.name}
              label={secretModal.expires}
              code={secretModal.token}
              copyLabel={t('copy')}
              copiedLabel={t('copied')}
            />
            {secretModal.kind === 'probe' && secretModal.subject && (
              <CopyBlock
                title="beacon-probe"
                code={`beacon-probe agent -gateway https://beacon.example.com:17006 -location ${secretModal.subject} -token-file /etc/beacon/probe.token`}
                copyLabel={t('copy')}
                copiedLabel={t('copied')}
              />
            )}
            <div className="modal-actions">
              <button type="button" className="button primary" onClick={() => setSecretModal(null)}>{t('close')}</button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}

export function MonitorDetailView({ service, csrf, t }: { service: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<MonitorDetailData>(`/monitors/${encodeURIComponent(service)}`, rev)
  const [editOpen, setEditOpen] = useState(false)
  const [form, setForm] = useState<MonitorEdit | null>(null)
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  async function saveEdit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!form || !data) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('PUT', `/monitors/${encodeURIComponent(service)}`, csrf, {
        version: data.version,
        service: form.service,
        url: form.url,
        scope: form.scope,
        module: form.module,
        severity: form.severity,
        machine: form.machine,
      })
      setEditOpen(false)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function deleteMonitor() {
    if (!data) return
    setBusy(true)
    try {
      await mutate('DELETE', `/monitors/${encodeURIComponent(service)}?if_version=${data.version}`, csrf)
      navigate('/workspace/monitors')
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
      setBusy(false)
    }
  }

  async function changeTargetMachine(tg: TargetGroupView, selection: string) {
    if (!data) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate(
        'PUT',
        `/monitors/${encodeURIComponent(service)}/targets/${encodeURIComponent(tg.Set)}/${tg.Group}/machine`,
        csrf,
        {
          if_version: data.version,
          machine: selection || '',
          service,
          targets: tg.Targets,
        },
      )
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
        title={data.service}
        backHref="/workspace/monitors"
        backLabel={t('monitors')}
        badge={<Signal tone={data.tone} pulse={data.tone === 'danger'}>{data.state}</Signal>}
        actions={
          data.editable && data.editInput && (
            <>
              <button
                type="button"
                className="button"
                onClick={() => {
                  setForm({ ...data.editInput! })
                  setEditOpen(true)
                }}
              >
                <Icon name="sliders" size="xs" />
                <span>{t('edit')}</span>
              </button>
              <button type="button" className="button danger" disabled={busy} onClick={() => void deleteMonitor()}>
                <span>{t('delete')}</span>
              </button>
            </>
          )
        }
      />

      {(data.probeError || errMsg) && <div className="operation-error" role="alert">{errMsg || data.probeError}</div>}

      {data.expected > 0 && (
        <section className="panel">
          <div className="panel-head">
            <h2>{t('coverage')}</h2>
            <Signal tone={data.fresh === data.expected ? 'success' : 'warning'}>{`${data.fresh} / ${data.expected}`}</Signal>
          </div>
          <div className="coverage">
            <meter value={data.fresh} min={0} max={data.expected} />
          </div>
        </section>
      )}

      <section className="panel table-panel">
        <div className="panel-head">
          <h2>{t('probes')}</h2>
        </div>
        {data.probes?.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('location')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('endpointUrl')}</th>
                  <th scope="col">{t('checkModule')}</th>
                  <th scope="col">{t('reason')}</th>
                </tr>
              </thead>
              <tbody>
                {data.probes.map((p, i) => (
                  <tr key={`${p.Location}-${p.Instance}-${i}`}>
                    <td><strong>{p.Location}</strong></td>
                    <td><Signal tone={p.Tone}>{p.State}</Signal></td>
                    <td><code>{p.Instance}</code></td>
                    <td><span className="mono-chip">{p.Module}</span></td>
                    <td>{p.Reason || p.Detail || p.Since || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : <Empty icon="globe">{t('none')}</Empty>}
      </section>

      {data.targets?.length ? (
        <section className="panel table-panel">
          <div className="panel-head">
            <h2>{t('tabTargetSets')}</h2>
          </div>
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('endpointUrl')}</th>
                  <th scope="col">{t('probeScope')}</th>
                  <th scope="col">{t('checkModule')}</th>
                  <th scope="col">{t('designatedMachine')}</th>
                </tr>
              </thead>
              <tbody>
                {data.targets.map(tg => (
                  <tr key={`${tg.Set}-${tg.Group}`}>
                    <td>{tg.Targets.map(u => <code key={u} className="mono-chip">{u}</code>)}</td>
                    <td>{tg.ProbedBy}</td>
                    <td><code>{tg.Module}</code></td>
                    <td>
                      {tg.CanEditMachine ? (
                        <select
                          value={tg.MachineSelection || ''}
                          disabled={busy}
                          onChange={e => void changeTargetMachine(tg, e.target.value)}
                          aria-label={t('designatedMachine')}
                        >
                          {data.machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
                        </select>
                      ) : tg.MachineHref ? (
                        <Link href={tg.MachineHref.replace('/console/machines/', '/workspace/machines/')}>{tg.Machine}</Link>
                      ) : (
                        <span>{tg.Machine || '—'}</span>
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

      <Modal open={editOpen} title={t('editMonitor')} onClose={() => setEditOpen(false)}>
        {form && (
          <form className="ws-form" onSubmit={e => void saveEdit(e)}>
            <label className="field">
              <span>{t('endpointUrl')}</span>
              <input type="url" value={form.url} onChange={e => setForm({ ...form, url: e.target.value })} required />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('severity')}</span>
                <select value={form.severity} onChange={e => setForm({ ...form, severity: e.target.value })}>
                  <option value="critical">{t('severityCritical')}</option>
                  <option value="warning">{t('severityWarning')}</option>
                  <option value="info">{t('severityInfo')}</option>
                </select>
              </label>
              <label className="field">
                <span>{t('designatedMachine')}</span>
                <select value={form.machine} onChange={e => setForm({ ...form, machine: e.target.value })}>
                  {data.machines.map(m => <option key={m.Value} value={m.Value}>{m.Label}</option>)}
                </select>
              </label>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setEditOpen(false)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}

// Placeholder until the monitoring area's ProbingSettings lands (dropped at merge): its modules and target sets.
export function ProbingSettings({ t }: { csrf: string; t: Label }) {
  return <Empty icon="radar">{`${t('tabModules')} · ${t('tabTargetSets')}`}</Empty>
}
