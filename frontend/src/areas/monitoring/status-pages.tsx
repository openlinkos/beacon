// Status pages: the public pages that show what the probes agree on. A list of them with their state now, and each
// one's own page (/status-pages/NAME): the page itself, laid out and edited in place (title, description, logo,
// groups of components in their order, announcement, footer), its settings, both published with one save, and the
// incidents its readers saw. REST: /config/status_pages/{name} (with if_version), /status/{name} (the page as its
// readers have it), /monitors for the components' monitors.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, refresh, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, navigate, useFormLink } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Card, DataTable, Dialog, EmptyState, Field, FormProblem, HeartbeatBar, Mark, Menu, Modal, ObjectPage, PageHeader, SkeletonRows, copyText, toast, useConfirm, useDraft, useOpen } from '../../ui'
import type { BeatStatus, Column, Labels } from '../../ui'
import { Check } from './monitor-form'
import { RowName, StatusPill, statusTone, statusWord } from './shared'
import type { MonitorList } from './shared'

type Text = string | Record<string, string>

type Component = { name: string; title: Text; description?: Text; services?: string[]; page?: string }
type Group = { title: Text; description?: Text; components: string[] }

type Page = {
  name: string
  title: Text
  description?: Text
  host?: string
  default?: boolean
  brand?: string
  languages?: string[]
  components: Component[]
  groups?: Group[]
  alerts?: string[]
  notes?: string
  links?: Record<string, string>
  menu?: unknown
  logo?: string
  footer?: Text
  show_cert_expiry?: boolean
  refresh_seconds?: number
  noindex?: boolean
  css?: string
  analytics?: Analytics
  pinned?: Pinned
}

type Pinned = { title: Text; body?: Text; style?: string }

type PageList = { version: number; status_pages?: Page[] }

// Public is the page as its readers have it, in part (internal/status).
type Public = { status: string; url: string; components: PublicComponent[]; incidents: Incident[] }
type PublicComponent = { name: string; title: string; status: string; availability?: number; history?: { date: string; status: string; availability?: number }[] }
type Incident = {
  id: string; title: string; status: string; components: string[]; started: string; resolved?: string; updates: { at: string; kind: string; text: string }[]
}

// stateOf is a state as the page says it in the monitors' words.
const stateOf = (s: string) => (s === 'operational' ? 'up' : s === 'no_data' ? 'unknown' : s)

const publicPath = (name: string) => '/status/' + encodeURIComponent(name)

// Analytics counts a page's readers with a web analytics service (internal/catalog/status.go).
type Analytics = { provider: string; url?: string; site_id: string }

// analyticsProviders are the services a page can count its readers with, with what each calls the site
// and what its address is.
const analyticsProviders: { value: string; name: string; site: string; sitePlaceholder: string; url?: string; urlPlaceholder?: string }[] = [
  { value: 'plausible', name: 'Plausible', site: msg('Domain'), sitePlaceholder: 'status.example.com', url: msg('Script address'), urlPlaceholder: 'https://plausible.io/js/script.js' },
  { value: 'umami', name: 'Umami', site: msg('Website ID'), sitePlaceholder: '94db1cb1-74f4-4a40-ad6c-962362670409', url: msg('Script address'), urlPlaceholder: 'https://umami.example.com/script.js' },
  { value: 'matomo', name: 'Matomo', site: msg('Site ID'), sitePlaceholder: '1', url: msg('Matomo address'), urlPlaceholder: 'https://matomo.example.com/' },
  { value: 'google', name: 'Google Analytics', site: msg('Measurement ID'), sitePlaceholder: 'G-XXXXXXXXXX' },
]

const styles = ['info', 'warning', 'danger', 'success']
const styleWords: Record<string, string> = { info: msg('Information'), warning: msg('Warning'), danger: msg('Outage'), success: msg('Resolved') }

function plain(t: Text | undefined): string {
  if (!t) return ''
  if (typeof t === 'string') return t
  return t[''] || t.en || Object.values(t).find(Boolean) || ''
}

