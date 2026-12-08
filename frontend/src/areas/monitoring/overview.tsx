// Overview: the console's first page, across the three products. For whoever sets Beacon up, its first
// steps until they are done (FirstSteps). How many monitors are up, down, paused or in maintenance, what
// is firing and who has it, the latest changes of state, maintenance in force or planned, and whether
// the way to people is ready; the machines and who is on them now; the vault's health. REST: /monitors
// (counts, maintenance, alerting), /alerts, /monitors/events, /machines, /sessions?state=live,
// /vault/reports.
import { useState } from 'react'
import type { MouseEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { EmptyState, PageHeader, SkeletonRows, StatCard, toast } from '../../ui'
import { alertTitle } from './alerts'
import type { Alert } from './alerts'
import { describe } from './maintenance'
import { EventList } from './monitors'
import { severityTone, severityWords } from './shared'
import type { MonitorEvent, MonitorList } from './shared'

// readinessWords are the reasons Beacon gives when alerts may not reach people (bridge.Ready), so that
// they are shown in the person's language.
const readinessWords = [
  msg('no Watchdog from the rule engine since start'),
  msg('the Watchdog from the rule engine stopped'),
  msg('the Feishu long connection is down'),
  msg('a Feishu API call failed in the last 10 minutes'),
  msg('the Feishu API budget for this month is used up'),
  msg('the notification webhook has a failed delivery waiting to retry'),
  msg('Slack has a failed delivery waiting to retry'),
]

export function OverviewPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const reads = useCan('status:read|config:write')
  const canAdd = useCan('config:write')
  const list = useResource<MonitorList>(reads ? '/monitors' : null, { interval: 15_000 })
  const alertsRead = useCan('status:read')
  const alerts = useResource<{ alerts: Alert[]; counts: Record<string, number> }>(alertsRead ? '/alerts' : null, { interval: 15_000 })
  const events = useResource<{ events: MonitorEvent[] }>(reads ? '/monitors/events' : null, { interval: 30_000, query: { limit: 15 } })
  const machinesRead = useCan('status:read|machines:ssh')
  const machines = useResource<{ machines: OverviewMachine[] }>(machinesRead ? '/machines' : null, { interval: 30_000 })
  const live = useResource<{ sessions: OverviewSession[] }>(machinesRead ? '/sessions' : null, { interval: 15_000, query: { state: 'live', limit: 6 } })
  const vaultOn = me.features.vault && me.kind === 'person'
  const report = useResource<OverviewReport>(vaultOn ? '/vault/reports' : null, { interval: 300_000 })

  if (!reads) {
    return (
      <div className="page-stack">
        <PageHeader title={t('Overview')} />
        <EmptyState icon="layout-dashboard" title={t('Welcome, {name}', { name: me.display_name || me.name })}>
          {t('Your role does not include reading the monitors. The menu shows what you can use.')}
        </EmptyState>
      </div>
    )
  }

  const c = list.data?.counts ?? {}
  const down = (c.down ?? 0) + (c.degraded ?? 0)
  const names = new Map((list.data?.monitors ?? []).map(m => [m.id, m.name]))
  const firing = alerts.data?.alerts ?? []
  const alerting = list.data?.alerting
  const go = (path: string) => (e: MouseEvent) => { e.preventDefault(); navigate(href(path)) }
  const now = Date.now()
  const maintenance = list.data?.maintenance ?? []

  return (
    <div className="page-stack mon-overview">
      <PageHeader title={t('Overview')} />
      {alerting && !alerting.ready && (
        <p className="callout callout-warning" role="status">
          <Icon name="triangle-alert" size="xs" /> {t('Alerts may not reach people: {why}', { why: (alerting.not_ready ?? []).map(w => (readinessWords.includes(w) ? t(w) : w)).join('; ') })}
        </p>
      )}
      {list.data && machines.data && <FirstSteps monitors={list.data.total} machines={machines.data.machines.length} />}
      {list.loading ? <SkeletonRows rows={2} /> : list.data?.total === 0 ? (
        <EmptyState icon="activity" title={t('No monitors yet')} action={canAdd && (
          <button type="button" className="button primary" onClick={() => navigate(href('/monitors/new'))}>
            <Icon name="plus" size="xs" />
            <span>{t('Add monitor')}</span>
          </button>
        )}>
          {t('A monitor checks a website, a port, a name or a job from every probe location, and alerts when they agree it is down.')}
        </EmptyState>
      ) : (
        <div className="stat-row">
          <StatCard label={t('Up')} value={c.up ?? 0} tone="success" />
          <StatCard label={t('Down')} value={down} tone={down ? 'danger' : undefined} />
          <StatCard label={t('Pending')} value={c.pending ?? 0} tone={c.pending ? 'warning' : undefined} />
          <StatCard label={t('Maintenance')} value={c.maintenance ?? 0} />
          <StatCard label={t('Paused')} value={c.paused ?? 0} />
          <StatCard label={t('Unacknowledged')} value={alerts.data?.counts.unacknowledged ?? 0} tone={alerts.data?.counts.unacknowledged ? 'danger' : undefined} />
        </div>
      )}
      <div className="mon-two">
        <section className="mon-card">
          <div className="mon-card-head">
            <h2 className="mon-section-title">{t('Firing')}</h2>
            <a href={href('/alerts')} onClick={go('/alerts')}>{t('All alerts')}</a>
          </div>
          {firing.length === 0
            ? <p className="muted-text"><Icon name="check-circle" size="xs" /> {t('Nothing is firing.')}</p>
            : (
              <ul className="mon-plain mon-firing">
                {firing.slice(0, 8).map(a => (
                  <li key={a.id}>
                    <span className="mon-pill" data-tone={severityTone(a.severity)}>{t(severityWords[a.severity] ?? a.severity)}</span>
                    <a href={href('/alerts/' + encodeURIComponent(a.id))} onClick={go('/alerts/' + encodeURIComponent(a.id))}>{alertTitle(t, a)}</a>
                    <small className="muted-text">
                      {format.relative(a.starts_at)}{a.ack ? ' · ' + t('Acknowledged by {who}', { who: a.ack.by }) : ''}
                    </small>
                  </li>
                ))}
              </ul>
            )}
        </section>
        <section className="mon-card">
          <div className="mon-card-head">
            <h2 className="mon-section-title">{t('Maintenance')}</h2>
            <a href={href('/maintenance')} onClick={go('/maintenance')}>{t('All maintenance')}</a>
          </div>
          {maintenance.length === 0
            ? <p className="muted-text">{t('No maintenance in force or planned.')}</p>
            : (
              <ul className="mon-plain">
                {maintenance.slice(0, 6).map(w => (
                  <li key={w.id}>
                    <Icon name="wrench" size="xs" /> <strong>{w.title}</strong>
                    <small className="muted-text">
                      {' '}{w.schedule && w.schedule.strategy !== 'once' ? describe(t, w) : new Date(w.starts_at).getTime() <= now ? t('in progress') : format.dateTime(w.starts_at)} · {w.services.map(s => names.get(s) ?? s).join(', ')}
                    </small>
                  </li>
                ))}
              </ul>
            )}
        </section>
      </div>
      {(machinesRead || vaultOn) && (
        <div className="mon-two">
          {machinesRead && (
            <section className="mon-card">
              <div className="mon-card-head">
                <h2 className="mon-section-title">{t('Machines')}</h2>
                <a href={href('/machines')} onClick={go('/machines')}>{t('All machines')}</a>
              </div>
              <p className="muted-text">
                {t('{count} machines', { count: machines.data?.machines.length ?? 0 })}
                {offline(machines.data?.machines) > 0 && <> · <span className="text-danger">{t('{count} behind NAT not connected', { count: offline(machines.data?.machines) })}</span></>}
              </p>
              {(live.data?.sessions ?? []).length === 0
                ? <p className="muted-text">{t('Nobody is on a machine now.')}</p>
                : (
                  <ul className="mon-plain">
                    {(live.data?.sessions ?? []).map(x => (
                      <li key={x.id}>
                        <span className="mon-pill" data-tone="success">{t('Live')}</span>
                        <a href={href('/sessions/' + encodeURIComponent(x.id) + '/live')} onClick={go('/sessions/' + encodeURIComponent(x.id) + '/live')}>
                          {(x.agent || x.principal) + ' → ' + x.machine}
                        </a>
                        <small className="muted-text">{format.relative(x.started)}</small>
                      </li>
                    ))}
                  </ul>
                )}
            </section>
          )}
          {vaultOn && (
            <section className="mon-card">
              <div className="mon-card-head">
                <h2 className="mon-section-title">{t('Vault')}</h2>
                <a href={href('/vault/reports')} onClick={go('/vault/reports')}>{t('Reports')}</a>
              </div>
              {report.data ? (
                <div className="stat-row">
                  <StatCard label={t('Passwords checked')} value={report.data.checked} />
                  <StatCard label={t('Weak')} value={report.data.weak.length} tone={report.data.weak.length ? 'danger' : 'success'} />
                  <StatCard label={t('Reused')} value={report.data.reused.reduce((n, g) => n + g.count, 0)} tone={report.data.reused.length ? 'warning' : 'success'} />
                </div>
              ) : <p className="muted-text">{report.error ? t('The vault\'s health is not available.') : t('Loading…')}</p>}
            </section>
          )}
        </div>
      )}
      <section className="mon-card">
        <div className="mon-card-head">
          <h2 className="mon-section-title">{t('Latest changes')}</h2>
          <a href={href('/monitors')} onClick={go('/monitors')}>{t('All monitors')}</a>
        </div>
        <EventList events={events.data?.events} names={names} format={format} />
      </section>
    </div>
  )
}

