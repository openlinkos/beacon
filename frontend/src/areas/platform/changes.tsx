// Changes: what changed around the alerts, one list for each kind: deploys and other change events, from CI, Flux
// and Beacon itself (GET /changes), and the versions of the monitoring configuration (GET /config/history,
// ?view=configuration). Each is narrowed as every list of records is. A record unfolds (?change=ID, ?version=N unfold
// one): a version with what it changed, line by line (GET /config/history/{version}), and, for whoever may change the
// configuration, Revert.
import { useEffect, useState } from 'react'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate, useQueryParam } from '../../lib/router'
import { useCan } from '../../lib/session'
import { viaText } from '../../lib/words'
import {
  Choose, ClearFilters, DataTable, Mark, Moment, Mono, NoRecords, PageHeader, setFilter, SkeletonRows, Tabs, TimeRange, toast, useAsked, useConfirm, useFilters, useTimeRange, Who,
} from '../../ui'
import type { Column } from '../../ui'
import { WhoFilter } from '../access/filters'

type Change = {
  id: string; time: string; source: string; kind: string; service?: string; machine?: string
  summary: string; url?: string; revision?: string; object?: string; posted_by: string
}
type ConfigItem = { kind: string; key: string; op: string; before?: unknown; after?: unknown }
type Version = { version: number; time: string; actor: string; via: string; action: string; reverts?: number; note?: string; items: ConfigItem[] }

// The kinds of change, each with its name and mark.
const kinds: Record<string, [string, string]> = {
  deploy: [msg('Deploy'), 'upload'], start: [msg('Service start'), 'play'], drill: [msg('Alert drill'), 'bell'],
  rollback: [msg('Rollback'), 'corner-down-left'], config: [msg('Configuration change'), 'settings'], change: [msg('Other change'), 'git-commit'],
}
// What was done to a part of the monitoring configuration.
const opMarks: Record<string, string> = {
  added: 'plus', changed: 'edit', put: 'edit', removed: 'minus', delete: 'minus', import: 'upload', revert: 'corner-down-left',
}
const itemWords: Record<string, string> = {
  location: msg('Probe location'), locations: msg('Probe location'), resource: msg('Expiring resource'), resources: msg('Expiring resource'),
  docker_host: msg('Docker host'), docker_hosts: msg('Docker host'),
  tag: msg('Tag'), tags: msg('Tag'), status_page: msg('Status page'), status_pages: msg('Status page'), monitor: msg('Monitor'), monitors: msg('Monitor'),
  heartbeat: msg('Heartbeat'), heartbeats: msg('Heartbeat'), targets: msg('Target set'), module: msg('Check profile'), modules: msg('Check profile'),
}
// partText names a kind of the configuration's parts.
export const partText = (t: (s: string) => string, kind: string) => (itemWords[kind] ? t(itemWords[kind]) : kind)

const opWords: Record<string, string> = {
  added: msg('Add item'), changed: msg('Modify item'), put: msg('Modify item'), removed: msg('Remove item'), delete: msg('Remove item'),
  import: msg('Import items'), revert: msg('Revert version'),
}

// lines is a value as the lines of its indented JSON.
function lines(v: unknown): string[] {
  return v === undefined || v === null ? [] : JSON.stringify(v, null, 2).split('\n')
}

// diff is a line diff of a and b (longest common subsequence), each line marked +, - or a space.
function diff(a: string[], b: string[]): { op: string; text: string }[] {
  if (a.length * b.length > 4_000_000) return [...a.map(text => ({ op: '-', text })), ...b.map(text => ({ op: '+', text }))]
  const n = a.length, m = b.length
  const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1))
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) lcs[i][j] = a[i] === b[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1])
  const out: { op: string; text: string }[] = []
  let i = 0, j = 0
  while (i < n && j < m) {
    if (a[i] === b[j]) { out.push({ op: ' ', text: a[i] }); i++; j++ } else if (lcs[i + 1][j] >= lcs[i][j + 1]) out.push({ op: '-', text: a[i++] })
    else out.push({ op: '+', text: b[j++] })
  }
  while (i < n) out.push({ op: '-', text: a[i++] })
  while (j < m) out.push({ op: '+', text: b[j++] })
  return out
}