export function StatusPagesPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const canWrite = useCan('config:write')
  const list = useResource<PageList>('/config/status_pages')
  const [adding, toggleAdding, closeAdding] = useOpen()
  useFormLink('add', () => { if (!adding) toggleAdding() }, canWrite)
  const page = list.data?.status_pages?.find(p => p.name === selected)
  const open = (name: string) => navigate(href('/status-pages/' + encodeURIComponent(name)) + location.search)
  const close = () => navigate(href('/status-pages') + location.search)
  const columns: Column<Page>[] = [
    {
      key: 'name', header: t('Page'), primary: true, value: p => p.name + ' ' + plain(p.title),
      render: p => <RowName mark={<Mark icon="globe" size="sm" quiet />} name={plain(p.title)} sub={p.host || location.host + publicPath(p.name)} />,
    },
    { key: 'state', header: t('State'), width: '130px', keep: true, sortable: false, searchable: false, render: p => <PageState name={p.name} /> },
    { key: 'components', header: t('Components'), width: '220px', phone: false, value: p => p.components.length, searchable: false, render: p => <PageComponents name={p.name} /> },
    {
      key: 'open', header: '', sortable: false, searchable: false, align: 'end', width: '60px', phone: false,
      render: p => <a className="icon-button" href={publicPath(p.name)} target="_blank" rel="noopener noreferrer" aria-label={t('Open page')} title={t('Open page')}><Icon name="external-link" size="xs" /></a>,
    },
  ]
  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={!!adding} onClick={() => toggleAdding()}>
      <Icon name="plus" size="xs" /><span>{t('Add status page')}</span>
    </button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Status pages')} actions={add} />
      <DataTable
        label={t('Status pages')}
        rows={list.data ? list.data.status_pages ?? [] : undefined}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={p => p.name}
        onRowClick={p => open(p.name)}
        activeKey={selected}
        empty={<EmptyState icon="globe" title={t('No status pages')} action={add} />}
      />
      {selected && (page && list.data
        ? <StatusPage key={selected} page={page} version={list.data.version} onClose={close} onSaved={list.reload} />
        : (
          <ObjectPage title={selected} onClose={close}>
            {list.loading ? <SkeletonRows rows={10} /> : <EmptyState icon="search" title={list.error ? errorText(list.error) : t('No status page {name}', { name: selected })} />}
          </ObjectPage>
        ))}
      {adding && <NewPage version={list.data?.version ?? 0} onClose={closeAdding} onSaved={async name => { closeAdding(); await list.reload(); open(name) }} />}
    </div>
  )
}

function usePublic(name: string) {
  return useResource<Public>(publicPath(name), { interval: 60_000 }).data
}

function PageState({ name }: { name: string }) {
  const read = usePublic(name)
  return read && <StatusPill status={stateOf(read.status)} />
}

// PageComponents counts a page's components that are up, each a square in the colour of its state.
function PageComponents({ name }: { name: string }) {
  const { t } = useI18n()
  const read = usePublic(name)
  if (!read) return null
  return (
    <span className="sp-states">
      {read.components.slice(0, 12).map(c => {
        const words = c.title + ' · ' + t(statusWord(stateOf(c.status)))
        return <i key={c.name} data-tone={statusTone(stateOf(c.status))} role="img" aria-label={words} title={words} />
      })}
      <span>{t('{up} of {total} up', { up: read.components.filter(c => c.status === 'operational').length, total: read.components.length })}</span>
    </span>
  )
}

function NewPage({ version, onClose, onSaved }: { version: number; onClose: () => void; onSaved: (name: string) => Promise<void> }) {
  const { t, language } = useI18n()
  const monitors = useResource<MonitorList>('/monitors')
  const [name, setName] = useState('')
  const [title, setTitle] = useState('')
  const [picked, setPicked] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const ms = monitors.data?.monitors ?? []
      const components = picked.map(id => ({ name: id, title: ms.find(m => m.id === id)?.name ?? id, services: [id] }))
      // a page made in Chinese is in Chinese; its languages can be changed in the editor
      await api.put('/config/status_pages/' + encodeURIComponent(name.trim()), { title: title.trim(), components, languages: language === 'zh' ? ['zh'] : undefined }, { query: { if_version: version } })
      toast(t('Status page {name} added', { name: title }))
      await onSaved(name.trim())
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={t('Add status page')} onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="new-page-form" className="button primary" disabled={busy || !name.trim() || !title.trim() || !picked.length}>{t('Add status page')}</button>
      </>
    )}>
      <form id="new-page-form" className="ws-form" onSubmit={save}>
        <Field label={t('Address name')} htmlFor="sp-name" help={t('Lower-case, for the address /status/<name>.')}>
          <input id="sp-name" required value={name} spellCheck={false} onChange={e => setName(e.target.value.toLowerCase())} />
        </Field>
        <Field label={t('Title')} htmlFor="sp-title"><input id="sp-title" required value={title} placeholder="Example Status" onChange={e => setTitle(e.target.value)} /></Field>
        <Field label={t('Monitors to show')}>
          <div className="mon-checks mon-checks-scroll">
            {(monitors.data?.monitors ?? []).map(m => (
              <Check key={m.id} label={m.name} hint={m.id} checked={picked.includes(m.id)} onChange={v => setPicked(p => (v ? [...p, m.id] : p.filter(x => x !== m.id)))} />
            ))}
          </div>
        </Field>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Dialog>
  )
}

