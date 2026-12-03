// The audit log and the sign-in log: table pages. Filters live in the address (?actor=, ?result=, ?from=),
// the server filters and pages (limit and offset), and "Load more" reads the next page. A row opens a
// drawer with the whole entry; Export CSV downloads what the filters select. GET /audit and GET /sign-ins.
import { useEffect, useMemo, useState } from 'react'
import { api, errorText } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, ExportCSV, Mono, PageHeader } from '../../ui'
import type { Column } from '../../ui'
import { device, useMethodName } from './account'

const PAGE = 200

// useLog reads a log page by page, from the filters in the address.
function useLog<T>(path: string, key: string, query: Record<string, string>) {
  const [rows, setRows] = useState<T[] | undefined>(undefined)
  const [total, setTotal] = useState(0)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const q = JSON.stringify(query)
  useEffect(() => {
    const ctl = new AbortController()
    setLoading(true)
    api.get<Record<string, unknown>>(path, { signal: ctl.signal, query: { ...JSON.parse(q), limit: PAGE } })
      .then(out => { setRows((out[key] as T[]) ?? []); setTotal(Number(out.total ?? 0)); setError('') })
      .catch(err => { if (!ctl.signal.aborted) setError(errorText(err)) })
      .finally(() => { if (!ctl.signal.aborted) setLoading(false) })
    return () => ctl.abort()
  }, [path, key, q])
  async function more() {
    const out = await api.get<Record<string, unknown>>(path, { query: { ...JSON.parse(q), limit: PAGE, offset: rows?.length ?? 0 } })
    setRows([...(rows ?? []), ...((out[key] as T[]) ?? [])])
  }
  return { rows, total, error, loading, more }
}

// since turns a range chip into an RFC 3339 time.
function since(range: string): string {
  const hours: Record<string, number> = { '1h': 1, '24h': 24, '7d': 168, '30d': 720 }
  return hours[range] ? new Date(Date.now() - hours[range] * 3600_000).toISOString() : ''
}

