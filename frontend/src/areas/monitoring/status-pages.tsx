// Status pages: the public pages that show what the probes agree on. A table of the pages, and each
// page's editor laid out like the page itself (logo, title, description, pinned announcement, groups of
// components in their order, footer), edited in place and published with one save. REST:
// /config/status_pages/{name} (with if_version), /monitors for the components' monitors.
import { useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan } from '../../lib/session'
import { DataTable, EmptyState, Field, Menu, Modal, PageHeader, SkeletonRows, copyText, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { Check } from './monitor-form'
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
  pinned?: { title: Text; body?: Text; style?: string }
}

type PageList = { version: number; status_pages?: Page[] }

// Analytics counts a page's readers with a web analytics service (internal/catalog/status.go).
type Analytics = { provider: string; url?: string; site_id: string }

// analyticsProviders are the services a page can count its readers with, with what each calls the site
// and what its address is.
const analyticsProviders: { value: string; name: string; site: string; sitePlaceholder: string; url?: string; urlPlaceholder?: string }[] = [
  { value: 'plausible', name: 'Plausible', site: msg('Domain'), sitePlaceholder: 'status.example.com', url: msg('Script address (empty: plausible.io)'), urlPlaceholder: 'https://plausible.io/js/script.js' },
  { value: 'umami', name: 'Umami', site: msg('Website ID'), sitePlaceholder: '94db1cb1-74f4-4a40-ad6c-962362670409', url: msg('Script address'), urlPlaceholder: 'https://umami.example.com/script.js' },
  { value: 'matomo', name: 'Matomo', site: msg('Site ID'), sitePlaceholder: '1', url: msg('Matomo address'), urlPlaceholder: 'https://matomo.example.com/' },
  { value: 'google', name: 'Google Analytics', site: msg('Measurement ID'), sitePlaceholder: 'G-XXXXXXXXXX' },
]

const styles = ['info', 'warning', 'danger', 'success']
const styleWords: Record<string, string> = { info: msg('Information'), warning: msg('Warning'), danger: msg('Outage'), success: msg('Resolved') }

function plain(t: Text | undefined): string {
  if (!t) return ''
  if (typeof t === 'string') return t
  return t[''] ?? t.en ?? Object.values(t)[0] ?? ''
}

export function StatusPagesPage() {
  const { t } = useI18n()
  const canWrite = useCan('config:write')
  const list = useResource<PageList>('/config/status_pages')
  const [adding, setAdding] = useState(false)
  const columns: Column<Page>[] = [
    {
      key: 'name', header: t('Page'), primary: true, value: p => p.name + ' ' + plain(p.title),
      render: p => <span className="mon-alert-title"><strong>{plain(p.title)}</strong><small className="muted-text">{p.host || '/status/' + p.name}</small></span>,
    },
    { key: 'components', header: t('Components'), value: p => p.components.length },
    {
      key: 'open', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
      render: p => <a className="button btn-sm" href={'/status/' + encodeURIComponent(p.name)} target="_blank" rel="noopener noreferrer"><Icon name="external-link" size="xs" /><span>{t('Open')}</span></a>,
    },
  ]
  const add = canWrite && (
    <button type="button" className="button primary" onClick={() => setAdding(true)}>
      <Icon name="plus" size="xs" /><span>{t('Add status page')}</span>
    </button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Status pages')} subtitle={t('Public pages that show what the probes agree on, with incidents and maintenance.')} actions={add} />
      <DataTable
        label={t('Status pages')}
        rows={list.data ? list.data.status_pages ?? [] : undefined}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={p => p.name}
        onRowClick={p => navigate(href('/status-pages/' + encodeURIComponent(p.name)))}
        empty={<EmptyState icon="globe" title={t('No status pages yet')} action={add}>{t('A status page tells visitors whether your services work, from every location you probe.')}</EmptyState>}
      />
      {adding && <NewPage version={list.data?.version ?? 0} onClose={() => setAdding(false)} />}
    </div>
  )
}