function Deploys() {
  const { t } = useI18n()
  const { change: asked, range, from, kind: ofKind, source: ofSource } = useAsked('change', 'range', 'from', 'kind', 'source')
  const changes = useResource<{ changes: Change[] }>('/changes', { query: { ...useTimeRange(), limit: 500 }, interval: 60_000 })
  const all = changes.data?.changes
  const rows = all?.filter(c => (!ofKind || c.kind === ofKind) && (!ofSource || c.source === ofSource))
  const { count, narrowed, clear } = useFilters(['range', 'from', 'to', 'kind', 'source'])
  const known = !!rows?.some(c => c.id === asked)
  // the one a link asks for may be older than the last week
  useEffect(() => { if (asked && all && !known && range !== '30d' && !from) setFilter({ range: '30d' }) }, [asked, all, known, range, from])
  const summary = (c: Change) => {
    if (c.source !== 'beacon') return c.summary
    const started = /^Beacon (\S+) started(?:, after (\S+?))?\.$/.exec(c.summary)
    if (started) return started[2] ? t('Beacon {version} started, after {previous}', { version: started[1], previous: started[2] }) : t('Beacon {version} started', { version: started[1] })
    return c.summary
  }
  const kind = (c: Change) => (kinds[c.kind] ? t(kinds[c.kind][0]) : c.kind)
  const source = (c: Change) => (c.source === 'beacon' ? 'Beacon' : c.source)
  const poster = (c: Change) => (c.posted_by.toLowerCase() === c.source.toLowerCase() ? '' : c.posted_by)
  const columns: Column<Change>[] = [
    {
      key: 'summary', header: t('Summary'), value: c => summary(c) + ' ' + (c.revision ?? '') + ' ' + (c.object ?? ''), primary: true, className: 'cell-line',
      render: c => <span className="log-action"><Mark icon={kinds[c.kind]?.[1] ?? 'git-commit'} size="sm" /><strong>{summary(c)}</strong></span>,
    },
    { key: 'source', header: t('Source'), value: source },
    { key: 'target', header: t('Target'), value: c => c.service || c.machine || '', render: c => <span className="nowrap">{c.service || c.machine}</span> },
    { key: 'kind', header: t('Kind'), value: kind, render: c => <span className="nowrap">{kind(c)}</span> },
    { key: 'time', header: t('Time'), value: c => c.time, render: c => <Moment at={c.time} />, searchable: false },
  ]
  const sources = [...new Set((all ?? []).map(c => c.source))].sort()
  return (
    <DataTable
      label={t('Deploys')}
      rows={rows}
      loading={changes.loading}
      error={changes.error && errorText(changes.error)}
      rowKey={c => c.id}
      columns={columns.map(c => ({ ...c, sortable: false }))}
      filterRow={count}
      filters={<>
        <TimeRange />
        <Choose label={t('Source')} value={ofSource} choices={[{ options: sources.map(x => [x, x === 'beacon' ? 'Beacon' : x]) }]} onChange={v => setFilter({ source: v })} />
        <Choose label={t('Kind')} value={ofKind} choices={[{ options: Object.entries(kinds).map(([k, [name]]) => [k, t(name)]) }]} onChange={v => setFilter({ kind: v })} />
        <ClearFilters count={count} onClear={clear} />
      </>}
      expand={c => (
        <dl className="facts-line">
          {c.service && <div><dt>{t('Service')}</dt><dd>{c.service}</dd></div>}
          {c.machine && <div><dt>{t('Machine')}</dt><dd>{c.machine}</dd></div>}
          {c.object && <div><dt>{t('Object')}</dt><dd><Mono>{c.object}</Mono></dd></div>}
          {c.revision && <div><dt>{t('Revision')}</dt><dd><Mono>{c.revision}</Mono></dd></div>}
          <div><dt>{t('Source')}</dt><dd>{source(c)}{poster(c) && ' · ' + poster(c)}</dd></div>
          {c.url && /^https?:\/\//.test(c.url) && <div><dt>{t('Link')}</dt><dd><a href={c.url} target="_blank" rel="noopener noreferrer">{c.url}</a></dd></div>}
        </dl>
      )}
      unfolded={known ? asked : undefined}
      empty={<NoRecords icon="git-commit" what={t('No changes in this time')} narrowed={narrowed} onClear={clear} />}
    />
  )
}

// VersionDetail is what a version changed, each part of the configuration as a diff, and what it was changed through.
function VersionDetail({ version, onReverted }: { version: number; onReverted: () => void }) {
  const { t } = useI18n()
  const canRevert = useCan('config:write')
  const change = useResource<Version>('/config/history/' + version)
  const [confirm, dialog] = useConfirm()
  const v = change.data
  const revert = () => confirm({
    title: t('Revert version {n}?', { n: version }),
    consequence: t('A new version undoes this one, and the probes pick it up at once.'),
    confirmLabel: t('Revert'),
    danger: true,
    run: async () => {
      await api.post('/config/history/' + version + '/revert', undefined, { query: { note: 'Revert #' + version } })
      toast(t('Reverted version {n}', { n: version }))
      onReverted()
    },
  })
  if (change.error && !v) return <p className="operation-error" role="alert">{errorText(change.error)}</p>
  if (!v) return <SkeletonRows rows={2} />
  return (
    <>
      <dl className="facts-line"><div><dt>{t('Through')}</dt><dd>{viaText(t, v.via)}</dd></div></dl>
      {v.items.map(it => (
        <div key={it.kind + '/' + it.key} className="diff-block">
          <strong>{t(opWords[it.op] ?? it.op)} · {partText(t, it.kind)} <Mono>{it.key}</Mono></strong>
          <pre className="change-diff">{diff(lines(it.before), lines(it.after)).map((l, i) => (
            <span key={i} data-tone={l.op === '+' ? 'success' : l.op === '-' ? 'danger' : undefined}>{l.op + ' ' + l.text}</span>
          ))}</pre>
        </div>
      ))}
      {canRevert && <div><button type="button" className="button btn-sm danger" onClick={revert}>{t('Revert')}</button></div>}
      {dialog}
    </>
  )
}

// the kinds of the configuration's parts that a version is looked for by
const itemKinds = ['monitor', 'status_page', 'location', 'docker_host', 'resource', 'tag']

function Versions() {
  const { t } = useI18n()
  const asked = Number(useQueryParam('version')) || 0
  const query = { ...useAsked('person', 'actor', 'kind'), ...useTimeRange('') } // few a month: any time
  const { count, narrowed: filtered, clear } = useFilters(['range', 'from', 'to', 'person', 'actor', 'kind'])
  const narrowed = JSON.stringify(query)
  const [paged, setPaged] = useState<{ of: string; before: number[] }>({ of: '', before: [] })
  const before = paged.of === narrowed ? paged.before : [] // another list begins at its newest
  const setBefore = (next: number[]) => setPaged({ of: narrowed, before: next })
  const page = before[before.length - 1]
  const history = useResource<{ changes: Version[] }>('/config/history', { query: { ...query, before: page, limit: 50 } })
  const rows = history.data?.changes
  const oldest = rows?.length ? rows[rows.length - 1].version : 0
  const older = rows?.length === 50 ? oldest : 0
  useEffect(() => { if (asked && older && asked < older && !before.length) setBefore([asked + 1]) }, [asked, older]) // eslint-disable-line react-hooks/exhaustive-deps
  const what = (v: Version) => v.items.map(it => `${t(opWords[it.op] ?? it.op)} ${partText(t, it.kind)} ${it.key}`).join(', ') || t(opWords[v.action] ?? v.action)
  const mark = (v: Version) => opMarks[v.reverts ? 'revert' : v.items.length === 1 ? v.items[0].op : v.action] ?? 'layers'
  const columns: Column<Version>[] = [
    { key: 'what', header: t('What changed'), primary: true, className: 'cell-line', render: v => <span className="log-action"><Mark icon={mark(v)} size="sm" /><span className="group-name"><strong>{what(v)}</strong>{v.note && <small>{v.note}</small>}</span></span> },
    { key: 'who', header: t('Done by'), render: v => <Who name={v.actor} /> },
    { key: 'version', header: t('Version'), align: 'end', render: v => <span className="nowrap">#{v.version}</span>, keep: true },
    { key: 'time', header: t('Time'), render: v => <Moment at={v.time} /> },
  ]
  return (
    <DataTable
      label={t('Monitoring configuration')}
      rows={rows}
      loading={history.loading}
      error={history.error && errorText(history.error)}
      rowKey={v => String(v.version)}
      columns={columns.map(c => ({ ...c, sortable: false }))}
      pageSize={0}
      search={false}
      filterRow={count}
      filters={<>
        <TimeRange standard="" />
        <WhoFilter />
        <Choose label={t('Kind')} value={query.kind} choices={[{ options: itemKinds.map(k => [k, partText(t, k)]) }]} onChange={v => setFilter({ kind: v })} />
        <ClearFilters count={count} onClear={clear} />
      </>}
      expand={v => <VersionDetail version={v.version} onReverted={() => { setBefore([]); void history.reload() }} />}
      unfolded={rows?.some(v => v.version === asked) ? String(asked) : undefined}
      footer={(before.length > 0 || older > 0) && (
        <>
          <span />
          <div className="pager-btns">
            <button type="button" className="button btn-sm" disabled={!before.length} onClick={() => setBefore(before.slice(0, -1))}>{t('Newer')}</button>
            <button type="button" className="button btn-sm" disabled={!older} onClick={() => setBefore([...before, older])}>{t('Older')}</button>
          </div>
        </>
      )}
      empty={<NoRecords icon="layers" standard="" what={t('No versions yet')} narrowed={filtered} onClear={clear} />}
    />
  )
}

export function ChangesPage() {
  const { t } = useI18n()
  const version = useQueryParam('version')
  const view = useQueryParam('view') || (version ? 'configuration' : 'deploys')
  // an older address of the versions
  useEffect(() => { if (location.hash === '#versions') navigate(href('/changes?view=configuration'), true) }, [])
  return (
    <div className="page-stack">
      <PageHeader title={t('Changes')} />
      <Tabs label={t('Changes')} items={[{ key: 'deploys', label: t('Deploys') }, { key: 'configuration', label: t('Monitoring configuration') }]} value={view}
        onChange={key => setFilter({ view: key === 'deploys' ? null : key, change: null, version: null, range: null, from: null, to: null, person: null, actor: null, kind: null, source: null })} />
      {view === 'configuration' ? <Versions key="versions" /> : <Deploys key="deploys" />}
    </div>
  )
}