function RangeChips({ value }: { value: string }) {
  const { t } = useI18n()
  const ranges: [string, string][] = [['', t('Any time')], ['1h', t('Last hour')], ['24h', t('Last 24 hours')], ['7d', t('Last 7 days')], ['30d', t('Last 30 days')]]
  return (
    <select aria-label={t('Time range')} value={value} onChange={e => setQuery({ range: e.target.value || null })}>
      {ranges.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
    </select>
  )
}

function TextFilter({ name, label, value }: { name: string; label: string; value: string }) {
  const [draft, setDraft] = useState(value)
  useEffect(() => setDraft(value), [value])
  return (
    <input
      type="search" aria-label={label} placeholder={label} value={draft} onChange={e => setDraft(e.target.value)}
      onKeyDown={e => { if (e.key === 'Enter') setQuery({ [name]: draft.trim() || null }) }}
      onBlur={() => { if (draft.trim() !== value) setQuery({ [name]: draft.trim() || null }) }}
    />
  )
}

function More({ shown, total, more }: { shown: number; total: number; more: () => Promise<void> }) {
  const { t } = useI18n()
  const [busy, setBusy] = useState(false)
  return (
    <div className="log-more">
      {shown < total
        ? <button type="button" className="button" disabled={busy} onClick={() => { setBusy(true); void more().finally(() => setBusy(false)) }}>{t('Load more ({shown} of {total})', { shown, total })}</button>
        : total > 0 && <small className="muted-text">{t('{total} entries', { total })}</small>}
    </div>
  )
}

// ---- the audit log

type AuditEntry = { time: string; actor: string; via: string; action: string; target?: string; detail?: string }

export function AuditPage() {
  const { t, format } = useI18n()
  const actor = useQueryParam('actor'), action = useQueryParam('action'), target = useQueryParam('target'), range = useQueryParam('range')
  const query = useMemo(() => ({ actor, action, target, from: since(range) }), [actor, action, target, range])
  const log = useLog<AuditEntry>('/audit', 'entries', query)
  const [open, setOpen] = useState<AuditEntry | null>(null)
  const columns: Column<AuditEntry>[] = [
    { key: 'time', header: t('Time'), width: '170px', render: e => <time className="nowrap" dateTime={e.time} title={e.time}>{format.dateTime(e.time)}</time> },
    { key: 'actor', header: t('Who'), primary: true, render: e => <button type="button" className="link-button" onClick={ev => { ev.stopPropagation(); setQuery({ actor: e.actor }) }}>{e.actor}</button> },
    { key: 'action', header: t('Action'), render: e => <Mono>{e.action}</Mono> },
    { key: 'target', header: t('Object'), render: e => e.target ? <Mono>{e.target}</Mono> : '—' },
    { key: 'via', header: t('Via'), width: '100px', phone: false },
    { key: 'detail', header: t('Detail'), phone: false, render: e => <span className="cell-clip">{e.detail || ''}</span> },
  ]
  return (
    <div className="page-stack">
      <PageHeader title={t('Audit log')} subtitle={t('Every change made through the console, the API, MCP, the cards and the command line, with who made it. The log is hash-chained.')}
        actions={<ExportCSV path="/audit" query={query} />} />
      <DataTable
        label={t('Audit log')}
        rows={log.rows}
        loading={log.loading}
        error={log.error}
        columns={columns}
        rowKey={e => e.time + e.actor + e.action + (e.target ?? '')}
        search={false}
        pageSize={0}
        filters={(
          <div className="log-filters">
            <TextFilter name="actor" label={t('Who')} value={actor} />
            <TextFilter name="action" label={t('Action')} value={action} />
            <TextFilter name="target" label={t('Object')} value={target} />
            <RangeChips value={range} />
          </div>
        )}
        onRowClick={setOpen}
        empty={<p className="field-help">{t('Nothing recorded matches.')}</p>}
      />
      {log.rows && <More shown={log.rows.length} total={log.total} more={log.more} />}
      <Drawer open={open !== null} title={open?.action ?? ''} subtitle={open ? format.dateTime(open.time) : ''} onClose={() => setOpen(null)}>
        {open && (
          <dl className="facts">
            <div><dt>{t('Who')}</dt><dd>{open.actor}</dd></div>
            <div><dt>{t('Via')}</dt><dd>{open.via}</dd></div>
            <div><dt>{t('Action')}</dt><dd><Mono>{open.action}</Mono></dd></div>
            <div><dt>{t('Object')}</dt><dd>{open.target ? <Mono>{open.target}</Mono> : '—'}</dd></div>
            <div><dt>{t('Detail')}</dt><dd className="pre-wrap">{open.detail || '—'}</dd></div>
          </dl>
        )}
      </Drawer>
    </div>
  )
}

// ---- the sign-in log

type SignIn = { seq: number; time: string; username: string; agent?: string; kind: string; method: string; result: string; address?: string; user_agent?: string; detail?: string }

function useResultName(): (r: string) => { label: string; tone: string } {
  const { t } = useI18n()
  return r => ({
    success: { label: t('Succeeded'), tone: 'success' },
    wrong_password: { label: t('Wrong password'), tone: 'danger' },
    wrong_code: { label: t('Wrong code'), tone: 'danger' },
    wrong_key: { label: t('Key not accepted'), tone: 'danger' },
    locked: { label: t('Locked out'), tone: 'warning' },
    disabled: { label: t('Account disabled'), tone: 'warning' },
    refused: { label: t('Refused'), tone: 'danger' },
  } as Record<string, { label: string; tone: string }>)[r] ?? { label: r, tone: 'neutral' }
}

export function SignInsPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write') && me.kind !== 'agent'
  const username = useQueryParam('username'), result = useQueryParam('result'), kind = useQueryParam('kind'), range = useQueryParam('range')
  const query = useMemo(() => ({ username, result, kind, from: since(range) }), [username, result, kind, range])
  const log = useLog<SignIn>('/sign-ins', 'sign_ins', query)
  const methodName = useMethodName()
  const resultName = useResultName()
  const [open, setOpen] = useState<SignIn | null>(null)
  const kinds: Record<string, string> = { console: t('Console'), oauth: t('MCP client'), ssh: t('SSH'), extension: t('Browser extension') }
  const columns: Column<SignIn>[] = [
    { key: 'time', header: t('Time'), width: '170px', render: s => <time className="nowrap" dateTime={s.time} title={s.time}>{format.dateTime(s.time)}</time> },
    { key: 'username', header: t('Username'), primary: true, render: s => <span>{s.username}{s.agent ? ' / ' + s.agent : ''}</span> },
    { key: 'result', header: t('Result'), render: s => { const r = resultName(s.result); return <span className="state-pill" data-tone={r.tone}>{r.label}</span> } },
    { key: 'kind', header: t('To'), value: s => kinds[s.kind] ?? s.kind, width: '110px' },
    { key: 'method', header: t('Sign-in method'), value: s => methodName(s.method), phone: false },
    { key: 'address', header: t('Address'), render: s => s.address ? <Mono>{s.address}</Mono> : '—' },
    { key: 'device', header: t('Device'), value: s => s.user_agent ? device(s.user_agent) : '', phone: false },
  ]
  const results = ['success', 'wrong_password', 'wrong_code', 'wrong_key', 'locked', 'disabled', 'refused']
  return (
    <div className="page-stack">
      <PageHeader
        title={t('Sign-ins')}
        subtitle={admin
          ? t('Every attempt to sign in to the console, for an MCP client and to the SSH channel, whether it worked or not.')
          : t('Your attempts to sign in, whether they worked or not.')}
        actions={<ExportCSV path="/sign-ins" query={query} />}
      />
      <DataTable
        label={t('Sign-ins')}
        rows={log.rows}
        loading={log.loading}
        error={log.error}
        columns={columns}
        rowKey={s => String(s.seq)}
        search={false}
        pageSize={0}
        filters={(
          <div className="log-filters">
            {admin && <TextFilter name="username" label={t('Username')} value={username} />}
            <select aria-label={t('Result')} value={result} onChange={e => setQuery({ result: e.target.value || null })}>
              <option value="">{t('Any result')}</option>
              {results.map(r => <option key={r} value={r}>{resultName(r).label}</option>)}
            </select>
            <select aria-label={t('To')} value={kind} onChange={e => setQuery({ kind: e.target.value || null })}>
              <option value="">{t('Anywhere')}</option>
              {Object.entries(kinds).map(([k, label]) => <option key={k} value={k}>{label}</option>)}
            </select>
            <RangeChips value={range} />
          </div>
        )}
        onRowClick={setOpen}
        empty={<p className="field-help">{t('No sign-ins match.')}</p>}
      />
      {log.rows && <More shown={log.rows.length} total={log.total} more={log.more} />}
      <Drawer open={open !== null} title={open ? open.username + (open.agent ? ' / ' + open.agent : '') : ''} subtitle={open ? format.dateTime(open.time) : ''} onClose={() => setOpen(null)}>
        {open && (
          <dl className="facts">
            <div><dt>{t('Result')}</dt><dd>{resultName(open.result).label}</dd></div>
            <div><dt>{t('To')}</dt><dd>{kinds[open.kind] ?? open.kind}</dd></div>
            <div><dt>{t('Sign-in method')}</dt><dd>{methodName(open.method)}</dd></div>
            <div><dt>{t('Address')}</dt><dd>{open.address ? <Mono>{open.address}</Mono> : '—'}</dd></div>
            <div><dt>{t('Browser')}</dt><dd className="pre-wrap">{open.user_agent || '—'}</dd></div>
            {open.detail && <><div><dt>{t('Detail')}</dt><dd>{open.detail}</dd></div></>}
          </dl>
        )}
      </Drawer>
    </div>
  )
}