// pageLabels name a page's fields where someone else changed them.
function pageLabels(t: (s: string) => string): Labels<Page> {
  const titles = (list?: { title: Text }[]) => (list ?? []).map(x => plain(x.title)).join(t(', '))
  const file = ['default', 'brand', 'alerts', 'notes', 'links', 'menu'].map(k => [k, t('Settings')]) // which only the page's file has
  return {
    ...Object.fromEntries(file) as Pick<Labels<Page>, 'default' | 'brand' | 'alerts' | 'notes' | 'links' | 'menu'>, name: t('Address name'), title: [t('Title'), plain], description: [t('Description'), plain], components: [t('Components'), titles], groups: [t('Component groups'), titles],
    host: t('Custom domain'), languages: t('Languages'), logo: t('Logo address'), refresh_seconds: t('Refresh every (seconds)'), analytics: [t('Analytics'), a => a?.provider ?? ''],
    show_cert_expiry: t('Show certificate expiry'), noindex: t('Hide from search engines'), css: t('Custom CSS'), pinned: [t('Announcement'), x => plain(x?.title)], footer: [t('Footer'), plain],
  }
}

// StatusPage is one page's own page. What is edited on its tabs is one draft, published together.
function StatusPage({ page, version, onClose, onSaved }: { page: Page; version: number; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t, format } = useI18n()
  const canWrite = useCan('config:write')
  const monitors = useResource<MonitorList>('/monitors')
  const names = useMemo(() => new Map((monitors.data?.monitors ?? []).map(m => [m.id, m.name])), [monitors.data])
  const draft = useDraft(page, version)
  const { value: p, set: setP, changed } = draft
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [picking, setPicking] = useState<number | null>(null)
  const [badges, toggleBadges, closeBadges] = useOpen<{ monitor: string; title: string }>()
  const [confirm, confirmDialog] = useConfirm()
  const live = usePublic(page.name)
  const states = new Map((live?.components ?? []).map(c => [c.name, c]))
  // What a button changes, an order or a monitor added, is not saved either: the page hears of it as typing.
  const form = useRef<HTMLFormElement>(null)
  const unsaved = () => form.current?.dispatchEvent(new Event('input', { bubbles: true }))
  useEffect(() => { if (changed) unsaved() }, [p]) // eslint-disable-line react-hooks/exhaustive-deps
  const set = <K extends keyof Page>(k: K, v: Page[K]) => setP({ [k]: v })

  // Groups as the editor shows them: those the page has, then the components no group holds.
  const grouped = new Set((p.groups ?? []).flatMap(g => g.components))
  const loose = p.components.filter(c => !grouped.has(c.name)).map(c => c.name)
  const groups: Group[] = [...(p.groups ?? []), ...(loose.length || !(p.groups ?? []).length ? [{ title: '', components: loose }] : [])]

  function component(nameOf: string): Component | undefined {
    return p.components.find(c => c.name === nameOf)
  }
  function updateComponent(nameOf: string, patch: Partial<Component>) {
    set('components', p.components.map(c => (c.name === nameOf ? { ...c, ...patch } : c)))
  }
  function removeComponent(nameOf: string) {
    setP(x => ({
      ...x,
      components: x.components.filter(c => c.name !== nameOf),
      groups: x.groups?.map(g => ({ ...g, components: g.components.filter(c => c !== nameOf) })),
    }))
  }
  function move(gi: number, ci: number, by: number) {
    const next = groups.map(g => ({ ...g, components: [...g.components] }))
    const list = next[gi].components
    const to = ci + by
    if (to < 0 || to >= list.length) return
    ;[list[ci], list[to]] = [list[to], list[ci]]
    commitGroups(next)
  }
  function commitGroups(next: Group[]) {
    // Components outside every titled group keep their order in the components list.
    const titled = next.filter(g => plain(g.title) !== '')
    const order = next.flatMap(g => g.components)
    setP(x => ({
      ...x,
      groups: titled.length ? titled : undefined,
      components: [...x.components].sort((a, b) => order.indexOf(a.name) - order.indexOf(b.name)),
    }))
  }
  function addComponents(gi: number, ids: string[]) {
    const fresh = ids.filter(id => !component(id))
    const comps = [...p.components, ...fresh.map(id => ({ name: id, title: names.get(id) ?? id, services: [id] }))]
    const next = groups.map((g, i) => (i === gi ? { ...g, components: [...g.components, ...fresh] } : g))
    const titled = next.filter(g => plain(g.title) !== '')
    setP(x => ({ ...x, components: comps, groups: titled.length ? titled : undefined }))
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await draft.save((_, version) => api.put('/config/status_pages/' + encodeURIComponent(p.name), p, { query: { if_version: version } }))
      toast(t('Status page published'))
      await Promise.all([onSaved(), refresh(publicPath(p.name))])
    } catch (err) {
      unsaved()
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const remove = () => confirm({
    title: t('Remove the status page {name}?', { name: plain(p.title) }),
    consequence: t('Its address stops answering, and the change can be reverted from the history.'),
    confirmLabel: t('Remove page'),
    run: async () => {
      await api.del('/config/status_pages/' + encodeURIComponent(p.name), { query: { if_version: version } })
      toast(t('Status page removed'))
      onClose()
      await onSaved()
    },
  })

  const editable = (children: ReactNode) => (
    <form id="status-page-form" className="plain" ref={form} onSubmit={save}>
      <fieldset disabled={!canWrite} className="mon-fieldset">{children}</fieldset>
      <FormProblem draft={draft} labels={pageLabels(t)} error={problem} />
    </form>
  )

  const content = () => editable(
    <div className="mon-split">
      <div>
        <Card>
          <div className="sp-head">
            {p.logo && <img className="sp-logo" src={p.logo} alt="" height={40} referrerPolicy="no-referrer" />}
            <TextInput className="sp-title" label={t('Title')} value={p.title} onChange={v => set('title', v ?? '')} />
            <TextInput label={t('Description')} multiline value={p.description} onChange={v => set('description', v)} />
          </div>
        </Card>
        {groups.map((g, gi) => (
          <Card key={gi}>
            <div className="sp-row">
                <TextInput className="sp-group-title" label={t('Group title')} value={g.title} placeholder={t('Without a group')}
                  onChange={v => commitGroups(groups.map((x, i) => (i === gi ? { ...x, title: v ?? '' } : x)))} />
                {canWrite && <button type="button" className="button btn-sm" onClick={() => setPicking(gi)}><Icon name="plus" size="xs" /><span>{t('Add monitors')}</span></button>}
            </div>
              <ul className="sp-components">
                {g.components.map((cn, ci) => {
                  const c = component(cn)
                  if (!c) return null
                  const monitored = (c.services ?? []).map(s => names.get(s) ?? s).join(t(', ')) || t('No monitor')
                  const now = states.get(cn)
                  return (
                    <li key={cn} className="sp-component">
                      <TextInput label={t('Component title')} value={c.title} onChange={v => updateComponent(cn, { title: v ?? '' })} />
                      <span className="sp-now">
                        <small className="muted-text">{monitored !== plain(c.title) && monitored}</small>
                        <span>{now?.availability !== undefined && format.percent(now.availability / 100, now.availability >= 99.99 ? 0 : 2)}</span>
                        {now && <StatusPill status={stateOf(now.status)} />}
                      </span>
                      {canWrite && (
                        <span className="sp-component-actions">
                          <button type="button" className="icon-button" aria-label={t('Move up')} title={t('Move up')} disabled={ci === 0} onClick={() => move(gi, ci, -1)}><Icon name="arrow-up" size="xs" /></button>
                          <button type="button" className="icon-button" aria-label={t('Move down')} title={t('Move down')} disabled={ci === g.components.length - 1} onClick={() => move(gi, ci, 1)}><Icon name="arrow-down" size="xs" /></button>
                          <Menu label={t('Actions for {name}', { name: plain(c.title) })} items={[
                            ...(c.services?.length === 1 && !changed ? [{ label: t('Badges'), icon: 'copy', onSelect: () => toggleBadges({ monitor: c.services![0], title: plain(c.title) }) }] : []),
                            { label: t('Remove from the page'), icon: 'trash', danger: true, onSelect: () => removeComponent(cn) },
                          ]} />
                        </span>
                      )}
                      {now && <PageHistory c={now} />}
                    </li>
                  )
                })}
              </ul>
          </Card>
        ))}
        {canWrite && (
          <button type="button" className="button sp-add" onClick={() => commitGroups([...groups.filter(g => plain(g.title) !== ''), { title: t('New group'), components: [] }, ...groups.filter(g => plain(g.title) === '')])}>
            <Icon name="plus" size="xs" /><span>{t('Add component group')}</span>
          </button>
        )}
      </div>
      <div>
        {(canWrite || p.pinned) && <Card title={t('Announcement')}><Announcement value={p.pinned} onChange={v => set('pinned', v)} /></Card>}
        {(canWrite || p.footer) && <Card title={t('Footer')}><TextInput label={t('Footer')} placeholder="© Example" multiline value={p.footer} onChange={v => set('footer', v)} /></Card>}
      </div>
    </div>,
  )

  const settings = () => editable(
    <>
      <Card>
        <div className="ws-form">
          <div className="form-row">
            <Field label={t('Custom domain')} htmlFor="sp-host"><input id="sp-host" value={p.host ?? ''} placeholder="status.example.com" onChange={e => set('host', e.target.value || undefined)} /></Field>
            <Field label={t('Languages')} htmlFor="sp-languages">
              <select id="sp-languages" value={(p.languages ?? ['en']).join(',')} onChange={e => set('languages', e.target.value.split(','))}>
                {pageLanguages.map(([v, words]) => <option key={v} value={v}>{t(words)}</option>)}
              </select>
            </Field>
          </div>
          <div className="form-row">
            <Field label={t('Logo address')} htmlFor="sp-logo"><input id="sp-logo" value={p.logo ?? ''} placeholder="https://example.com/logo.svg" onChange={e => set('logo', e.target.value || undefined)} /></Field>
            <Field label={t('Refresh every (seconds)')} htmlFor="sp-refresh">
              <input id="sp-refresh" type="number" min={30} max={86400} value={p.refresh_seconds ?? ''} placeholder="300"
                onChange={e => set('refresh_seconds', e.target.value.trim() === '' ? undefined : Number(e.target.value))} />
            </Field>
          </div>
          <AnalyticsFields value={p.analytics} onChange={v => set('analytics', v)} />
          <div className="mon-checks">
            <Check label={t('Show certificate expiry')} checked={p.show_cert_expiry ?? false} onChange={v => set('show_cert_expiry', v || undefined)} />
            <Check label={t('Hide from search engines')} checked={p.noindex ?? false} onChange={v => set('noindex', v || undefined)} />
          </div>
        </div>
      </Card>
      <Card>
        <Field label={t('Custom CSS')} htmlFor="sp-css" help={t('No url(), @import, @font-face, image-set() or backslashes, at most 16 KiB.')}>
          <textarea id="sp-css" className="mono" rows={10} spellCheck={false} value={p.css ?? ''} placeholder=":root { --ol-accent: #0b7285; }"
            onChange={e => set('css', e.target.value || undefined)} />
        </Field>
      </Card>
    </>,
  )

  return (
    <ObjectPage title={plain(page.title) || page.name} onClose={onClose}
      status={live && <StatusPill status={stateOf(live.status)} />}
      meta={page.host || location.host + publicPath(page.name)}
      menu={canWrite ? [{ label: t('Remove page'), icon: 'trash', danger: true, onSelect: remove }] : undefined}
      actions={<>
        <a className="button" href={publicPath(page.name)} target="_blank" rel="noopener noreferrer"><Icon name="external-link" size="xs" /><span>{t('Open page')}</span></a>
        {canWrite && <button type="submit" form="status-page-form" className="button primary" disabled={busy || !changed}>{t('Publish')}</button>}
      </>}
      tabs={[
        { key: 'page', label: t('Page'), render: content },
        { key: 'settings', label: t('Settings'), render: settings },
        { key: 'incidents', label: t('Incident history'), count: live?.incidents.length, render: () => <Incidents incidents={live?.incidents} /> },
      ]}>
      {picking !== null && (
        <PickMonitors monitors={monitors.data} taken={p.components.map(c => c.name)} onClose={() => setPicking(null)}
          onPick={ids => { addComponents(picking, ids); setPicking(null) }} />
      )}
      {badges && <Badges page={p.name} monitor={badges.monitor} title={badges.title} onClose={closeBadges} />}
      {confirmDialog}
    </ObjectPage>
  )
}

// PageHistory is a component's last 90 days as the page draws them, a bar a day.
function PageHistory({ c }: { c: PublicComponent }) {
  const { t, format } = useI18n()
  return (
    <HeartbeatBar max={90} label={c.title + ' · ' + t('{count} days', { count: 90 })} beats={(c.history ?? []).map(d => {
      const state = stateOf(d.status)
      const noon = d.date + 'T12:00:00' // the same day wherever it is read
      return {
        status: state === 'degraded' ? 'pending' : state === 'unknown' ? 'none' : state as BeatStatus, time: noon,
        tip: [format.date(noon), state === 'unknown' ? t('No data') : t(statusWord(state)), d.availability !== undefined && format.percent(d.availability / 100)].filter(Boolean).join(' · '),
      }
    })} />
  )
}

const updateWords: Record<string, string> = { detected: msg('Detected'), acknowledged: msg('Acknowledged'), note: msg('Note'), resolved: msg('Resolved') }

// Incidents are those of the last 30 days as the page's readers have them, each unfolding what was said of it.
function Incidents({ incidents }: { incidents?: Incident[] }) {
  const { t, format } = useI18n()
  const columns: Column<Incident>[] = [
    { key: 'title', header: t('Title'), primary: true, render: x => <strong>{x.title}</strong> },
    {
      key: 'state', header: t('State'), width: '120px', keep: true, value: x => x.status, searchable: false,
      render: x => <span className={'pill-status ' + (x.status === 'active' ? 'danger' : 'success')}>{x.status === 'active' ? t('In progress') : t('Resolved')}</span>,
    },
    { key: 'lasted', header: t('Duration'), width: '130px', searchable: false, value: lasted, render: x => format.duration(lasted(x)) },
    { key: 'started', header: t('Started'), width: '170px', searchable: false, value: x => x.started, render: x => <time dateTime={x.started}>{format.dateTime(x.started)}</time> },
  ]
  return (
    <DataTable label={t('Incident history')} search={false} rows={incidents} loading={!incidents} columns={columns} rowKey={x => x.id} defaultSort={{ key: 'started', dir: 'desc' }}
      expand={x => (
        <ol className="tl-events mon-episode">
          {[...x.updates].reverse().map((u, i) => (
            <li key={i} className="tl-event" data-kind={u.kind === 'detected' ? 'started' : u.kind}>
              <time dateTime={u.at}>{format.dateTime(u.at)}</time>
              <div className="tl-body"><span className="tl-kind">{t(updateWords[u.kind] ?? u.kind)}</span><span className="tl-text">{u.text}</span></div>
            </li>
          ))}
        </ol>
      )}
      empty={<EmptyState icon="check-circle" title={t('No incidents')} />} />
  )
}

const lasted = (x: Incident) => (x.resolved ? Date.parse(x.resolved) : Date.now()) - Date.parse(x.started)

// Announcement is the words pinned over the page; without any, there is none.
function Announcement({ value, onChange }: { value?: Pinned; onChange: (v: Pinned | undefined) => void }) {
  const { t } = useI18n()
  const [style, setStyle] = useState(value?.style ?? 'info')
  const set = (patch: Partial<Pinned>) => {
    const next: Pinned = { title: '', ...value, style, ...patch }
    onChange([next.title, next.body].some(x => (typeof x === 'object' ? true : !!x)) ? next : undefined)
  }
  return (
    <div className="sp-note" data-tone={value ? style : undefined}>
      <div className="sp-row">
        <TextInput label={t('Title')} value={value?.title} onChange={v => set({ title: v ?? '' })} />
        <select aria-label={t('Style')} value={style} onChange={e => { setStyle(e.target.value); set({ style: e.target.value }) }}>
          {styles.map(s => <option key={s} value={s}>{t(styleWords[s])}</option>)}
        </select>
      </div>
      <TextInput label={t('Details')} multiline value={value?.body} onChange={v => set({ body: v })} />
      {value && <button type="button" className="button btn-sm" onClick={() => onChange(undefined)}>{t('Remove announcement')}</button>}
    </div>
  )
}

// pageLanguages are the languages a page can be shown in, the first its default.
const pageLanguages: [string, string][] = [
  ['en', msg('English')], ['zh', msg('Chinese')], ['en,zh', msg('Bilingual, English first')], ['zh,en', msg('Bilingual, Chinese first')],
]

// badgeKinds are the badges a monitor on a public page has (internal/web/monitor_badges.go).
const badgeKinds: [string, string][] = [
  ['status', msg('Status')], ['uptime', msg('Uptime, 24 hours')], ['uptime-7d', msg('Uptime, 7 days')], ['uptime-30d', msg('Uptime, 30 days')],
  ['uptime-1y', msg('Uptime, a year')], ['response', msg('Response time')], ['avg-response', msg('Response time, 24-hour average')],
  ['cert', msg('Certificate')], ['domain', msg('Domain')],
]

// badgeStyles are shields.io's styles, as the badges take them (internal/web/badgestyle.go).
const badgeStyles: [string, string][] = [
  ['flat', msg('Flat')], ['flat-square', msg('Flat, square corners')], ['plastic', msg('Plastic')], ['for-the-badge', msg('For the badge')],
]

// badgeColours are a few of shields.io's colour names, for the value's colour.
const badgeColours = ['brightgreen', 'green', 'yellow', 'orange', 'red', 'blue', 'lightgrey']

// Badges shows a published component's badges for a README or a wiki, each with its Markdown to copy,
// in the style, label and colour chosen.
function Badges({ page, monitor, title, onClose }: { page: string; monitor: string; title: string; onClose: () => void }) {
  const { t } = useI18n()
  const [style, setStyle] = useState('flat')
  const [label, setLabel] = useState('')
  const [colour, setColour] = useState('')
  const base = location.origin + '/status/' + encodeURIComponent(page) + '/monitors/' + encodeURIComponent(monitor) + '/badge.svg'
  return (
    <Dialog title={t('Badges for {name}', { name: title })} wide onClose={onClose}>
      <div className="form-row sp-badge-look">
        <Field label={t('Style')} htmlFor="sp-badge-style">
          <select id="sp-badge-style" value={style} onChange={e => setStyle(e.target.value)}>
            {badgeStyles.map(([v, words]) => <option key={v} value={v}>{t(words)}</option>)}
          </select>
        </Field>
        <Field label={t('Label')} htmlFor="sp-badge-label">
          <input id="sp-badge-label" value={label} maxLength={40} placeholder={title} onChange={e => setLabel(e.target.value)} />
        </Field>
        <Field label={t('Colour')} htmlFor="sp-badge-colour">
          <select id="sp-badge-colour" value={colour} onChange={e => setColour(e.target.value)}>
            <option value="">{t('By state')}</option>
            {badgeColours.map(c => <option key={c} value={c}>{c}</option>)}
          </select>
        </Field>
      </div>
      <ul className="sp-badges">
        {badgeKinds.map(([kind, words]) => {
          const q = new URLSearchParams()
          if (kind !== 'status') q.set('kind', kind)
          if (style !== 'flat') q.set('style', style)
          if (label.trim()) q.set('label', label.trim())
          if (colour) q.set('color', colour)
          const url = base + (q.size ? '?' + q.toString() : '')
          return (
            <li key={kind}>
              <span>{t(words)}</span>
              <img src={url} alt={t(words)} height={20} />
              <button type="button" className="button btn-sm" onClick={() => void copyText(`![${title}](${url})`, t('Copied'))}>
                <Icon name="copy" size="xs" /><span>{t('Copy Markdown')}</span>
              </button>
            </li>
          )
        })}
      </ul>
    </Dialog>
  )
}

function PickMonitors({ monitors, taken, onClose, onPick }: { monitors?: MonitorList; taken: string[]; onClose: () => void; onPick: (ids: string[]) => void }) {
  const { t } = useI18n()
  const [ids, setIDs] = useState<string[]>([])
  const left = (monitors?.monitors ?? []).filter(m => !taken.includes(m.id))
  return (
    <Modal open title={t('Add monitors')} onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={onClose}>{t('Cancel')}</button>
        <button type="button" className="button primary" disabled={!ids.length} onClick={() => onPick(ids)}>{t('Add')}</button>
      </>
    )}>
      <div className="mon-checks mon-checks-scroll">
        {left.map(m => <Check key={m.id} label={m.name} hint={m.id} checked={ids.includes(m.id)} onChange={v => setIDs(x => (v ? [...x, m.id] : x.filter(y => y !== m.id)))} />)}
        {left.length === 0 && <p className="muted-text">{t('No more monitors to add')}</p>}
      </div>
    </Modal>
  )
}

