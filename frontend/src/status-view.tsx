import { useState } from 'react'
import type { FormEvent } from 'react'
import type { Label, Tone } from './api'
import { APIError, mutate } from './api'
import { Empty, Loading, Modal, PageHeading, Signal, Tabs } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

type StatusComponentDef = {
  name: string
  title?: string
  group?: string
  service?: string
  services?: string[]
}

type StatusPageDef = {
  name: string
  title?: string
  public_url?: string
  languages?: string[]
  components: StatusComponentDef[]
}

type StatusPageItem = {
  name: string
  title: string
  publicPath: string
  url: string
  state: string
  tone: Tone
  components: number
  incidents: number
  maintenance: number
  languages: string[]
  definition: StatusPageDef
}

type MaintenanceItem = {
  id: string
  title: string
  description?: string
  services: string[]
  starts: string
  ends: string
  startsIso: string
  endsIso: string
  status: string
  tone: Tone
  by: string
  canEnd: boolean
}

type StatusPagesData = {
  version: number
  canWrite: boolean
  canMaintain: boolean
  pages: StatusPageItem[]
  maintenance: MaintenanceItem[]
  availableServices: string[]
}

type StatusPageDetailData = {
  name: string
  title: string
  version: number
  canWrite: boolean
  state: string
  tone: Tone
  summary: string
  publicPath: string
  jsonPath: string
  feedPath: string
  badgePath: string
  definition: StatusPageDef
  components: {
    name: string
    title: string
    group?: string
    state: string
    tone: Tone
    availability?: string
    services: string[]
  }[]
  incidents: { ID: string; Title: string; Status: string; Severity: string; StartedAt: string }[] | null
  maintenance: { ID: string; Title: string; Status: string; StartsAt: string; EndsAt: string }[] | null
  availableServices: string[]
}

function defaultMaintWindow(): { starts: string; ends: string } {
  const now = new Date()
  now.setMinutes(0, 0, 0)
  const start = new Date(now.getTime() + 3600_000)
  const end = new Date(start.getTime() + 2 * 3600_000)
  const fmt = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
  return { starts: fmt(start), ends: fmt(end) }
}

