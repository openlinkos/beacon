// The vault's health reports, as Bitwarden's: how many each found in one strip, and the list of the one chosen
// under it (?report=weak). A row opens its item over the list (/vault/reports/{id}), to change it there.
// What an owner switched off says so; the exposed-password check runs when asked, since it asks Have I Been Pwned.
import { useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useMe } from '../../lib/session'
import { DataTable, EmptyState, PageHeader, toast } from '../../ui'
import type { Column } from '../../ui'
import { ItemDialog } from './item'
import { TypeMark, placeOf } from './shared'
import type { Collection, Folder, ItemType } from './shared'

type ReportItem = { id: string; name: string; type: string; username?: string; owner?: string; collection_ids?: string[]; score?: number; uris?: string[]; changed_at?: string; days?: number; count?: number; domain?: string; documentation?: string }
type Report = {
  checked: number; weak: ReportItem[]; reused: { count: number; items: ReportItem[] }[]; unsecured: ReportItem[]; old: ReportItem[]
  old_days: number; exposed_enabled: boolean; exposed?: ReportItem[]
  two_factor_enabled: boolean; inactive_two_factor?: ReportItem[]; two_factor_unavailable?: boolean
}

type Kind = 'exposed' | 'reused' | 'weak' | 'old' | 'unsecured' | 'two_factor' | 'breach'

// The reports in the order they stand, with the icon of each where there is no list to show.
const reports: { kind: Kind; label: string; icon: string }[] = [
  { kind: 'weak', label: msg('Weak passwords'), icon: 'lock' },
  { kind: 'reused', label: msg('Reused passwords'), icon: 'copy' },
  { kind: 'exposed', label: msg('Exposed passwords'), icon: 'eye' },
  { kind: 'old', label: msg('Old passwords'), icon: 'calendar-clock' },
  { kind: 'unsecured', label: msg('Unsecured websites'), icon: 'globe' },
  { kind: 'two_factor', label: msg('Inactive two-step login'), icon: 'timer' },
  { kind: 'breach', label: msg('Data breach'), icon: 'database' },
]

// Row is an item of a report with what the report says of it.
type Row = ReportItem & { key: string; what: ReactNode; order: string | number }

export function ReportsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const status = useResource<{ breach_check?: boolean }>('/vault')
  const [oldDays, setOldDays] = useState(365)
  const [exposed, setExposed] = useState(false)
  const report = useResource<Report>('/vault/reports', { query: { old_days: oldDays, exposed: exposed || undefined } })
  const collections = useResource<{ collections: Collection[] }>('/vault/collections')
  const folders = useResource<{ folders: Folder[] }>(selected ? '/vault/folders' : null)
  const own = useResource<{ collections: Collection[] }>(selected ? '/vault/collections' : null)
  const asked = useQueryParam('report') as Kind
  // while the days or the exposed check are read again, what was found stays
  const [last, setLast] = useState<Report>()
  const r = report.data ?? last
  if (report.data && report.data !== last) setLast(report.data)

  const found: Record<Kind, number | undefined> = {
    weak: r?.weak.length, reused: r?.reused.reduce((n, g) => n + g.items.length, 0), unsecured: r?.unsecured.length, old: r?.old.length,
    exposed: r?.exposed?.length, two_factor: r?.two_factor_unavailable ? undefined : r?.inactive_two_factor?.length, breach: undefined,
  }
  const off = { exposed: r && !r.exposed_enabled, two_factor: r && !r.two_factor_enabled, breach: status.data && !status.data.breach_check } as Partial<Record<Kind, boolean>>
  const kind: Kind = reports.some(x => x.kind === asked) ? asked : reports.find(x => found[x.kind])?.kind ?? 'weak'
  const chosen = reports.find(x => x.kind === kind)!

  const rowsOf = (list: ReportItem[] | undefined, what: (i: ReportItem) => [ReactNode, string | number]): Row[] | undefined =>
    list?.map((i, n) => { const [words, order] = what(i); return { ...i, key: i.id + ':' + n, what: words, order } })
  const rows: Partial<Record<Kind, Row[] | undefined>> = {
    weak: rowsOf(r?.weak, i => [<span className={'pill-status ' + ((i.score ?? 0) <= 1 ? 'danger' : 'warning')}>{(i.score ?? 0) <= 1 ? t('Very weak') : t('Weak')}</span>, i.score ?? 0]),
    reused: r?.reused.flatMap((g, n) => rowsOf(g.items, () => [<span className="pill-status warning">{t('Password {n}, used {count} times', { n: n + 1, count: g.count })}</span>, n])!),
    unsecured: rowsOf(r?.unsecured, i => [(i.uris ?? []).join(', '), (i.uris ?? []).join(', ')]),
    old: rowsOf(r?.old, i => [t('Changed {when}', { when: format.date(i.changed_at) }), i.changed_at ?? '']),
    exposed: rowsOf(r?.exposed, i => [<span className="pill-status danger">{i.count === 1 ? t('seen once') : t('seen {count} times', { count: format.number(i.count ?? 0) })}</span>, i.count ?? 0]),
    two_factor: rowsOf(r?.inactive_two_factor, i => [i.documentation ? <a href={i.documentation} target="_blank" rel="noopener noreferrer">{t('How to turn it on')}</a> : i.domain, i.domain ?? '']),
  }
  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('Name'), primary: true, value: i => i.name + ' ' + (i.username ?? ''),
      render: i => (
        <span className="vault-name">
          <TypeMark type={i.type as ItemType} />
          <span className="vault-name-text"><span className="vault-name-line"><strong>{i.name}</strong></span>{i.username && <small>{i.username}</small>}</span>
        </span>
      ),
    },
    { key: 'where', header: t('Collection'), phone: false, value: i => placeOf(t, i, collections.data?.collections ?? []) },
    { key: 'what', header: t('Finding'), keep: true, value: i => i.order, render: i => i.what },
  ]

  const settings = me.role === 'owner' && me.features.settings && <Link className="button" href={href('/vault/settings')}>{t('Vault settings')}</Link>
  // a report that is off or was not asked for has no list yet, and says so where the list would stand
  const without = off[kind] ? <EmptyState icon={chosen.icon} title={t('This report is off')} action={settings} />
    : kind === 'exposed' && r && !r.exposed ? <EmptyState icon="eye" title={t('Not checked yet')} action={<button type="button" className="button primary" disabled={report.loading} onClick={() => setExposed(true)}>{t('Check now')}</button>} />
      : undefined
  const list = without ? [] : rows[kind]
  const body = kind === 'breach' && !without ? <Breaches onOpen={open} />
    : kind === 'two_factor' && !without && r?.two_factor_unavailable ? <p className="operation-error">{t('2fa.directory could not be read just now. Try again later.')}</p>
      : (
        <DataTable key={kind} label={t(chosen.label)} rows={list} loading={report.loading && !r} columns={columns} rowKey={i => i.key} search={(list?.length ?? 0) > 12}
          onRowClick={i => open(i.id)} empty={without ?? <EmptyState icon="check-circle" title={t('None found')} />}
          actions={kind === 'old' && (
            <select value={oldDays} onChange={e => setOldDays(Number(e.target.value))} aria-label={t('Not changed for')}>
              {[90, 180, 365, 730].map(d => <option key={d} value={d}>{t('Not changed for {count} days', { count: d })}</option>)}
            </select>
          )} />
      )

  function open(id: string) {
    navigate(href('/vault/reports/' + encodeURIComponent(id)) + location.search)
  }
  return (
    <div className="page-stack">
      <PageHeader title={t('Reports')} meta={r && (r.checked === 1 ? t('1 password checked') : t('{count} passwords checked', { count: r.checked }))} />
      {report.error && <p className="operation-error">{errorText(report.error)}</p>}
      <div className="counts vault-reports" role="group" aria-label={t('Reports')}>
        {reports.map(x => {
          const n = found[x.kind]
          return (
            <button key={x.kind} type="button" className="count" aria-pressed={x.kind === kind} data-tone={x.kind === 'exposed' ? 'danger' : 'warning'} data-zero={n ? undefined : 'true'}
              onClick={() => setQuery({ report: x.kind })}>
              <span className="count-icon" />
              <span className="count-text"><strong data-off={off[x.kind] ? 'true' : undefined}>{n ?? (off[x.kind] ? t('Off') : '–')}</strong><span>{t(x.label)}</span></span>
            </button>
          )
        })}
      </div>
      {body}
      {selected && (
        <ItemDialog id={selected} folders={folders.data?.folders ?? []} collections={own.data?.collections ?? []}
          onClose={() => navigate(href('/vault/reports') + location.search)} onChanged={() => void report.reload()} />
      )}
    </div>
  )
}