function NewPage({ version, onClose }: { version: number; onClose: () => void }) {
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
      navigate(href('/status-pages/' + encodeURIComponent(name.trim())))
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open title={t('Add status page')} onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="new-page-form" className="button primary" disabled={busy || !name.trim() || !title.trim() || !picked.length}>{t('Add status page')}</button>
      </>
    )}>
      <form id="new-page-form" className="ws-form" onSubmit={save}>
        <Field label={t('Address name')} htmlFor="sp-name" help={t('Lower-case; the page is at /status/<name>.')}>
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
    </Modal>
  )
}

export function StatusPageEditor({ name }: { name: string }) {
  const { t } = useI18n()
  const list = useResource<PageList>('/config/status_pages')
  const page = list.data?.status_pages?.find(p => p.name === name)
  if (list.loading) return <SkeletonRows rows={10} />
  if (list.data && !page) {
    return (
      <div className="page-stack">
        <PageHeader title={t('Status pages')} />
        <EmptyState icon="search" title={t('There is no status page {name}.', { name })} />
      </div>
    )
  }
  if (!page || !list.data) return <p className="operation-error">{list.error && errorText(list.error)}</p>
  return <Editor key={list.data.version} page={page} version={list.data.version} onSaved={() => void list.reload()} />
}

function Editor({ page, version, onSaved }: { page: Page; version: number; onSaved: () => void }) {
  const { t } = useI18n()
  const canWrite = useCan('config:write')
  const monitors = useResource<MonitorList>('/monitors')
  const names = useMemo(() => new Map((monitors.data?.monitors ?? []).map(m => [m.id, m.name])), [monitors.data])
  const [p, setP] = useState<Page>(page)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [picking, setPicking] = useState<number | null>(null)
  const [badges, setBadges] = useState<{ monitor: string; title: string } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const changed = JSON.stringify(p) !== JSON.stringify(page)
  const set = <K extends keyof Page>(k: K, v: Page[K]) => setP(x => ({ ...x, [k]: v }))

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
      await api.put('/config/status_pages/' + encodeURIComponent(p.name), p, { query: { if_version: version } })
      toast(t('Status page published'))
      onSaved()
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'config.conflict' ? t('Someone changed the configuration meanwhile. Reload the page and make your change again.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const remove = () => confirm({
    title: t('Remove the status page {name}?', { name: plain(p.title) }),
    consequence: t('Its address stops answering. The change is kept in the configuration history and can be reverted.'),
    confirmLabel: t('Remove page'),
    run: async () => {
      await api.del('/config/status_pages/' + encodeURIComponent(p.name), { query: { if_version: version } })
      toast(t('Status page removed'))
      navigate(href('/status-pages'))
    },
  })

  return (
    <form className="page-stack sp-editor" onSubmit={save}>
      <PageHeader
        title={plain(p.title) || p.name}
        subtitle={t('Edit the page in place; visitors see the change once you publish it.')}
        actions={(
          <>
            <a className="button" href={'/status/' + encodeURIComponent(p.name)} target="_blank" rel="noopener noreferrer"><Icon name="external-link" size="xs" /><span>{t('Open page')}</span></a>
            {canWrite && <button type="submit" className="button primary" disabled={busy || !changed}>{t('Publish')}</button>}
          </>
        )}
        menu={canWrite ? [{ label: t('Remove page'), icon: 'trash', danger: true, onSelect: remove }] : undefined}
      />
      {problem && <p className="operation-error" role="alert">{problem}</p>}
      <fieldset disabled={!canWrite} className="mon-fieldset sp-canvas">
        <header className="sp-hero">
          <Inline label={t('Logo address')}>
            <input value={p.logo ?? ''} placeholder="https://example.com/logo.svg" onChange={e => set('logo', e.target.value || undefined)} />
          </Inline>
          {p.logo && <img className="sp-logo" src={p.logo} alt="" height={40} referrerPolicy="no-referrer" />}
          <TextInput className="sp-title" label={t('Title')} value={p.title} onChange={v => set('title', v ?? '')} />
          <TextInput label={t('Description')} multiline value={p.description} onChange={v => set('description', v)} />
        </header>

        <section className="sp-pinned" data-tone={p.pinned?.style ?? 'info'}>
          {p.pinned
            ? (
              <>
                <div className="sp-row">
                  <TextInput label={t('Announcement')} value={p.pinned.title} onChange={v => set('pinned', { ...p.pinned!, title: v ?? '' })} />
                  <select aria-label={t('Style')} value={p.pinned.style ?? 'info'} onChange={e => set('pinned', { ...p.pinned!, style: e.target.value })}>
                    {styles.map(s => <option key={s} value={s}>{t(styleWords[s])}</option>)}
                  </select>
                  <button type="button" className="icon-button" aria-label={t('Remove the announcement')} onClick={() => set('pinned', undefined)}><Icon name="x" size="xs" /></button>
                </div>
                <TextInput label={t('Details')} multiline value={p.pinned.body} onChange={v => set('pinned', { ...p.pinned!, body: v })} />
              </>
            )
            : <button type="button" className="button btn-sm" onClick={() => set('pinned', { title: '', style: 'info' })}><Icon name="plus" size="xs" /><span>{t('Pin an announcement')}</span></button>}
        </section>

        {groups.map((g, gi) => (
          <section key={gi} className="sp-group">
            <div className="sp-row">
              <TextInput label={t('Group title')} value={g.title} placeholder={t('Without a group')}
                onChange={v => commitGroups(groups.map((x, i) => (i === gi ? { ...x, title: v ?? '' } : x)))} />
            </div>
            <ul className="sp-components">
              {g.components.map((cn, ci) => {
                const c = component(cn)
                if (!c) return null
                return (
                  <li key={cn} className="sp-component">
                    <TextInput label={t('Component title')} value={c.title} onChange={v => updateComponent(cn, { title: v ?? '' })} />
                    <small className="muted-text">{(c.services ?? []).map(s => names.get(s) ?? s).join(', ') || t('No monitor')}</small>
                    <span className="sp-component-actions">
                      <button type="button" className="icon-button" aria-label={t('Move up')} disabled={ci === 0} onClick={() => move(gi, ci, -1)}><Icon name="arrow-up" size="xs" /></button>
                      <button type="button" className="icon-button" aria-label={t('Move down')} disabled={ci === g.components.length - 1} onClick={() => move(gi, ci, 1)}><Icon name="arrow-down" size="xs" /></button>
                      <Menu label={t('Actions for {name}', { name: plain(c.title) })} items={[
                        ...(c.services?.length === 1 && !changed ? [{ label: t('Badges'), icon: 'copy', onSelect: () => setBadges({ monitor: c.services![0], title: plain(c.title) }) }] : []),
                        { label: t('Remove from the page'), icon: 'trash', danger: true, onSelect: () => removeComponent(cn) },
                      ]} />
                    </span>
                  </li>
                )
              })}
            </ul>
            <button type="button" className="button btn-sm" onClick={() => setPicking(gi)}><Icon name="plus" size="xs" /><span>{t('Add monitors')}</span></button>
          </section>
        ))}
        <button type="button" className="button btn-sm" onClick={() => commitGroups([...groups.filter(g => plain(g.title) !== ''), { title: t('New group'), components: [] }, ...groups.filter(g => plain(g.title) === '')])}>
          <Icon name="plus" size="xs" /><span>{t('Add a group of components')}</span>
        </button>

        <footer className="sp-foot">
          <TextInput label={t('Footer')} multiline value={p.footer} onChange={v => set('footer', v)} />
          <Inline label={t('Custom domain')}>
            <input value={p.host ?? ''} placeholder="status.example.com" onChange={e => set('host', e.target.value || undefined)} />
          </Inline>
          <Inline label={t('Languages')}>
            <select value={(p.languages ?? ['en']).join(',')} onChange={e => set('languages', e.target.value.split(','))}>
              {pageLanguages.map(([v, words]) => <option key={v} value={v}>{t(words)}</option>)}
            </select>
          </Inline>
          <label className="choice">
            <input type="checkbox" checked={p.show_cert_expiry ?? false} onChange={e => set('show_cert_expiry', e.target.checked || undefined)} />
            <span>{t('Show how many days each component\'s certificate has left')}</span>
          </label>
        </footer>

        <section className="sp-foot sp-look" aria-label={t('In the browser')}>
          <Inline label={t('Refresh every (seconds)')}>
            <input type="number" min={30} max={86400} value={p.refresh_seconds ?? ''} placeholder="300"
              onChange={e => set('refresh_seconds', e.target.value.trim() === '' ? undefined : Number(e.target.value))} />
          </Inline>
          <small className="muted-text">{t('An open page reads its state again this often, without reloading. Every 5 minutes when left empty.')}</small>
          <label className="choice">
            <input type="checkbox" checked={p.noindex ?? false} onChange={e => set('noindex', e.target.checked || undefined)} />
            <span>{t('Hide from search engines')}</span>
          </label>
          <label className="sp-css">
            <span className="sp-inline-label">{t('Custom CSS')}</span>
            <textarea className="mono" rows={6} spellCheck={false} value={p.css ?? ''} placeholder=":root { --ol-accent: #0b7285; }"
              onChange={e => set('css', e.target.value || undefined)} />
          </label>
          <small className="muted-text">{t('Restyles this page and its incidents only. It may not load anything: no url(), @import, @font-face, image-set() or backslashes, at most 16 KiB.')}</small>
          <AnalyticsFields value={p.analytics} onChange={v => set('analytics', v)} />
        </section>
      </fieldset>
      {picking !== null && (
        <PickMonitors monitors={monitors.data} taken={p.components.map(c => c.name)} onClose={() => setPicking(null)}
          onPick={ids => { addComponents(picking, ids); setPicking(null) }} />
      )}
      {badges && <Badges page={p.name} monitor={badges.monitor} title={badges.title} onClose={() => setBadges(null)} />}
      {confirmDialog}
    </form>
  )
}