// firstSteps are what a new install needs to be of use, in the order they come: a place to check from
// (Beacon's own location counts), something to check, someone to tell, something for the public to see,
// a machine to reach, a secret to keep and an agent to work through it.
const firstSteps = [
  { key: 'location', title: msg('Check from a probe location'), help: msg('Beacon checks from itself; add a location where your users are.'), path: '/locations' },
  { key: 'monitor', title: msg('Add a monitor'), help: msg('A website, a port, a database or a job that reports in.'), path: '/monitors/new' },
  { key: 'channel', title: msg('Add a notification channel'), help: msg('Slack, Telegram, email or a webhook, so that alerts reach people.'), path: '/notifications' },
  { key: 'status', title: msg('Make a status page'), help: msg('What the public sees of your services.'), path: '/status-pages' },
  { key: 'machine', title: msg('Add a machine'), help: msg('People and agents reach it through Beacon, every session recorded.'), path: '/machines' },
  { key: 'vault', title: msg('Keep a secret in the vault'), help: msg('Passwords and keys that agents use without seeing them.'), path: '/vault' },
  { key: 'agent', title: msg('Connect an agent over MCP'), help: msg('Claude Code, Codex or another client signs in as an agent of yours.'), path: '/mcp' },
] as const

// FirstSteps is a new install's list of first steps for whoever sets Beacon up (an owner), each ticked
// from what Beacon holds rather than from clicks, and each a link to where it is done. It is gone once
// every step is done, and for good once the person hides it (PUT /me/preferences, in every browser).
function FirstSteps({ monitors, machines }: { monitors: number; machines: number }) {
  const { t } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write')
  const configures = useCan('config:write')
  const owner = admin && configures && me.kind === 'person'
  const [hidden, setHidden] = useState(!!me.getting_started_hidden)
  const show = owner && !hidden
  const locations = useResource<{ locations?: unknown[] }>(show ? '/config/locations' : null)
  const channels = useResource<{ channels?: unknown[] }>(show ? '/notification-channels' : null)
  const pages = useResource<{ status_pages?: unknown[] }>(show ? '/config/status_pages' : null)
  const items = useResource<{ items?: unknown[] }>(show && me.features.vault ? '/vault/items' : null)
  const agents = useResource<{ agents?: unknown[] }>(show ? '/agents' : null)
  if (!show || [locations, channels, pages, agents].some(r => !r.data) || (me.features.vault && !items.data && !items.error)) return null
  const done: Record<string, boolean> = {
    location: (locations.data?.locations?.length ?? 0) > 0, monitor: monitors > 0, channel: (channels.data?.channels?.length ?? 0) > 0,
    status: (pages.data?.status_pages?.length ?? 0) > 0, machine: machines > 0, vault: (items.data?.items?.length ?? 0) > 0,
    agent: (agents.data?.agents?.length ?? 0) > 0,
  }
  const steps = firstSteps.filter(s => s.key !== 'vault' || me.features.vault)
  const count = steps.filter(s => done[s.key]).length
  if (count === steps.length) return null
  async function hide() {
    try {
      await api.put('/me/preferences', { getting_started_hidden: true })
      setHidden(true)
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  return (
    <section className="mon-card" aria-labelledby="first-steps">
      <div className="mon-card-head">
        <span className="mon-steps-head">
          <h2 className="mon-section-title" id="first-steps">{t('Getting started')}</h2>
          <small className="muted-text">{t('{done} of {count} done', { done: count, count: steps.length })}</small>
        </span>
        <button type="button" className="link-button" onClick={() => void hide()}>{t('Hide')}</button>
      </div>
      <ol className="mon-steps">
        {steps.map(s => (
          <li key={s.key} data-done={done[s.key] || undefined}>
            <a href={href(s.path)} onClick={e => { e.preventDefault(); navigate(href(s.path)) }}>
              {done[s.key] ? <Icon name="check-circle" size="sm" /> : <span className="mon-step-mark" aria-hidden="true" />}
              <span className="mon-step-text">
                <strong>{t(s.title)}</strong>
                <small>{done[s.key] ? t('Done') : t(s.help)}</small>
              </span>
            </a>
          </li>
        ))}
      </ol>
    </section>
  )
}

type OverviewMachine = { name: string; connector?: boolean; connected?: boolean }
// agent is whose the session is, as the sessions' pages name them (olivia, olivia / claude, a token's
// name); principal the credential's key (user:olivia), which people do not read.
type OverviewSession = { id: string; agent: string; principal?: string; machine: string; started: string }
type OverviewReport = { checked: number; weak: unknown[]; reused: { count: number }[] }

// offline counts the machines behind NAT whose connector is not connected now.
function offline(machines: OverviewMachine[] | undefined): number {
  return (machines ?? []).filter(m => m.connector && !m.connected).length
}