// Breach is a breach Have I Been Pwned knows an account was in, with the vault's items it touches
// (POST /vault/reports/breaches).
type Breach = { name: string; title: string; domain?: string; breach_date: string; pwn_count: number; data_classes: string[]; verified: boolean; items: ReportItem[] }

// Breaches asks for an account (an email address or a username) and lists the breaches it was in, as Bitwarden's
// data breach report does, once an owner saved a key.
function Breaches({ onOpen }: { onOpen: (id: string) => void }) {
  const { t, format } = useI18n()
  const [account, setAccount] = useState('')
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<{ account: string; breaches: Breach[] } | null>(null)
  async function check(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    try {
      setResult(await api.post<{ account: string; breaches: Breach[] }>('/vault/reports/breaches', { account: account.trim() }))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  const columns: Column<Breach>[] = [
    {
      key: 'title', header: t('Name'), primary: true,
      render: b => <span className="vault-name-text"><span className="vault-name-line"><strong>{b.title}</strong>{!b.verified && <span className="pill-status neutral">{t('unverified')}</span>}</span>{b.domain && <small>{b.domain}</small>}</span>,
    },
    { key: 'breach_date', header: t('Date'), render: b => format.date(b.breach_date) },
    { key: 'pwn_count', header: t('Accounts'), align: 'end', phone: false, render: b => format.number(b.pwn_count) },
  ]
  return (
    <>
      <form className="vault-ask plain" data-free="" onSubmit={e => void check(e)}>
        <input type="text" value={account} placeholder="name@example.com" aria-label={t('Account')} autoComplete="off" spellCheck={false} onChange={e => setAccount(e.target.value)} />
        <button type="submit" className="button primary" disabled={busy || !account.trim()}>{t('Check')}</button>
      </form>
      {result && (
        <DataTable label={t('Data breach')} rows={result.breaches} columns={columns} rowKey={b => b.name} search={false} defaultSort={{ key: 'breach_date', dir: 'desc' }}
          empty={<EmptyState icon="check-circle" title={t('{account} is in no known breach', { account: result.account })} />}
          expand={b => (
            <dl className="facts">
              {b.data_classes.length > 0 && <div className="fact-wide"><dt>{t('Exposed data')}</dt><dd>{b.data_classes.join(', ')}</dd></div>}
              {b.items.length > 0 && (
                <div className="fact-wide"><dt>{t('Change the password of')}</dt><dd className="vault-breach-items">
                  {b.items.map(i => <button key={i.id} type="button" className="button btn-sm" onClick={() => onOpen(i.id)}>{i.name}</button>)}
                </dd></div>
              )}
            </dl>
          )} />
      )}
    </>
  )
}
