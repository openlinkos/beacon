// Changes: what changed around the alerts. Deploys and other change events from CI, Flux and Beacon
// itself (GET /changes), then the versions of the monitoring configuration (GET /config/history), each
// opened in a drawer with what it changed (GET /config/history/{version}) and reverted from there by
// whoever may change the configuration (POST /config/history/{version}/revert).
import { useEffect, useMemo, useState } from 'react'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useCan } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Mono, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'

type Change = {
  id: string; time: string; source: string; kind: string; service?: string; machine?: string
  summary: string; url?: string; revision?: string; object?: string; posted_by: string
}
type ConfigItem = { kind: string; key: string; op: string; before?: unknown; after?: unknown }
type Version = { version: number; time: string; actor: string; via: string; action: string; reverts?: number; note?: string; items: ConfigItem[] }

const ranges = [
  { value: '24h', label: msg('Last 24 hours') },
  { value: '168h', label: msg('Last 7 days') },
  { value: '720h', label: msg('Last 30 days') },
]

const kindWords: Record<string, string> = {
  deploy: msg('Deploy'), start: msg('Service start'), drill: msg('Alert drill'), rollback: msg('Rollback'),
  config: msg('Configuration change'), change: msg('Other change'),
}
const itemWords: Record<string, string> = {
  location: msg('Probe location'), locations: msg('Probe location'), resource: msg('Expiring resource'), resources: msg('Expiring resource'),
  status_page: msg('Status page'), status_pages: msg('Status page'), monitor: msg('Monitor'), monitors: msg('Monitor'),
  heartbeat: msg('Heartbeat'), heartbeats: msg('Heartbeat'), targets: msg('Target set'), module: msg('Check profile'), modules: msg('Check profile'),
}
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
  const { t, format } = useI18n()
  const [since, setSince] = useState('168h')
  const changes = useResource<{ changes: Change[] }>('/changes', { query: { since, limit: 500 }, interval: 60_000 })
  const summary = (c: Change) => {
    if (c.source !== 'beacon') return c.summary
    const started = /^Beacon (\S+) started(?:, after (\S+?))?\.$/.exec(c.summary)
    if (started) return started[2] ? t('Beacon {version} started, after {previous}', { version: started[1], previous: started[2] }) : t('Beacon {version} started', { version: started[1] })
    return c.summary
  }
  const kind = (c: Change) => (kindWords[c.kind] ? t(kindWords[c.kind]) : c.kind)
  const columns: Column<Change>[] = [
    { key: 'time', header: t('Time'), value: c => c.time, render: c => <span title={format.dateTime(c.time)}>{format.relative(c.time)}</span>, width: '150px', searchable: false },
    { key: 'kind', header: t('Kind'), value: kind, render: c => <strong>{kind(c)}</strong>, primary: true },
    { key: 'target', header: t('Target'), value: c => c.service || c.machine || '', render: c => c.service || c.machine || '—' },
    { key: 'summary', header: t('Summary'), value: c => summary(c) + ' ' + (c.revision ?? '') + ' ' + (c.object ?? ''), render: c => (c.url && /^https?:\/\//.test(c.url) ? <a href={c.url} target="_blank" rel="noopener noreferrer">{summary(c)}</a> : summary(c)) },
    { key: 'source', header: t('Source'), value: c => c.source, render: c => <><Mono>{c.source === 'beacon' ? 'Beacon' : c.source}</Mono>{c.posted_by && c.posted_by.toLowerCase() !== c.source.toLowerCase() && <span className="row-sub">{c.posted_by}</span>}</> },
  ]
  return (
    <section className="page-section" id="deploys" aria-labelledby="deploys-title">
      <div className="section-heading">
        <h2 id="deploys-title">{t('Deploys')}</h2>
        <select value={since} onChange={e => setSince(e.target.value)} aria-label={t('Time range')}>
          {ranges.map(r => <option key={r.value} value={r.value}>{t(r.label)}</option>)}
        </select>
      </div>
      {changes.error ? <EmptyState icon="triangle-alert" title={errorText(changes.error)} /> : (
        <DataTable
          label={t('Deploys')}
          rows={changes.data?.changes}
          rowKey={c => c.id}
          columns={columns}
          search
          defaultSort={{ key: 'time', dir: 'desc' }}
          empty={<EmptyState icon="history" title={t('No changes in this time')}>{t('CI, Flux and scripts send deploys and other changes to the gateway; alerts show the ones around them.')}</EmptyState>}
        />
      )}
    </section>
  )
}

function VersionDrawer({ version, onClose, onReverted }: { version: number; onClose: () => void; onReverted: () => void }) {
  const { t, format } = useI18n()
  const canRevert = useCan('config:write')
  const change = useResource<Version>('/config/history/' + version)
  const [confirm, dialog] = useConfirm()
  const v = change.data
  const revert = () => confirm({
    title: t('Revert version {n}?', { n: version }),
    consequence: t('Beacon makes a new version that puts back what this one changed. The probes pick it up at once.'),
    confirmLabel: t('Revert'),
    danger: true,
    run: async () => {
      await api.post('/config/history/' + version + '/revert', undefined, { query: { note: 'Revert #' + version } })
      toast(t('Reverted version {n}', { n: version }))
      onReverted()
    },
  })
  return (
    <Drawer open title={t('Version {n}', { n: version })} onClose={onClose}
      footer={canRevert && v && <button type="button" className="button danger" onClick={revert}>{t('Revert')}</button>}>
      {change.error && <p className="operation-error">{errorText(change.error)}</p>}
      {v && (
        <div className="admin-form">
          <p className="muted-text">{format.dateTime(v.time)} · {v.actor}{v.note ? ' · ' + v.note : ''}</p>
          {v.items.map(it => (
            <div key={it.kind + '/' + it.key} className="diff-block">
              <strong>{t(opWords[it.op] ?? it.op)} · {itemWords[it.kind] ? t(itemWords[it.kind]) : it.kind}: <Mono>{it.key}</Mono></strong>
              <pre className="change-diff">{diff(lines(it.before), lines(it.after)).map((l, i) => (
                <span key={i} data-tone={l.op === '+' ? 'success' : l.op === '-' ? 'danger' : undefined}>{l.op + ' ' + l.text}</span>
              ))}</pre>
            </div>
          ))}
        </div>
      )}
      {dialog}
    </Drawer>
  )
}

function Versions() {
  const { t, format } = useI18n()
  const [before, setBefore] = useState<number[]>([])
  const [open, setOpen] = useState(0)
  const page = before[before.length - 1]
  const history = useResource<{ changes: Version[] }>('/config/history', { query: { before: page, limit: 50 } })
  const rows = history.data?.changes
  const older = rows && rows.length === 50 ? rows[rows.length - 1].version : 0
  const what = (v: Version) => v.items.map(it => `${t(opWords[it.op] ?? it.op)} ${itemWords[it.kind] ? t(itemWords[it.kind]) : it.kind} ${it.key}`).join(', ') || t(opWords[v.action] ?? v.action)
  const columns: Column<Version>[] = [
    { key: 'version', header: t('Version'), value: v => v.version, render: v => <strong>{t('Version {n}', { n: v.version })}</strong>, width: '120px', primary: true },
    { key: 'time', header: t('Time'), value: v => v.time, render: v => <span title={format.dateTime(v.time)}>{format.relative(v.time)}</span>, width: '150px' },
    { key: 'who', header: t('Who'), value: v => v.actor, render: v => <>{v.actor}<span className="row-sub">{v.via}</span></> },
    { key: 'what', header: t('What changed'), value: what, render: v => <>{what(v)}{v.note && <span className="row-sub">{v.note}</span>}</> },
  ]
  return (
    <section className="page-section" id="versions" aria-labelledby="versions-title">
      <div className="section-heading"><h2 id="versions-title">{t('Monitoring configuration versions')}</h2></div>
      {history.error ? <EmptyState icon="triangle-alert" title={errorText(history.error)} /> : (
        <DataTable label={t('Monitoring configuration versions')} rows={rows} rowKey={v => String(v.version)} columns={columns}
          onRowClick={v => setOpen(v.version)} activeKey={open ? String(open) : undefined} pageSize={0} defaultSort={{ key: 'version', dir: 'desc' }}
          empty={<EmptyState icon="layers" title={t('No versions yet')} />} />
      )}
      {(before.length > 0 || older > 0) && (
        <nav className="pager">
          <span />
          <div className="pager-btns">
            {before.length > 0 && <button type="button" className="button btn-sm" onClick={() => setBefore(b => b.slice(0, -1))}>{t('Newer')}</button>}
            {older > 0 && <button type="button" className="button btn-sm" onClick={() => setBefore(b => [...b, older])}>{t('Older')}</button>}
          </div>
        </nav>
      )}
      {open > 0 && <VersionDrawer version={open} onClose={() => setOpen(0)} onReverted={() => { setOpen(0); setBefore([]); void history.reload() }} />}
    </section>
  )
}

export function ChangesPage() {
  const { t } = useI18n()
  // An address with #versions opens at the versions.
  const hash = useMemo(() => location.hash, [])
  useEffect(() => {
    if (hash !== '#versions') return
    const timer = window.setTimeout(() => document.getElementById('versions')?.scrollIntoView(), 300)
    return () => window.clearTimeout(timer)
  }, [hash])
  return (
    <div className="page-stack">
      <PageHeader title={t('Changes')} subtitle={t('Deploys and other changes around the alerts, and every version of the monitoring configuration.')} />
      <Deploys />
      <Versions />
    </div>
  )
}
