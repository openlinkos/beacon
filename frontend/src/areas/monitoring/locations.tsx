// Probe locations: the places the checks run from. A list, with whether each reports, when its latest check came, how
// many monitors it checks and how many fail from it now, whose rows open one in a dialog, to see or change it and to
// issue its probe's token. Beacon's own location (beacon, the list's builtin) runs its probe in Beacon and has no
// token: its dialog has the settings that name it and turn it on, which the heading's menu opens while it is off. REST:
// /config/locations (with if_version), /config/resources (when its machine expires), /monitors (with the latest checks of each), /tokens, /enrolments,
// /settings/probe.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { durationMillis } from '../../lib/duration'
import { useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, navigate, useFormLink } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Mono, PageHeader, SkeletonRows, copyText, toast, useConfirm, useDraft, useOpen } from '../../ui'
import type { Column, Labels } from '../../ui'
import type { Section } from '../platform/settings-form'
import { ExpiryModal, isOver } from './expiry'
import type { Expiring, ExpiringList } from './expiry'
import { onlyHere, ownAddress, ownLocation, regionWords, RowName } from './shared'
import type { Location, MonitorItem, MonitorList } from './shared'

type Row = Location & { builtin: boolean; monitors: number; failing: number; last?: string; late: boolean; machine?: Expiring; over: boolean }

// checkedFrom reports whether a monitor is checked from a location: every one unless it names some, or their regions.
function checkedFrom(m: MonitorItem, l: Location): boolean {
  if (m.type === 'push' || m.type === 'group') return false
  if (!m.locations?.length && !m.regions?.length) return !l.standby
  return !!m.locations?.includes(l.id) || !!m.regions?.includes(l.region)
}

// row is a location with what the monitors say of it: it is late when its latest check is older than three of its
// quickest monitor's, and five minutes. The vps of its name among what expires is its machine: once that is over, its
// results are refused.
function row(l: Location, builtin: boolean, monitors: MonitorItem[], resources: Expiring[]): Row {
  const own = monitors.filter(m => checkedFrom(m, l))
  const last = own.flatMap(m => m.state.beats ?? []).filter(b => b.location === l.id).map(b => b.at).sort((a, b) => Date.parse(b) - Date.parse(a))[0]
  const every = Math.min(...own.filter(m => !m.paused).map(m => m.interval))
  const machine = resources.find(r => r.name === l.id && r.kind === 'vps')
  return {
    ...l, builtin, machine, over: !!machine && isOver(machine), monitors: own.length, failing: own.filter(m => m.state.failing?.includes(l.id)).length, last,
    late: !!last && Number.isFinite(every) && Date.now() - Date.parse(last) > Math.max(3 * every, 300) * 1000,
  }
}


// Issued is a new token of a location's probe, shown once, with the address the probe uses and the command that
// starts it with Docker, in which BEACON_ADDRESS stands for an address Beacon does not know.
type Issued = { secret: string; gateway?: string; command?: string }
// ProbeToken is what GET /tokens says of a probe's token.
type ProbeToken = { name: string; created: string; created_by?: string; expires: string; expired: boolean }