// pageLanguages are the languages a page can be shown in, the first its default.
const pageLanguages: [string, string][] = [
  ['en', msg('English')], ['zh', msg('Chinese')], ['en,zh', msg('English and Chinese')], ['zh,en', msg('Chinese and English')],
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
    <Modal open wide title={t('Badges for {name}', { name: title })} onClose={onClose}
      footer={<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>}>
      <p className="muted-text">{t('For a README or a wiki. A badge says no more than the published page does.')}</p>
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
    </Modal>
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
        {left.length === 0 && <p className="muted-text">{t('Every monitor is on the page already.')}</p>}
      </div>
    </Modal>
  )
}

function Inline({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="sp-inline">
      <span className="sp-inline-label">{label}</span>
      {children}
    </label>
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
        <button type="button" className="sp-lang-toggle" title={t('A wording per language')} aria-label={t('A wording per language')} onClick={() => onChange({ en: plain(value), zh: '' })}><Icon name="globe" size="xs" /></button>
      </span>
    )
  }
  const obj = value as Record<string, string>
  return (
    <span className={'sp-text sp-text-langs ' + (className ?? '')}>
      {['en', 'zh'].map(l => (
        <span key={l} className="sp-lang"><small>{l}</small>{input(obj[l] ?? '', s => onChange({ ...obj, [l]: s }), l)}</span>
      ))}
    </span>
  )
}

