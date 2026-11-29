import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import type { Label, Tone } from './api'
import { APIError, mutate } from './api'
import { Empty, Loading, Modal, PageHeading, Signal, useConfirm } from './components'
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

// StatusPagesView manages the public status pages.
export function StatusPagesView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<StatusPagesData>('/status-pages', rev)
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [pageModal, setPageModal] = useState<{ name: string; title: string; publicUrl: string; compName: string; compTitle: string; compService: string } | null>(null)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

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

  function openCreate() {
    setErrMsg('')
    setPageModal({
      name: 'public',
      title: '',
      publicUrl: '',
      compName: 'api',
      compTitle: 'API',
      compService: data?.availableServices[0] || '',
    })
  }

  const create = data.canWrite ? (
    <button type="button" className="button primary" onClick={openCreate}>
      <Icon name="plus" size="xs" />
      <span>{t('createStatusPageAction')}</span>
    </button>
  ) : undefined

  return (
    <div className="page-stack">
      <PageHeading title={t('statusPages')} actions={create} />

      {errMsg && !pageModal && <div className="operation-error" role="alert">{errMsg}</div>}

      {data.pages.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('components')}</th>
                  <th scope="col">{t('openIncidents')}</th>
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
                      <span className="row-sub mono-text">{pg.name}</span>
                    </td>
                    <td data-label={t('state')}><Signal tone={pg.tone}>{pg.state}</Signal></td>
                    <td data-label={t('components')}>{pg.components}</td>
                    <td data-label={t('openIncidents')}>{pg.incidents}</td>
                    <td data-label={t('publicUrl')}>
                      <a href={pg.publicPath} target="_blank" rel="noopener" className="text-action">
                        <span>{pg.url || pg.publicPath}</span>
                        <Icon name="external-link" size="xs" />
                      </a>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : <EmptyState icon="globe" text={t('noStatusPagesYet')} actionLabel={data.canWrite ? t('createStatusPageAction') : undefined} onAction={openCreate} />}

      <Modal open={!!pageModal} title={t('createStatusPageAction')} onClose={() => setPageModal(null)}>
        {pageModal && (
          <form className="ws-form" onSubmit={e => void createStatusPage(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <div className="form-grid">
              <label className="field">
                <span>{t('pageTitle')}</span>
                <input
                  value={pageModal.title}
                  onChange={e => setPageModal({ ...pageModal, title: e.target.value })}
                  placeholder="Example status"
                  required
                />
              </label>
              <label className="field">
                <span>{t('idField')}</span>
                <input
                  value={pageModal.name}
                  onChange={e => setPageModal({ ...pageModal, name: e.target.value })}
                  placeholder="public"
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
                <span>{t('firstComponent')}</span>
                <input
                  value={pageModal.compTitle}
                  onChange={e => setPageModal({ ...pageModal, compTitle: e.target.value, compName: e.target.value.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || pageModal.compName })}
                  placeholder="API"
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
    </div>
  )
}

// MaintenanceView manages planned maintenance: while one is in progress, alerts for its services are
// silenced and its status pages say so.
export function MaintenanceView({ csrf, t }: { csrf: string; t: Label }) {
  const [rev, setRev] = useState(0)
  const resource = useResource<StatusPagesData>('/status-pages', rev)
  const [busy, setBusy] = useState(false)
  const [errMsg, setErrMsg] = useState('')
  const [maintModal, setMaintModal] = useState<{ title: string; description: string; services: string[]; starts: string; ends: string } | null>(null)
  const [confirm, confirmDialog] = useConfirm(t)

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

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

  // Ending a window in progress, or cancelling one not yet started, is asked first: alerts change at once.
  function endMaint(m: MaintenanceItem) {
    const upcoming = new Date(m.startsIso) > new Date()
    confirm({
      title: (upcoming ? t('cancelMaintenanceTitle') : t('endMaintenanceTitle')).replace('{name}', m.title),
      consequence: upcoming ? t('cancelMaintenanceConfirm') : t('endMaintenanceConfirm'),
      confirmLabel: upcoming ? t('cancelMaintenance') : t('endNow'),
      run: async () => {
        await mutate('DELETE', `/maintenance/${encodeURIComponent(m.id)}`, csrf)
        setRev(n => n + 1)
      },
    })
  }

  function openSchedule() {
    setErrMsg('')
    const win = defaultMaintWindow()
    setMaintModal({ title: '', description: '', services: data?.availableServices.slice(0, 1) || [], starts: win.starts, ends: win.ends })
  }

  const schedule = data.canMaintain ? (
    <button type="button" className="button primary" onClick={openSchedule}>
      <Icon name="plus" size="xs" />
      <span>{t('scheduleMaintenanceAction')}</span>
    </button>
  ) : undefined

  return (
    <div className="page-stack">
      <PageHeading title={t('maintenance')} actions={schedule} />

      {errMsg && !maintModal && <div className="operation-error" role="alert">{errMsg}</div>}

      {data.maintenance.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('name')}</th>
                  <th scope="col">{t('state')}</th>
                  <th scope="col">{t('affectedServicesCol')}</th>
                  <th scope="col">{t('startsAt')}</th>
                  <th scope="col">{t('endsAt')}</th>
                  {data.canMaintain && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
                </tr>
              </thead>
              <tbody>
                {data.maintenance.map(m => (
                  <tr key={m.id}>
                    <td>
                      <strong>{m.title}</strong>
                      {m.description && <span className="row-sub">{m.description}</span>}
                    </td>
                    <td data-label={t('state')}><Signal tone={m.tone}>{m.status}</Signal></td>
                    <td data-label={t('affectedServicesCol')}>
                      <div className="pill-row">
                        {m.services.map(s => <code key={s} className="mono-chip">{s}</code>)}
                      </div>
                    </td>
                    <td data-label={t('startsAt')} className="cell-when">{m.starts}</td>
                    <td data-label={t('endsAt')} className="cell-when">{m.ends}</td>
                    {data.canMaintain && (
                      <td className="cell-actions">
                        {m.canEnd && (
                          <button type="button" className="button btn-sm danger" disabled={busy} onClick={() => endMaint(m)}>
                            {new Date(m.startsIso) > new Date() ? t('cancelMaintenance') : t('endNow')}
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
      ) : <EmptyState icon="calendar-clock" text={t('noMaintenanceYet')} actionLabel={data.canMaintain ? t('scheduleMaintenanceAction') : undefined} onAction={openSchedule} />}

      <Modal open={!!maintModal} title={t('scheduleMaintenanceAction')} onClose={() => setMaintModal(null)}>
        {maintModal && (
          <form className="ws-form" onSubmit={e => void scheduleMaint(e)}>
            {errMsg && <p className="operation-error" role="alert">{errMsg}</p>}
            <label className="field">
              <span>{t('name')}</span>
              <input value={maintModal.title} onChange={e => setMaintModal({ ...maintModal, title: e.target.value })} required />
            </label>
            <label className="field">
              <span>{t('description')}</span>
              <textarea rows={3} value={maintModal.description} onChange={e => setMaintModal({ ...maintModal, description: e.target.value })} />
            </label>
            <fieldset>
              <legend>{t('affectedServicesCol')}</legend>
              {data.availableServices.map(svc => (
                <label key={svc} className="choice">
                  <input
                    type="checkbox"
                    checked={maintModal.services.includes(svc)}
                    onChange={e => {
                      const next = e.target.checked ? [...maintModal.services, svc] : maintModal.services.filter(x => x !== svc)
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
                <input type="datetime-local" value={maintModal.starts} onChange={e => setMaintModal({ ...maintModal, starts: e.target.value })} required />
              </label>
              <label className="field">
                <span>{t('endsAt')}</span>
                <input type="datetime-local" value={maintModal.ends} onChange={e => setMaintModal({ ...maintModal, ends: e.target.value })} required />
              </label>
            </div>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setMaintModal(null)}>{t('cancel')}</button>
              <button type="submit" className="button primary" disabled={busy}>{t('save')}</button>
            </div>
          </form>
        )}
      </Modal>
      {confirmDialog}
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
  const [confirm, confirmDialog] = useConfirm(t)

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

  function removePage() {
    if (!data) return
    const version = data.version
    confirm({
      title: t('deleteStatusPageTitle').replace('{name}', data.title),
      consequence: t('deleteStatusPageConfirm'),
      confirmLabel: t('delete'),
      run: async () => {
        await mutate('DELETE', `/status-pages/${encodeURIComponent(name)}?if_version=${version}`, csrf)
        navigate('/workspace/status-pages')
      },
    })
  }

  function removeComponent(index: number, title: string, component: string) {
    if (!data) return
    const def = data.definition
    const version = data.version
    confirm({
      title: t('removeComponentTitle').replace('{name}', title),
      consequence: t('removeComponentConfirm'),
      confirmLabel: t('remove'),
      run: async () => {
        await mutate('PUT', `/status-pages/${encodeURIComponent(name)}`, csrf, {
          name,
          value: { ...def, components: def.components.filter((_, i) => i !== index) },
          note: `Remove component ${component}`,
          if_version: version,
        })
        setRev(n => n + 1)
      },
    })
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
              <span>{t('viewPublicPage')}</span>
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
                  <span>{t('addComponentAction')}</span>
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
                <button type="button" className="button danger" disabled={busy} onClick={removePage}>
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
        <a className="mono-chip" href={data.feedPath} target="_blank" rel="noopener">{t('atomFeed')}</a>
        <a className="mono-chip" href={data.badgePath} target="_blank" rel="noopener">{t('svgBadgeLink')}</a>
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
                  <th scope="col">{t('availability90')}</th>
                  <th scope="col">{t('service')}</th>
                  {data.canWrite && <th scope="col" className="cell-actions"><span className="sr-only">{t('actions')}</span></th>}
                </tr>
              </thead>
              <tbody>
                {data.components.map((comp, idx) => (
                  <tr key={comp.name}>
                    <td>
                      <strong>{comp.title}</strong>
                      <span className="row-sub"><code>{comp.name}</code></span>
                    </td>
                    <td data-label={t('componentGroup')}>{comp.group || '—'}</td>
                    <td data-label={t('state')}><Signal tone={comp.tone}>{comp.state}</Signal></td>
                    <td data-label={t('availability90')}>{comp.availability || '—'}</td>
                    <td data-label={t('service')}>
                      <div className="pill-row">
                        {comp.services.map(s => <code key={s} className="mono-chip">{s}</code>)}
                      </div>
                    </td>
                    {data.canWrite && (
                      <td className="cell-actions">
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
                              onClick={() => removeComponent(idx, comp.title || comp.name, comp.name)}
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
        ) : <div className="panel-pad"><Empty icon="layers">{t('noComponents')}</Empty></div>}
      </section>

      {/* Component Add/Edit Modal */}
      <Modal
        open={!!compModal}
        title={compModal && compModal.editIndex >= 0 ? t('editComponent') : t('addComponentAction')}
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
                <span>{t('pageTitle')}</span>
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
      <Modal open={!!editPageModal} title={t('editStatusPageAction')} onClose={() => setEditPageModal(null)}>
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
              <span>{t('pageTitle')}</span>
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
      {confirmDialog}
    </div>
  )
}
