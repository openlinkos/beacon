// Probe locations: the places the checks run from. A table page (with how many monitors fail from each
// now) whose rows open a drawer to see or change one, and to issue its probe's token. Beacon's own
// location (the list's builtin) runs its probe in Beacon: the settings name it, and it has no token. REST:
// /config/locations (with if_version), /monitors (for the failing counts), /enrolments.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, Menu, Mono, PageHeader, SkeletonRows, Tag, copyText, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { regionWords } from './shared'
import type { Location, MonitorList } from './shared'


type Row = Location & { failing: number; builtin: boolean }
// gatewayPlaceholder stands for the gateway's address in the probe's command: the console does not know
// the address machines reach it at.
const gatewayPlaceholder = 'https://GATEWAY'
// ProbeToken is what GET /tokens says of a probe's token.
type ProbeToken = { name: string; created: string; created_by?: string; expires: string; expired: boolean }

export function LocationsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const canWrite = useCan('config:write')
  const list = useResource<{ version: number; builtin?: string; locations?: Location[] }>('/config/locations', { interval: 60_000 })
  const monitors = useResource<MonitorList>('/monitors', { interval: 30_000 })
  const [adding, setAdding] = useState(false)
  const failing = new Map<string, number>()
  for (const m of monitors.data?.monitors ?? []) for (const l of m.state.failing ?? []) failing.set(l, (failing.get(l) ?? 0) + 1)
  const rows: Row[] | undefined = list.data && (list.data.locations ?? []).map(l => ({ ...l, failing: failing.get(l.id) ?? 0, builtin: l.id === list.data?.builtin }))
  const close = () => navigate(href('/locations'))
  const open = selected ? rows?.find(l => l.id === selected) : undefined

  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('Location'), primary: true, value: l => l.name + ' ' + l.id,
      render: l => (
        <span className="mon-alert-title">
          <strong>{l.name || l.id}</strong>
          <small className="muted-text">{l.id}{l.builtin && <> · <span className="mon-pill">{t('Beacon\'s own')}</span></>}</small>
        </span>
      ),
    },
    { key: 'region', header: t('Region'), value: l => l.region, render: l => t(regionWords[l.region] ?? l.region) },
    { key: 'network', header: t('Network'), phone: false },
    {
      key: 'failing', header: t('Failing monitors'), value: l => l.failing,
      render: l => (l.failing ? <Tag name={String(l.failing)} color="var(--danger)" /> : <span className="muted-text">0</span>),
    },
  ]

  const add = canWrite && (
    <button type="button" className="button primary" onClick={() => setAdding(true)}>
      <Icon name="plus" size="xs" />
      <span>{t('Add location')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Probe locations')} subtitle={t('The places checks run from. Monitors are judged on what the locations agree on.')} actions={add} />
      <DataTable
        label={t('Probe locations')}
        rows={rows}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={l => l.id}
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search locations')}
        onRowClick={l => navigate(href('/locations/' + encodeURIComponent(l.id)))}
        activeKey={selected}
        empty={<EmptyState icon="map-pin" title={t('No probe locations yet')} action={add}>{t('Register a location, then run beacon-probe there with its token. Two or more locations let Beacon tell an outage from a path problem.')}</EmptyState>}
      />
      {adding && <LocationDrawer version={list.data?.version ?? 0} editable onClose={() => setAdding(false)} onSaved={async id => { setAdding(false); await list.reload(); navigate(href('/locations/' + encodeURIComponent(id))) }} />}
      {selected && list.data && (open
        ? <LocationDrawer key={open.id} location={open} version={list.data.version} editable={canWrite && !open.builtin} onClose={close} onSaved={async () => { await list.reload() }} onDeleted={async () => { close(); await list.reload() }} />
        : <Drawer open title={selected} onClose={close}><EmptyState icon="search" title={t('There is no location {id}.', { id: selected })} /></Drawer>)}
    </div>
  )
}

