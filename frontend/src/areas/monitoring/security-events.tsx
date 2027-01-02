// Security events: what the machines' collectors report (logins, processes that start, listening ports, changes to
// watched files), in one list (GET /security-events), newest first and a page at a time, as a host-security console
// lists them: when, on which machine, what kind, what happened, and the alert it joined. The numbers over the list
// count each kind and narrow the list to it; machine, alert, time and text narrow it further, all in the address. A
// row unfolds to every field of its event. A machine's own page shows the same list narrowed to it
// (SecurityEventTable).
//
// Everything in an event but its machine and its times is text from the machine: it is shown as text, never as
// markup and never as the target of a link.
//
// The detections' exceptions are settings of this function, not of the system: a dialog of this page
// (security-exceptions.tsx), and from an unfolded event the one source, process or port it names.
import type { ReactNode } from 'react'
import { Icon } from '../../icons'
import { errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import type { I18n } from '../../lib/i18n'
import { href, Link, useQueryParam } from '../../lib/router'
import { useCan } from '../../lib/session'
import {
  Choose, ClearFilters, Counts, DataTable, Moment, NoRecords, PAGE, PageHeader, Pager, SearchRecords, setFilter, TimeRange, useAsked, useFilters, useOpen, usePaged, useTimeRange,
} from '../../ui'
import type { Column, Count } from '../../ui'
import { happened } from './security-event'
import type { SecurityEvent } from './security-event'
import { AddException, ExceptionsDialog, useExceptions } from './security-exceptions'
import type { Exceptions } from './security-exceptions'
import '../../security-events.css'

type Left = { machine: string; why?: string; count: number }
type EventPage = { events: SecurityEvent[]; total: number; dropped?: Left[] | null; duplicates?: Left[] | null }

const kinds = ['login', 'process', 'port', 'file']
const kindIcons: Record<string, string> = { login: 'log-in', process: 'terminal', port: 'network', file: 'file-text' }

export const detections = ['UnexpectedLogin', 'LoginBruteForce', 'SuspiciousProcess', 'ListeningPortOpened', 'WatchedFileChanged']

export function kindText(t: I18n['t'], kind: string): string {
  return ({ login: t('Machine login'), process: t('Process start'), port: t('Listening port'), file: t('File change') } as Record<string, string>)[kind] ?? kind
}

export function detectionText(t: I18n['t'], name: string): string {
  return ({
    UnexpectedLogin: t('Unexpected login'), LoginBruteForce: t('Brute force'), SuspiciousProcess: t('Abnormal process behaviour'),
    ListeningPortOpened: t('Listening port change'), WatchedFileChanged: t('File integrity monitoring'),
  } as Record<string, string>)[name] ?? name
}

// more is what follows an event's line, in the machine's own words: how a login was made, a process's command line.
function more(e: SecurityEvent): string {
  if (e.kind === 'login') return e.method ?? ''
  if (e.kind === 'process') return e.cmdline && e.cmdline !== e.exe ? e.cmdline : ''
  return ''
}

const severityTone: Record<string, string> = { critical: 'danger', warning: 'warning', info: 'info' }

// AlertOf is the alert an event joined: a link to it while it fires, its name after that.
function AlertOf({ alert }: { alert: NonNullable<SecurityEvent['alert']> }) {
  const { t } = useI18n()
  const said = <span className={'pill-status ' + (severityTone[alert.severity ?? ''] ?? '')}>{detectionText(t, alert.name)}</span>
  return alert.id ? <Link href={href('/alerts/' + encodeURIComponent(alert.id))} className="event-alert">{said}</Link> : said
}

// EventsOf is, among an alert's facts, the way to the events that raised it: this list narrowed to its machine and
// its detection.
export function EventsOf({ alert, machine }: { alert?: string; machine?: string }) {
  const { t } = useI18n()
  const may = useCan('sessions:read|machines:ssh')
  if (!may || !alert || !machine || !detections.includes(alert)) return null
  return <div><dt>{t('Security events')}</dt><dd><Link href={href('/security-events') + '?machine=' + encodeURIComponent(machine) + '&alert=' + alert}>{t('View')}</Link></dd></div>
}

const eventFilters = ['range', 'from', 'to', 'machine', 'kind', 'alert']

export function SecurityEventsPage() {
  const { t } = useI18n()
  const exceptions = useExceptions()
  const [open, toggle, close] = useOpen()
  return (
    <div className="page-stack">
      <PageHeader title={t('Security events')} actions={exceptions.may && (
        <button type="button" className="button" aria-expanded={!!open} disabled={!exceptions.ready} onClick={() => toggle()}><Icon name="sliders" size="xs" /><span>{t('Edit exceptions')}</span></button>
      )} />
      <SecurityEventTable exceptions={exceptions} />
      {open && exceptions.ready && <ExceptionsDialog exceptions={exceptions} onClose={close} />}
    </div>
  )
}

// SecurityEventTable is the list of events: every machine's, or one's (of) on its page.
export function SecurityEventTable({ machine: of, exceptions: given }: { machine?: string; exceptions?: Exceptions }) {
  const { t, format } = useI18n()
  const own = useExceptions(!given)
  const exceptions = given ?? own
  const asked = useAsked('q', 'machine', 'kind', 'alert')
  const kind = kinds.includes(asked.kind) ? asked.kind : '' // another list's kind, on a machine's page, is not one of these
  const alert = detections.includes(asked.alert) ? asked.alert : ''
  const span = useTimeRange()
  const query = { q: asked.q, machine: of ?? asked.machine, alert, ...span }
  const open = useQueryParam('event')
  const list = usePaged<EventPage>('/security-events', { ...query, kind })
  const lists = useCan('status:read|machines:ssh|machines:write')
  const machines = useResource<{ machines: { name: string }[] }>(of || !lists ? null : '/machines')
  const { count, narrowed, clear } = useFilters(of ? eventFilters.filter(f => f !== 'machine') : eventFilters)
  const counts = kinds.map(k => useResource<EventPage>('/security-events', { interval: 15_000, query: { ...query, kind: k, limit: 1 } }))
  const items: Count[] = kinds.map((k, i) => ({ key: k, label: kindText(t, k), icon: kindIcons[k], count: counts[i].data?.total }))
  const left = (rows?: Left[] | null) => (rows ?? []).reduce((n, x) => n + x.count, 0)
  const dropped = left(list.data?.dropped)
  const twice = left(list.data?.duplicates)
  const columns: Column<SecurityEvent>[] = [
    { key: 'time', header: t('Time'), width: '132px', render: e => <Moment at={e.time} /> },
    ...(of ? [] : [{
      key: 'machine', header: t('Machine'), width: '15%',
      render: e => <Link href={href('/machines/' + encodeURIComponent(e.machine))} className="cell-clip" title={e.machine}>{e.machine}</Link>,
    } as Column<SecurityEvent>]),
    { key: 'kind', header: t('Kind'), width: '104px', render: e => <span className="nowrap">{kindText(t, e.kind)}</span> },
    {
      key: 'event', header: t('Event'), primary: true, className: 'record-cell',
      render: e => <span className="record-text event-text" title={[happened(t, e), more(e)].filter(Boolean).join('\n')}><span>{happened(t, e)}</span>{more(e) && <code>{more(e)}</code>}</span>,
    },
    { key: 'alert', header: t('Alert'), width: '168px', keep: true, render: e => e.alert ? <AlertOf alert={e.alert} /> : null },
  ]
  return (
    <>
      <Counts label={t('Kind')} value={kind} onChange={k => setFilter({ kind: k || null })} items={items} />
      {(dropped > 0 || twice > 0) && (
        <p className="event-left">
          {[dropped > 0 && t('{count} events over the limit not kept', { count: format.number(dropped) }), twice > 0 && t('{count} events sent twice', { count: format.number(twice) })].filter(Boolean).join(' · ')}
        </p>
      )}
      <DataTable label={t('Security events')} rows={list.data?.events} loading={list.loading} error={list.error && errorText(list.error)} columns={columns.map(c => ({ ...c, sortable: false }))}
        rowKey={e => String(e.seq)} pageSize={0} search={<SearchRecords label={t('Search events')} />} filterRow={count}
        filters={<>
          <TimeRange />
          {!of && <Choose label={t('Machine')} value={asked.machine} choices={[{ options: (machines.data?.machines ?? []).map((m): [string, string] => [m.name, m.name]).sort((a, b) => a[1].localeCompare(b[1])) }]} onChange={v => setFilter({ machine: v })} />}
          <Choose label={t('Alert')} value={alert} choices={[{ options: detections.map(d => [d, detectionText(t, d)]) }]} onChange={v => setFilter({ alert: v })} />
          <ClearFilters count={count} onClear={clear} />
        </>}
        expand={e => <EventDetail e={e} exceptions={exceptions} />} unfolded={open || undefined}
        footer={(list.total > PAGE || list.page > 1) && <Pager page={list.page} total={list.total} />}
        empty={<NoRecords icon="shield" what={t('No events in this time')} narrowed={narrowed} onClear={clear} />} />
    </>
  )
}

// EventDetail is every field of an event, each as the machine said it and whole, and what takes the event out of
// its detection.
function EventDetail({ e, exceptions }: { e: SecurityEvent; exceptions: Exceptions }) {
  const { t, language } = useI18n()
  const exact = new Intl.DateTimeFormat(language === 'zh' ? 'zh-CN' : 'en-GB', { dateStyle: 'medium', timeStyle: 'medium' }) // to the second
  const words = (map: Record<string, string>, v?: string) => (v ? map[v] ?? v : undefined)
  const fields = ([
    [t('Time'), exact.format(new Date(e.time))],
    e.received && [t('Received'), exact.format(new Date(e.received))],
    [t('Machine'), e.machine],
    [t('Kind'), kindText(t, e.kind)],
    e.kind === 'login' && [t('Result'), words({ accepted: t('Accepted'), failed: t('Failed') }, e.result)],
    [t('Account'), e.user],
    [t('Source'), e.source],
    [t('Authentication'), e.method],
    [t('Service'), e.service],
    [t('Executable'), e.exe],
    e.deleted_exe && [t('Executable'), t('Deleted from the disk')],
    [t('Process name'), e.comm],
    [t('Command line'), e.cmdline],
    [t('Parent process'), e.parent],
    ['PID', e.pid ? String(e.pid) : undefined],
    ['PPID', e.ppid ? String(e.ppid) : undefined],
    e.kind === 'port' && [t('Change'), e.initial ? t('Listening when the collector started') : words({ opened: t('Port opened'), closed: t('Port closed') }, e.change)],
    e.kind === 'file' && [t('Change'), words({ created: t('Creation'), modified: t('Modification'), deleted: t('Deletion') }, e.change)],
    [t('Protocol'), e.protocol],
    [t('Address'), e.address],
    [t('Port'), e.port ? String(e.port) : undefined],
    [t('Process'), e.process],
    [t('Path'), e.path],
    ['SHA-256', e.sha256],
    [t('Permissions'), e.mode],
    [t('File owner'), e.owner],
    [t('Alert'), e.alert && [detectionText(t, e.alert.name), words({ critical: t('Critical'), warning: t('Warning'), info: t('Info') }, e.alert.severity)].filter(Boolean).join(' · ')],
    [t('Event ID'), e.id],
  ] as ([string, ReactNode] | false | '' | undefined)[]).filter((x): x is [string, string] => !!x && !!x[1])
  return (
    <>
      <dl className="event-fields">
        {fields.map(([k, v], i) => <div key={i}><dt>{k}</dt><dd>{v}</dd></div>)}
      </dl>
      <AddException e={e} exceptions={exceptions} />
    </>
  )
}