export function LocationsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const canWrite = useCan('config:write')
  const readsOwn = useCan('config:write|accounts:write') && me.features.settings && me.kind !== 'agent'
  const list = useResource<{ version: number; builtin?: string; locations?: Location[] }>('/config/locations', { interval: 60_000 })
  const monitors = useResource<MonitorList>('/monitors', { interval: 30_000, query: { beats: 100 } })
  const resources = useResource<ExpiringList>('/config/resources', { interval: 60_000 })
  const [adding, toggleAdding, closeAdding] = useOpen()
  useFormLink('add', () => { if (!adding) toggleAdding() }, canWrite)
  const rows: Row[] | undefined = list.data && (list.data.locations ?? []).map(l => row(l, l.id === list.data?.builtin, monitors.data?.monitors ?? [], resources.data?.resources ?? []))
  const open = (id: string) => navigate(href('/locations/' + encodeURIComponent(id)) + location.search)
  const close = () => navigate(href('/locations') + location.search)
  const shown = selected ? rows?.find(l => l.id === selected) : undefined

  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('Location'), primary: true, value: l => l.name + ' ' + l.id,
      render: l => (
        <RowName mark={<Mark icon={l.builtin ? 'radar' : 'map-pin'} size="sm" quiet />} name={l.name || l.id}
          sub={[l.builtin ? t('Built-in') : t(regionWords[l.region] ?? l.region), l.network].filter(Boolean).join(' · ')} />
      ),
    },
    {
      key: 'state', header: t('State'), width: '130px', keep: true, searchable: false, value: l => (l.over ? 0 : l.last ? (l.late ? 1 : 3) : 2),
      render: l => monitors.data && <LocationState l={l} />,
    },
    {
      key: 'last', header: t('Latest check'), width: '150px', searchable: false, value: l => l.last,
      render: l => l.last && <time dateTime={l.last} title={format.dateTime(l.last)}>{format.relative(l.last)}</time>,
    },
    { key: 'monitors', header: t('Monitors'), width: '110px', align: 'end', phone: false, searchable: false },
    {
      key: 'failing', header: t('Failing monitors'), width: '120px', align: 'end', searchable: false,
      render: l => (l.failing ? <span className="pill-status danger">{l.failing}</span> : <span className="muted-text">0</span>),
    },
  ]

  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={!!adding} onClick={() => toggleAdding()}>
      <Icon name="plus" size="xs" />
      <span>{t('Add location')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Probe locations')} actions={add}
        menu={readsOwn && list.data && !list.data.builtin ? [{ label: t('Checks from Beacon'), icon: 'radar', onSelect: () => open(ownLocation) }] : undefined} />
      <DataTable
        label={t('Probe locations')}
        rows={rows}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={l => l.id}
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search locations')}
        onRowClick={l => open(l.id)}
        activeKey={selected}
        empty={<EmptyState icon="map-pin" title={t('No probe locations')} action={add} />}
      />
      {adding && <LocationForm version={list.data?.version ?? 0} editable onClose={closeAdding} onSaved={async id => { closeAdding(); await list.reload(); open(id) }} />}
      {selected && list.data && (readsOwn && selected === ownLocation && (!shown || shown.builtin)
        ? <OwnLocationForm location={shown} onClose={close} onSaved={list.reload} />
        : shown
        ? <LocationForm key={shown.id} location={shown} version={list.data.version} editable={canWrite && !shown.builtin} onClose={close} onSaved={async () => { await list.reload() }} onDeleted={async () => { close(); await list.reload() }} />
        : <Dialog title={selected} onClose={close}><EmptyState icon="search" title={t('No location {id}', { id: selected })} /></Dialog>)}
    </div>
  )
}

function LocationState({ l }: { l: Row }) {
  const { t } = useI18n()
  if (l.over) return <span className="pill-status danger">{t('Machine expired')}</span>
  if (!l.last) return <span className="pill-status neutral">{t('No data')}</span>
  return l.late ? <span className="pill-status danger">{t('Not reporting')}</span> : <span className="pill-status success">{t('Reporting')}</span>
}