function LocationDrawer({ location: loc, version, editable, onClose, onSaved, onDeleted }: {
  location?: Row
  version: number
  editable: boolean
  onClose: () => void
  onSaved: (id: string) => void | Promise<void>
  onDeleted?: () => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const me = useMe()
  const machinesWrite = useCan('machines:write')
  const configWrite = useCan('config:write')
  const canEnrol = machinesWrite && configWrite && me.kind !== 'agent'
  const [id, setID] = useState(loc?.id ?? '')
  const [name, setName] = useState(loc?.name ?? '')
  const [region, setRegion] = useState(loc?.region ?? 'overseas')
  const [network, setNetwork] = useState(loc?.network ?? '')
  const [timeout, setTimeoutValue] = useState(loc?.probe?.timeout ?? '')
  const [retries, setRetries] = useState(loc?.probe?.retries ? String(loc.probe.retries) : '')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [secret, setSecret] = useState('')
  const [confirm, confirmDialog] = useConfirm()
  // Whether the location's probe has a token (probe-<id>): the token list says so to an admin, who sees
  // every token; to anyone else, the first Issue token's answer does.
  const admin = useCan('accounts:write')
  const tokens = useResource<{ tokens: ProbeToken[] }>(loc && canEnrol && admin ? '/tokens' : null)
  const [refused, setRefused] = useState(false)
  const token = tokens.data?.tokens.find(x => x.name === 'probe-' + loc?.id)
  const hasToken = !!token || refused
  const changed = !loc || name !== loc.name || region !== loc.region || network !== (loc.network ?? '')
    || timeout !== (loc.probe?.timeout ?? '') || retries !== (loc.probe?.retries ? String(loc.probe.retries) : '')

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const key = (loc?.id ?? id).trim()
      const probe: Record<string, unknown> = {}
      if (timeout) probe.timeout = timeout
      if (retries) probe.retries = Number(retries)
      // Keep what this form does not show (a CDN node's address and rotation).
      const { failing: _failing, builtin: _builtin, ...kept } = loc ?? ({} as Partial<Row>)
      await api.put('/config/locations/' + encodeURIComponent(key),
        { ...kept, id: key, name: name.trim(), region, network: network.trim() || undefined, probe: Object.keys(probe).length ? probe : undefined },
        { query: { if_version: version } })
      toast(loc ? t('Location {name} saved', { name }) : t('Location {name} added', { name }))
      await onSaved(key)
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'config.conflict' ? t('Someone changed the configuration meanwhile. Reload the page and make your change again.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  async function enrol(rotate: boolean) {
    setBusy(true)
    try {
      const out = await api.post<{ secret: string }>('/enrolments', { kind: 'probe', subject: loc!.id, rotate })
      setSecret(out.secret)
      void tokens.reload()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'enroll.exists') {
        setRefused(true)
        toast(t('The location has a token already; make a new one instead.'), 'danger')
      } else {
        toast(errorText(err), 'danger')
      }
    } finally {
      setBusy(false)
    }
  }

  const rotate = () => confirm({
    title: t('Make a new token for {name}?', { name: loc!.name || loc!.id }),
    consequence: t('The probe at this location stops pushing with its current token at once, until it is given the new one.'),
    confirmLabel: t('Make a new token'),
    run: () => enrol(true),
  })

  const remove = () => confirm({
    title: t('Remove the location {name}?', { name: loc!.name || loc!.id }),
    consequence: t('Monitors stop being checked from it. Monitors that name it alone must name another first.'),
    confirmLabel: t('Remove location'),
    run: async () => {
      await api.del('/config/locations/' + encodeURIComponent(loc!.id), { query: { if_version: version } })
      toast(t('Location {name} removed', { name: loc!.name || loc!.id }))
      await onDeleted?.()
    },
  })

  return (
    <Drawer open title={loc ? loc.name || loc.id : t('Add location')} subtitle={loc?.id} onClose={onClose} footer={editable && (
      <>
        {loc && <span className="drawer-foot-start"><Menu items={[{ label: t('Remove location'), icon: 'trash', danger: true, onSelect: remove }]} /></span>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="location-form" className="button primary" disabled={busy || !changed || !name.trim() || (!loc && !id.trim())}>{loc ? t('Save') : t('Add location')}</button>
      </>
    )}>
      {!loc?.builtin && <form id="location-form" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable} className="mon-fieldset">
          {!loc && (
            <Field label={t('ID')} htmlFor="loc-id" help={t('Lower-case, such as edge-2. The probe enrols with it; it cannot be changed.')}>
              <input id="loc-id" required value={id} spellCheck={false} onChange={e => setID(e.target.value.toLowerCase())} />
            </Field>
          )}
          <Field label={t('Public name')} htmlFor="loc-name" help={t('Shown on the status pages: a place and a network, never a vendor.')}>
            <input id="loc-name" required value={name} placeholder="Germany - Frankfurt" onChange={e => setName(e.target.value)} />
          </Field>
          <div className="form-row">
            <Field label={t('Region')} htmlFor="loc-region" help={t('Mainland is mainland China, overseas anywhere else: Beacon tells a path across the border from an outage.')}>
              <select id="loc-region" value={region} onChange={e => setRegion(e.target.value)}>
                {Object.keys(regionWords).map(r => <option key={r} value={r}>{t(regionWords[r])}</option>)}
              </select>
            </Field>
            <Field label={t('Network')} htmlFor="loc-network"><input id="loc-network" value={network} placeholder="BGP" onChange={e => setNetwork(e.target.value)} /></Field>
          </div>
          <div className="form-row">
            <Field label={t('Least timeout')} htmlFor="loc-timeout" help={t('Such as 30s, for a slow path.')}><input id="loc-timeout" value={timeout} onChange={e => setTimeoutValue(e.target.value)} /></Field>
            <Field label={t('Retries without an answer')} htmlFor="loc-retries"><input id="loc-retries" type="number" min={0} max={2} value={retries} onChange={e => setRetries(e.target.value)} /></Field>
          </div>
        </fieldset>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>}
      {loc?.builtin && (
        <section className="mon-card">
          <h3 className="mon-section-title">{t('Beacon\'s own')}</h3>
          <p className="muted-text">{t('Beacon checks from itself as this location: there is no probe to install and no token. Its name and region, and whether it checks at all, are in the settings.')}</p>
          <a className="button btn-sm" href={href('/settings/probe')}>{t('Checks from Beacon')}</a>
        </section>
      )}
      {loc && !loc.builtin && canEnrol && (
        <section className="mon-card">
          <h3 className="mon-section-title">{t('Probe token')}</h3>
          {secret
            ? (
              <>
                <Mono copy={s => void copyText(s, t('Copied'), true)}>{secret}</Mono>
                <p className="muted-text">{t('Shown once. Save it in a file on the location\'s machine, and start the probe there with it:')}</p>
                <Mono copy={s => void copyText(s, t('Copied'))}>{`beacon-probe agent -gateway ${gatewayPlaceholder} -token-file FILE`}</Mono>
                <p className="muted-text">{t('GATEWAY is Beacon\'s address for machines: its port 17006, or the host name for machines behind your proxy. On Linux with systemd, probe/install.sh of the reference deployment installs the probe as a service with the same two flags.')}</p>
              </>
            )
            : tokens.loading ? <SkeletonRows rows={1} /> : hasToken
              ? (
                <>
                  <p className="muted-text">
                    {token
                      ? (token.expired
                        ? t('Its token expired {when}.', { when: format.date(token.expires) })
                        : t('Its token was issued {when} by {who} and expires {expires}.', { when: format.date(token.created), who: token.created_by || '—', expires: format.date(token.expires) }))
                      : t('The location has a token already.')}
                  </p>
                  <div className="button-row">
                    <button type="button" className="button btn-sm" disabled={busy} onClick={rotate}>{t('Make a new token')}</button>
                  </div>
                </>
              )
              : (
                <>
                  <p className="muted-text">{t('The probe at this location needs a token to push its results.')}</p>
                  <div className="button-row">
                    <button type="button" className="button btn-sm primary" disabled={busy} onClick={() => void enrol(false)}>{t('Issue token')}</button>
                  </div>
                </>
              )}
        </section>
      )}
      {confirmDialog}
    </Drawer>
  )
}