// TextInput edits a text that may hold one wording for every language or one per language.
function TextInput({ label, value, onChange, multiline, placeholder, className }: {
  label: string
  value: Text | undefined
  onChange: (v: Text | undefined) => void
  multiline?: boolean
  placeholder?: string
  className?: string
}) {
  const { t } = useI18n()
  const perLanguage = value !== undefined && typeof value === 'object' && Object.keys(value).some(k => k !== '')
  const dropped = useRef<Record<string, string>>({}) // the other languages' words, for when they are wanted again
  const toggle = (
    <button type="button" className="sp-lang-toggle" aria-pressed={perLanguage} title={t('A wording per language')} aria-label={t('A wording per language')}
      onClick={() => {
        if (perLanguage) dropped.current = value as Record<string, string>
        onChange(perLanguage ? plain(value) || undefined : { zh: '', ...dropped.current, en: plain(value) })
      }}>
      <Icon name="globe" size="xs" />
    </button>
  )
  const input = (v: string, set: (s: string) => void, lang?: string) => {
    const aria = lang ? label + ' (' + lang + ')' : label
    return multiline
      ? <textarea rows={2} aria-label={aria} placeholder={placeholder ?? label} value={v} onChange={e => set(e.target.value)} />
      : <input aria-label={aria} placeholder={placeholder ?? label} value={v} onChange={e => set(e.target.value)} />
  }
  if (!perLanguage) {
    return (
      <span className={'sp-text ' + (className ?? '')}>
        {input(plain(value), s => onChange(s || undefined))}
        {toggle}
      </span>
    )
  }
  const obj = value as Record<string, string>
  return (
    <span className={'sp-text ' + (className ?? '')}>
      <span className="sp-text-langs">
        {['en', 'zh'].map(l => (
          <span key={l} className="sp-lang"><small>{l}</small>{input(obj[l] ?? '', s => onChange({ ...obj, [l]: s }), l)}</span>
        ))}
      </span>
      {toggle}
    </span>
  )
}