function LocationForm({ location: loc, version, editable, onClose, onSaved, onDeleted }: {
  location?: Row
  version: number
  editable: boolean
  onClose: () => void
  onSaved: (id: string) => void | Promise<void>
  onDeleted?: () => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const called = useCalled()
  const me = useMe()
  const machinesWrite = useCan('machines:write')
  const configWrite = useCan('config:write')
  const canEnrol = machinesWrite && configWrite && me.kind !== 'agent'
  const [id, setID] = useState(loc?.id ?? '')
  const draft = useDraft({
    name: loc?.name ?? '', region: loc?.region ?? 'overseas', network: loc?.network ?? '',
    timeout: loc?.probe?.timeout ? String((durationMillis(loc.probe.timeout) ?? 0) / 1000) : '', // in seconds
    retries: loc?.probe?.retries ? String(loc.probe.retries) : '',
  }, version)
  const { value: { name, region, network, timeout, retries }, set } = draft
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [issued, setIssued] = useState<Issued | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  // Whether the location's probe has a token (probe-<id>): the token list says so to an admin, who sees
  // every token; to anyone else, the first Issue token's answer does.
  const admin = useCan('accounts:write')
  const tokens = useResource<{ tokens: ProbeToken[] }>(loc && canEnrol && admin ? '/tokens' : null)
  const [refused, setRefused] = useState(false)
  const [dating, toggleDating, closeDating] = useOpen()
  const token = tokens.data?.tokens.find(x => x.name === 'probe-' + loc?.id)
  const hasToken = !!token || refused
  const labels: Labels<typeof draft.value> = {
    name: t('Public name'), region: [t('Region'), r => t(regionWords[r] ?? r)], network: t('Network'), timeout: t('Least timeout (seconds)'), retries: t('Retries without an answer'),
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const key = (loc?.id ?? id).trim()
      const probe: Record<string, unknown> = {}
      if (Number(timeout)) probe.timeout = timeout + 's'
      if (retries) probe.retries = Number(retries)
      // Keep what this form does not show (a CDN node's address and rotation).
      const { builtin: _b, monitors: _m, failing: _f, last: _l, late: _t, machine: _x, over: _o, ...kept } = loc ?? ({} as Partial<Row>)
      await draft.save((_, version) => api.put('/config/locations/' + encodeURIComponent(key),
        { ...kept, id: key, name: name.trim(), region, network: network.trim() || undefined, probe: Object.keys(probe).length ? probe : undefined },
        { query: { if_version: version } }))
      toast(loc ? t('Location {name} saved', { name }) : t('Location {name} added', { name }))
      await onSaved(key)
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  async function enrol(rotate: boolean) {
    setBusy(true)
    try {
      const out = await api.post<Issued>('/enrolments', { kind: 'probe', subject: loc!.id, rotate })
      setIssued(out)
      void tokens.reload()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'enroll.exists') {
        setRefused(true)
        toast(t('The location has a token already.'), 'danger')
      } else {
        toast(errorText(err), 'danger')
      }
    } finally {
      setBusy(false)
    }
  }

  const rotate = () => confirm({
    title: t('Make a new token for {name}?', { name: loc!.name || loc!.id }),
    consequence: t('Its probe stops pushing until it is given the new token.'),
    confirmLabel: t('Make a new token'),
    run: () => enrol(true),
  })

  const remove = () => confirm({
    title: t('Remove the location {name}?', { name: loc!.name || loc!.id }),
    consequence: t('Monitors stop being checked from it, and those using it alone must choose another first.'),
    confirmLabel: t('Remove location'),
    run: async () => {
      await api.del('/config/locations/' + encodeURIComponent(loc!.id), { query: { if_version: version } })
      toast(t('Location {name} removed', { name: loc!.name || loc!.id }))
      await onDeleted?.()
    },
  })

  const command = (issued?.command ?? '').replace('BEACON_ADDRESS', ownAddress())
  return (
    <Dialog title={loc ? loc.name || loc.id : t('Add location')} subtitle={loc?.id} onClose={onClose} footer={editable && (
      <>
        {loc && <button type="button" className="button danger dialog-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Remove location')}</span></button>}
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="location-form" className="button primary" disabled={busy || (!!loc && !draft.changed) || !name.trim() || (!loc && !id.trim())}>{loc ? t('Save') : t('Add location')}</button>
      </>
    )}>
      {loc?.machine && (
        <div className="mon-banner" data-tone={loc.over ? 'danger' : undefined}>
          <span>
            {loc.over
              ? t('Its machine expired on {date}, so its results are refused.', { date: format.date(loc.machine.expires + 'T00:00') })
              : t('Its machine expires on {date}.', { date: format.date(loc.machine.expires + 'T00:00') })}
          </span>
          {configWrite && <button type="button" className="button btn-sm" aria-expanded={!!dating} onClick={() => toggleDating()}>{t('Change date')}</button>}
        </div>
      )}
      {!loc?.builtin && <form id="location-form" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable} className="mon-fieldset">
          {!loc && (
            <Field label={t('ID')} htmlFor="loc-id" help={t('Lower-case, such as edge-2, and fixed once saved.')}>
              <input id="loc-id" required value={id} spellCheck={false} onChange={e => setID(e.target.value.toLowerCase())} />
            </Field>
          )}
          <Field label={t('Public name')} htmlFor="loc-name" help={t('A place and a network, never a vendor.')}>
            <input id="loc-name" required value={name} placeholder="Germany - Frankfurt" onChange={e => set({ name: e.target.value })} />
          </Field>
          <div className="form-row">
            <Field label={t('Region')} htmlFor="loc-region" help={t('Overseas means outside mainland China.')}>
              <select id="loc-region" value={region} onChange={e => set({ region: e.target.value })}>
                {Object.keys(regionWords).map(r => <option key={r} value={r}>{t(regionWords[r])}</option>)}
              </select>
            </Field>
            <Field label={t('Network')} htmlFor="loc-network"><input id="loc-network" value={network} placeholder="BGP" onChange={e => set({ network: e.target.value })} /></Field>
          </div>
          <div className="form-row">
            <Field label={t('Least timeout (seconds)')} htmlFor="loc-timeout"><input id="loc-timeout" type="number" min={0} max={60} value={timeout} onChange={e => set({ timeout: e.target.value })} /></Field>
            <Field label={t('Retries without an answer')} htmlFor="loc-retries"><input id="loc-retries" type="number" min={0} max={2} value={retries} onChange={e => set({ retries: e.target.value })} /></Field>
          </div>
        </fieldset>
        <FormProblem draft={draft} labels={labels} error={problem} />
      </form>}
      {loc?.builtin && (
        <dl className="facts">
          <div><dt>{t('Region')}</dt><dd>{t(regionWords[loc.region] ?? loc.region)}</dd></div>
          {loc.network && <div><dt>{t('Network')}</dt><dd>{loc.network}</dd></div>}
        </dl>
      )}
      {loc && !loc.builtin && canEnrol && (
        <section className="mon-card">
          <h3 className="mon-section-title">{t('Probe token')}</h3>
          {issued
            ? (
              <>
                <p className="muted-text">{t('Shown once. Run it on the location’s machine, which needs Docker.')}</p>
                <pre className="mono-block">{command}</pre>
                <div className="button-row">
                  <button type="button" className="button btn-sm" onClick={() => void copyText(command, t('Copied'), true)}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
                </div>
                {onlyHere(ownAddress(issued.gateway)) && <p className="callout callout-warning">{t('Other machines cannot reach {address}. Change the public address first.', { address: ownAddress(issued.gateway) })}</p>}
                <p className="muted-text">{t('Without Docker, save the token to a file and run:')}</p>
                <Mono copy={s => void copyText(s, t('Copied'), true)}>{issued.secret}</Mono>
                <Mono copy={s => void copyText(s, t('Copied'))}>{`beacon-probe agent -gateway ${ownAddress(issued.gateway)} -token-file FILE`}</Mono>
              </>
            )
            : tokens.loading ? <SkeletonRows rows={1} /> : hasToken
              ? (
                <>
                  <p className="muted-text">
                    {token
                      ? (token.expired
                        ? t('Its token expired {when}.', { when: format.date(token.expires) })
                        : t('Its token was issued {when} by {who} and expires {expires}.', { when: format.date(token.created), who: called(token.created_by) || '—', expires: format.date(token.expires) }))
                      : t('The location has a token already.')}
                  </p>
                  <div className="button-row">
                    <button type="button" className="button btn-sm" disabled={busy} onClick={rotate}>{t('Make a new token')}</button>
                  </div>
                </>
              )
              : (
                <>
                  <p className="muted-text">{t('No token yet')}</p>
                  <div className="button-row">
                    <button type="button" className="button btn-sm" disabled={busy} onClick={() => void enrol(false)}>{t('Issue token')}</button>
                  </div>
                </>
              )}
        </section>
      )}
      {dating && loc && <ExpiryModal name={loc.id} onClose={closeDating} onSaved={() => undefined} />}
      {confirmDialog}
    </Dialog>
  )
}

type OwnProbe = { enabled: boolean; name: string; region: string }

// OwnLocationForm is Beacon's own location: whether it checks, and the name and region the public reads. While it is
// off, it is no location of the list.
function OwnLocationForm({ location: loc, onClose, onSaved }: { location?: Row; onClose: () => void; onSaved: () => Promise<unknown> }) {
  const { t } = useI18n()
  const canSave = useCan('accounts:write')
  const section = useResource<Section>('/settings/probe')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const saved = section.data?.settings.builtin_probe as OwnProbe | undefined
  const draft = useDraft<OwnProbe>({ enabled: saved?.enabled ?? false, name: saved?.name ?? '', region: saved?.region ?? '' }, section.data?.version)
  const { set } = draft
  const v = saved && draft.value

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!v) return
    setBusy(true)
    setProblem('')
    try {
      await draft.save((own, version) => api.patch('/settings/probe', { if_version: version, settings: { builtin_probe: { ...own, name: own.name?.trim() } } }))
      toast(t('Settings saved'))
      await onSaved()
      onClose()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={loc?.name || saved?.name || t('Checks from Beacon')} subtitle={ownLocation} onClose={onClose} footer={canSave && (
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="own-location-form" className="button primary" disabled={busy || !draft.changed || !v?.name.trim()}>{t('Save')}</button>
      </>
    )}>
      {section.error && <p className="operation-error" role="alert">{errorText(section.error)}</p>}
      {!v && !section.error && <SkeletonRows rows={3} />}
      {v && (
        <form id="own-location-form" className="ws-form" onSubmit={e => void save(e)}>
          <fieldset disabled={!canSave} className="mon-fieldset">
            <label className="choice">
              <input type="checkbox" checked={v.enabled} onChange={e => set({ enabled: e.target.checked })} />
              <span className="choice-text"><span>{t('Check from Beacon’s own server')}</span><small className="field-help">{t('Turn it off if a probe already runs on this server, or it counts twice.')}</small></span>
            </label>
            <Field label={t('Public name')} htmlFor="own-name" help={t('A place and a network, never a vendor.')}>
              <input id="own-name" required value={v.name} onChange={e => set({ name: e.target.value })} />
            </Field>
            <Field label={t('Region')} htmlFor="own-region" help={t('Overseas means outside mainland China.')}>
              <select id="own-region" value={v.region} onChange={e => set({ region: e.target.value })}>
                {Object.keys(regionWords).map(r => <option key={r} value={r}>{t(regionWords[r])}</option>)}
              </select>
            </Field>
          </fieldset>
          <FormProblem draft={draft} error={problem}
            labels={{ enabled: t('Check from Beacon’s own server'), name: t('Public name'), region: [t('Region'), r => t(regionWords[r] ?? r)] }} />
        </form>
      )}
    </Dialog>
  )
}