export function StatusPagesView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  const params = new URLSearchParams(query)
  const tab = params.get('tab') || 'pages'
  const [rev, setRev] = useState(0)
  const resource = useResource<StatusPagesData>('/status-pages', rev)

  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [pageModal, setPageModal] = useState<{ name: string; title: string; publicUrl: string; compName: string; compTitle: string; compService: string } | null>(null)
  const [maintModal, setMaintModal] = useState<{ title: string; description: string; services: string[]; starts: string; ends: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  function switchTab(next: string) {
    navigate(next === 'pages' ? '/workspace/status-pages' : `/workspace/status-pages?tab=${encodeURIComponent(next)}`)
  }

  async function createStatusPage(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!pageModal || !data) return
    setBusy(true)
    setErrMsg('')
    try {
      const def: StatusPageDef = {
        name: pageModal.name.trim(),
        title: pageModal.title.trim() || pageModal.name.trim(),
        public_url: pageModal.publicUrl.trim() || undefined,
        languages: ['zh', 'en'],
        components: [
          {
            name: pageModal.compName.trim(),
            title: pageModal.compTitle.trim() || pageModal.compName.trim(),
            services: [pageModal.compService],
          },
        ],
      }
      await mutate('POST', '/status-pages', csrf, {
        name: def.name,
        value: def,
        note: `Create status page ${def.name}`,
        if_version: data.version,
      })
      setPageModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function scheduleMaint(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!maintModal) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('POST', '/maintenance', csrf, {
        title: maintModal.title.trim(),
        description: maintModal.description.trim(),
        services: maintModal.services,
        starts_at: new Date(maintModal.starts).toISOString(),
        ends_at: new Date(maintModal.ends).toISOString(),
      })
      setMaintModal(null)
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function endMaint(id: string) {
    setBusy(true)
    try {
      await mutate('DELETE', `/maintenance/${encodeURIComponent(id)}`, csrf)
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
        title={t('statusPages')}
        actions={
          <>
            {tab === 'pages' && data.canWrite && (
              <button
                type="button"
                className="button primary"
                onClick={() => {
                  setErrMsg('')
                  setPageModal({
                    name: 'public',
                    title: '',
                    publicUrl: '',
                    compName: 'core-api',
                    compTitle: 'API',
                    compService: data.availableServices[0] || '',
                  })
                }}
              >
                <Icon name="plus" size="xs" />
                <span>{t('createStatusPage')}</span>
              </button>
            )}
            {tab === 'maintenance' && data.canMaintain && (
              <button
                type="button"
                className="button primary"
                onClick={() => {
                  setErrMsg('')
                  const win = defaultMaintWindow()
                  setMaintModal({
                    title: '',
                    description: '',
                    services: data.availableServices.slice(0, 1),
                    starts: win.starts,
                    ends: win.ends,
                  })
                }}
              >
                <Icon name="plus" size="xs" />
                <span>{t('scheduleMaintenance')}</span>
              </button>
            )}
          </>
        }
      />

      <Tabs
        active={tab}
        onChange={switchTab}
        ariaLabel={t('statusPages')}
        tabs={[
          { id: 'pages', label: t('tabPages'), icon: 'globe', count: data.pages.length },
          { id: 'maintenance', label: t('tabMaintenance'), icon: 'timer', count: data.maintenance.length },
        ]}
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}

      {tab === 'pages' ? (
        data.pages.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('components')}</th>
                    <th scope="col">{t('alerts')}</th>
                    <th scope="col">{t('publicUrl')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.pages.map(pg => (
                    <tr key={pg.name}>
                      <td>
                        <Link className="row-title" href={`/workspace/status-pages/${encodeURIComponent(pg.name)}`}>
                          {pg.title}
                        </Link>
                        <span className="row-sub"><code>{pg.name}</code></span>
                      </td>
                      <td><Signal tone={pg.tone}>{pg.state}</Signal></td>
                      <td>{pg.components}</td>
                      <td>{pg.incidents}</td>
                      <td>
                        <a href={pg.publicPath} target="_blank" rel="noopener" className="text-action">
                          <span>{pg.publicPath}</span>
                          <Icon name="external-link" size="xs" />
                        </a>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="globe">{t('noStatusPages')}</Empty>
      ) : (
        data.maintenance.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('name')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('affectedServices')}</th>
                    <th scope="col">{t('startsAt')}</th>
                    <th scope="col">{t('endsAt')}</th>
                    <th scope="col">{t('actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.maintenance.map(m => (
                    <tr key={m.id}>
                      <td>
                        <strong>{m.title}</strong>
                        {m.description && <span className="row-sub">{m.description}</span>}
                      </td>
                      <td><Signal tone={m.tone}>{m.status}</Signal></td>
                      <td>
                        <div className="pill-row">
                          {m.services.map(s => <code key={s} className="mono-chip">{s}</code>)}
                        </div>
                      </td>
                      <td className="cell-when">{m.starts}</td>
                      <td className="cell-when">{m.ends}</td>
                      <td>
                        {m.canEnd ? (
                          <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => void endMaint(m.id)}>
                            {t('endMaintenance')}
                          </button>
                        ) : <span className="muted-dash">—</span>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="timer">{t('noMaintenance')}</Empty>
      )}

      {/* Create Status Page Modal */}
      <Modal open={!!pageModal} title={t('createStatusPage')} onClose={() => setPageModal(null)}>
        {pageModal && (
          <form className="ws-form" onSubmit={e => void createStatusPage(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input
                  value={pageModal.name}
                  onChange={e => setPageModal({ ...pageModal, name: e.target.value })}
                  placeholder="public"
                  required
                />
              </label>
              <label className="field">
                <span>{t('brandTitle')}</span>
                <input
                  value={pageModal.title}
                  onChange={e => setPageModal({ ...pageModal, title: e.target.value })}
                  placeholder="Example Service Status"
                  required
                />
              </label>
            </div>
            <label className="field">
              <span>{t('publicUrl')}</span>
              <input
                type="url"
                value={pageModal.publicUrl}
                onChange={e => setPageModal({ ...pageModal, publicUrl: e.target.value })}
                placeholder="https://status.example.com"
              />
            </label>
            <div className="form-grid">
              <label className="field">
                <span>{t('addComponent')}</span>
                <input
                  value={pageModal.compName}
                  onChange={e => setPageModal({ ...pageModal, compName: e.target.value })}
                  placeholder="api"
                  required
                />
              </label>
              <label className="field">
                <span>{t('service')}</span>
                {data.availableServices.length ? (
                  <select
                    value={pageModal.compService}
                    onChange={e => setPageModal({ ...pageModal, compService: e.target.value })}
                  >
                    {data.availableServices.map(s => <option key={s} value={s}>{s}</option>)}
                  </select>
                ) : (
                  <input
                    value={pageModal.compService}
                    onChange={e => setPageModal({ ...pageModal, compService: e.target.value })}
                    required
                  />
                )}
              </label>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setPageModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('create')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Schedule Maintenance Modal */}
      <Modal open={!!maintModal} title={t('scheduleMaintenance')} onClose={() => setMaintModal(null)}>
        {maintModal && (
          <form className="ws-form" onSubmit={e => void scheduleMaint(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('name')}</span>
              <input
                value={maintModal.title}
                onChange={e => setMaintModal({ ...maintModal, title: e.target.value })}
                required
              />
            </label>
            <label className="field">
              <span>{t('description')}</span>
              <textarea
                rows={3}
                value={maintModal.description}
                onChange={e => setMaintModal({ ...maintModal, description: e.target.value })}
              />
            </label>
            <fieldset>
              <legend>{t('affectedServices')}</legend>
              {data.availableServices.map(svc => (
                <label key={svc} className="choice">
                  <input
                    type="checkbox"
                    checked={maintModal.services.includes(svc)}
                    onChange={e => {
                      const next = e.target.checked
                        ? [...maintModal.services, svc]
                        : maintModal.services.filter(x => x !== svc)
                      setMaintModal({ ...maintModal, services: next })
                    }}
                  />
                  <span>{svc}</span>
                </label>
              ))}
            </fieldset>
            <div className="form-grid">
              <label className="field">
                <span>{t('startsAt')}</span>
                <input
                  type="datetime-local"
                  value={maintModal.starts}
                  onChange={e => setMaintModal({ ...maintModal, starts: e.target.value })}
                  required
                />
              </label>
              <label className="field">
                <span>{t('endsAt')}</span>
                <input
                  type="datetime-local"
                  value={maintModal.ends}
                  onChange={e => setMaintModal({ ...maintModal, ends: e.target.value })}
                  required
                />
              </label>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setMaintModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}

export function StatusPageDetailView({ name, csrf, t }: { name: string; csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<StatusPageDetailData>(`/status-pages/${encodeURIComponent(name)}`, rev)
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [compModal, setCompModal] = useState<{ editIndex: number; name: string; title: string; group: string; services: string[] } | null>(null)
  const [editPageModal, setEditPageModal] = useState<{ title: string; publicUrl: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  async function saveDefinition(nextDef: StatusPageDef, note: string, close?: () => void) {
    if (!data) return
    setBusy(true)
    setErrMsg('')
    try {
      await mutate('PUT', `/status-pages/${encodeURIComponent(name)}`, csrf, {
        name,
        value: nextDef,
        note,
        if_version: data.version,
      })
      close?.()
      setRev(n => n + 1)
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  async function removePage() {
    if (!data) return
    setBusy(true)
    try {
      await mutate('DELETE', `/status-pages/${encodeURIComponent(name)}?if_version=${data.version}`, csrf)
      navigate('/workspace/status-pages')
    } catch (err) {
      setErrMsg(err instanceof APIError ? err.message : t('failed'))
      setBusy(false)
    }
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={data.title}
        backHref="/workspace/status-pages"
        backLabel={t('statusPages')}
        badge={<Signal tone={data.tone}>{data.state}</Signal>}
        actions={
          <>
            <a className="button" href={data.publicPath} target="_blank" rel="noopener">
              <Icon name="external-link" size="xs" />
              <span>{data.publicPath}</span>
            </a>
            {data.canWrite && (
              <>
                <button
                  type="button"
                  className="button primary"
                  onClick={() => {
                    setErrMsg('')
                    setCompModal({
                      editIndex: -1,
                      name: '',
                      title: '',
                      group: '',
                      services: (data.availableServices || []).slice(0, 1),
                    })
                  }}
                >
                  <Icon name="plus" size="xs" />
                  <span>{t('addComponent')}</span>
                </button>
                <button
                  type="button"
                  className="button"
                  onClick={() => {
                    setErrMsg('')
                    setEditPageModal({
                      title: data.definition.title || data.title,
                      publicUrl: data.definition.public_url || '',
                    })
                  }}
                >
                  {t('edit')}
                </button>
                <button type="button" className="button danger" disabled={busy} onClick={() => void removePage()}>
                  {t('delete')}
                </button>
              </>
            )}
          </>
        }
      />

      {errMsg && <div className="operation-error" role="alert">{errMsg}</div>}

      <div className="pill-row">
        <a className="mono-chip" href={data.jsonPath} target="_blank" rel="noopener">JSON</a>
        <a className="mono-chip" href={data.feedPath} target="_blank" rel="noopener">Atom</a>
        <a className="mono-chip" href={data.badgePath} target="_blank" rel="noopener">{t('svgBadge')}</a>
      </div>

      <section className="panel table-panel">
        <div className="panel-head">
          <h2>{t('components')}</h2>
        </div>
        {data.components.length ? (
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('componentGroup')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('availability90d')}</th>
                  <th scope="col">{t('service')}</th>
                  {data.canWrite && <th scope="col">{t('actions')}</th>}
                </tr>
              </thead>
              <tbody>
                {data.components.map((comp, idx) => (
                  <tr key={comp.name}>
                    <td>
                      <strong>{comp.title}</strong>
                      <span className="row-sub"><code>{comp.name}</code></span>
                    </td>
                    <td>{comp.group || '—'}</td>
                    <td><Signal tone={comp.tone}>{comp.state}</Signal></td>
                    <td>{comp.availability || '—'}</td>
                    <td>
                      <div className="pill-row">
                        {comp.services.map(s => <code key={s} className="mono-chip">{s}</code>)}
                      </div>
                    </td>
                    {data.canWrite && (
                      <td>
                        <div className="row-btns">
                          <button
                            type="button"
                            className="button btn-sm"
                            onClick={() => {
                              setErrMsg('')
                              setCompModal({
                                editIndex: idx,
                                name: comp.name,
                                title: comp.title,
                                group: comp.group || '',
                                services: comp.services,
                              })
                            }}
                          >
                            {t('edit')}
                          </button>
                          {data.definition.components.length > 1 && (
                            <button
                              type="button"
                              className="button btn-sm danger"
                              disabled={busy}
                              onClick={() => {
                                const nextComps = data.definition.components.filter((_, i) => i !== idx)
                                void saveDefinition({ ...data.definition, components: nextComps }, `Remove component ${comp.name}`)
                              }}
                            >
                              {t('remove')}
                            </button>
                          )}
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : <Empty icon="layers">{t('none')}</Empty>}
      </section>

      {/* Component Add/Edit Modal */}
      <Modal
        open={!!compModal}
        title={compModal && compModal.editIndex >= 0 ? t('edit') : t('addComponent')}
        onClose={() => setCompModal(null)}
      >
        {compModal && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              const entry: StatusComponentDef = {
                name: compModal.name.trim(),
                title: compModal.title.trim() || compModal.name.trim(),
                group: compModal.group.trim() || undefined,
                services: compModal.services,
              }
              const list = [...(data.definition.components || [])]
              if (compModal.editIndex >= 0) list[compModal.editIndex] = entry
              else list.push(entry)
              void saveDefinition({ ...data.definition, components: list }, `Update component ${entry.name}`, () => setCompModal(null))
            }}
          >
            <div className="form-grid">
              <label className="field">
                <span>{t('name')}</span>
                <input
                  value={compModal.name}
                  disabled={compModal.editIndex >= 0}
                  onChange={e => setCompModal({ ...compModal, name: e.target.value })}
                  placeholder="api"
                  required
                />
              </label>
              <label className="field">
                <span>{t('brandTitle')}</span>
                <input
                  value={compModal.title}
                  onChange={e => setCompModal({ ...compModal, title: e.target.value })}
                  placeholder="Core API"
                  required
                />
              </label>
            </div>
            <label className="field">
              <span>{t('componentGroup')}</span>
              <input value={compModal.group} onChange={e => setCompModal({ ...compModal, group: e.target.value })} />
            </label>
            <fieldset>
              <legend>{t('service')}</legend>
              {(data.availableServices || []).map(svc => (
                <label key={svc} className="choice">
                  <input
                    type="checkbox"
                    checked={compModal.services.includes(svc)}
                    onChange={e => {
                      const next = e.target.checked
                        ? [...compModal.services, svc]
                        : compModal.services.filter(x => x !== svc)
                      setCompModal({ ...compModal, services: next })
                    }}
                  />
                  <span>{svc}</span>
                </label>
              ))}
            </fieldset>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setCompModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>

      {/* Edit Status Page Metadata Modal */}
      <Modal open={!!editPageModal} title={t('editStatusPage')} onClose={() => setEditPageModal(null)}>
        {editPageModal && (
          <form
            className="ws-form"
            onSubmit={e => {
              e.preventDefault()
              void saveDefinition(
                {
                  ...data.definition,
                  title: editPageModal.title.trim(),
                  public_url: editPageModal.publicUrl.trim() || undefined,
                },
                `Update status page ${name}`,
                () => setEditPageModal(null),
              )
            }}
          >
            <label className="field">
              <span>{t('brandTitle')}</span>
              <input value={editPageModal.title} onChange={e => setEditPageModal({ ...editPageModal, title: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('publicUrl')}</span>
              <input
                type="url"
                value={editPageModal.publicUrl}
                onChange={e => setEditPageModal({ ...editPageModal, publicUrl: e.target.value })}
                placeholder="https://status.example.com"
              />
            </label>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setEditPageModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  )
}