// AnalyticsFields choose the web analytics service a page counts its readers with, if any. The page
// loads that service's script, and nothing else from outside Beacon.
function AnalyticsFields({ value, onChange }: { value?: Analytics; onChange: (v: Analytics | undefined) => void }) {
  const { t } = useI18n()
  const p = analyticsProviders.find(x => x.value === value?.provider)
  return (
    <div className="form-row">
      <Field label={t('Analytics')} htmlFor="sp-analytics" help={value ? t('The page loads the chosen service’s script.') : undefined}>
        <select id="sp-analytics" value={value?.provider ?? ''}
          onChange={e => onChange(e.target.value ? { provider: e.target.value, site_id: '' } : undefined)}>
          <option value="">{t('None')}</option>
          {analyticsProviders.map(x => <option key={x.value} value={x.value}>{x.name}</option>)}
        </select>
      </Field>
      {value && p && (
        <Field label={t(p.site)} htmlFor="sp-analytics-site">
          <input id="sp-analytics-site" value={value.site_id} placeholder={p.sitePlaceholder} spellCheck={false}
            onChange={e => onChange({ ...value, site_id: e.target.value.trim() })} />
        </Field>
      )}
      {value && p?.url && (
        <Field label={t(p.url)} htmlFor="sp-analytics-url">
          <input id="sp-analytics-url" type="url" value={value.url ?? ''} placeholder={p.urlPlaceholder} spellCheck={false}
            onChange={e => onChange({ ...value, url: e.target.value.trim() || undefined })} />
        </Field>
      )}
    </div>
  )
}