// AnalyticsFields choose the web analytics service a page counts its readers with, if any. The page
// loads that service's script, and nothing else from outside Beacon.
function AnalyticsFields({ value, onChange }: { value?: Analytics; onChange: (v: Analytics | undefined) => void }) {
  const { t } = useI18n()
  const p = analyticsProviders.find(x => x.value === value?.provider)
  return (
    <>
      <Inline label={t('Analytics')}>
        <select value={value?.provider ?? ''}
          onChange={e => onChange(e.target.value ? { provider: e.target.value, site_id: value?.site_id ?? '', url: e.target.value === 'google' ? undefined : value?.url } : undefined)}>
          <option value="">{t('None')}</option>
          {analyticsProviders.map(x => <option key={x.value} value={x.value}>{x.name}</option>)}
        </select>
      </Inline>
      {value && p && (
        <>
          <Inline label={t(p.site)}>
            <input value={value.site_id} placeholder={p.sitePlaceholder} spellCheck={false}
              onChange={e => onChange({ ...value, site_id: e.target.value.trim() })} />
          </Inline>
          {p.url && (
            <Inline label={t(p.url)}>
              <input type="url" value={value.url ?? ''} placeholder={p.urlPlaceholder} spellCheck={false}
                onChange={e => onChange({ ...value, url: e.target.value.trim() || undefined })} />
            </Inline>
          )}
        </>
      )}
      <small className="muted-text">{t('Counts the page\'s readers with the service you choose: the page loads its script, and its security policy lets that service in and nothing else.')}</small>
    </>
  )
}
