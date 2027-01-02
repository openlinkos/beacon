// Silences: every silence by matchers, with how many firing alerts each covers now, in a state (active, pending,
// ended) as the numbers over the list choose; the rest of one unfolds under its row (/silences/ID unfolds it) with
// the alerts it covers, and it is ended there. A silence is made in a dialog: its matchers, a row each, from when
// until when or until somebody ends it, why, and under them the firing alerts the matchers cover as they are typed
// (POST /silences/preview). An alert's page opens the same dialog filled with the alert's labels. Those a planned
// maintenance keeps its monitors quiet with are that maintenance's, on its own page. REST: GET and POST /silences,
// POST /silences/preview, DELETE /silences/{id}, GET /maintenance.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, refresh, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, Link, navigate, setQuery, useFormLink } from '../../lib/router'
import { useCan } from '../../lib/session'
import { localInput } from '../../lib/zone'
import { Counts, DataTable, Dialog, EmptyState, Field, PageHeader, SkeletonRows, Who, shut, toast, useConfirm, useOpen } from '../../ui'
import type { Column } from '../../ui'
import { complete, matcherOf, matcherText, MatcherRows, MatcherTags } from './matchers'
import type { Matcher, MatcherObject } from './matchers'
import { Check } from './monitor-form'
import { SeverityPill } from './shared'

export type Silence = {
  id: string; matchers: MatcherObject[]; startsAt: string; endsAt: string; createdBy: string; comment: string; status: { state: string }
  untilResolved?: string // the alert it ends with, endsAt being the latest it lasts
  untilEnded?: boolean // it lasts until somebody ends it, and endsAt says nothing
  recordOnly?: boolean // a standalone token's: it mutes nothing
  covers?: number
}

// What a set of matchers covers now.
type Covered = { fingerprint: string; labels: Record<string, string>; summary?: string; starts_at: string; alert?: string; state: string }
type Preview = { total: number; alerts: Covered[] }

type T = ReturnType<typeof useI18n>['t']
type Format = ReturnType<typeof useI18n>['format']

// byHand reports whether a time is the one a silence without an end is kept with (the year 9999).
export const byHand = (at?: string) => !!at && at.startsWith('9999')

// untilText is until when a silence lasts, in words.
export function untilText(t: T, format: Format, s: { untilResolved?: string | boolean; untilEnded?: boolean; endsAt: string }): string {
  return s.untilEnded || byHand(s.endsAt) ? t('Until ended by hand') : s.untilResolved ? t('Until resolved') : format.dateTime(s.endsAt)
}

const states = ['active', 'pending', 'expired']

function State({ s }: { s: Silence }) {
  const { t } = useI18n()
  if (s.status.state === 'expired') return <span className="pill-status neutral">{t('Expired')}</span>
  return s.status.state === 'pending' ? <span className="pill-status neutral">{t('Pending')}</span> : <span className="pill-status info">{t('Active')}</span>
}

const silencePath = (id?: string) => '/silences' + (id ? '/' + encodeURIComponent(id) : '')

export function SilencesPage({ query, selected }: { query: URLSearchParams; selected?: string }) {
  const { t, format } = useI18n()
  const canWrite = useCan('alerts:write')
  const list = useResource<{ silences: Silence[] }>('/silences', { interval: 30_000 })
  const planned = useResource<{ maintenance: { silences?: string[] }[] }>('/maintenance', { interval: 60_000 })
  const [form, toggleForm, closeForm] = useOpen<{ matchers: Matcher[]; comment: string }>()
  const [confirm, confirmDialog] = useConfirm()
  useFormLink('add', () => toggleForm({ matchers: [], comment: '' }), canWrite)
  const state = states.includes(query.get('state') ?? '') ? query.get('state')! : ''
  const others = new Set(planned.data?.maintenance.flatMap(m => m.silences ?? []) ?? [])
  // what mutes now comes first, then what will, then what is over, the latest of each first
  const all = list.data && planned.data
    ? list.data.silences.filter(s => s.id === selected || !others.has(s.id))
      .sort((a, b) => states.indexOf(a.status.state) - states.indexOf(b.status.state) || b.startsAt.localeCompare(a.startsAt))
    : undefined
  const count = (of: string) => all?.filter(s => s.status.state === of).length

  const end = (s: Silence) => confirm({
    title: t('End this silence now?'),
    consequence: s.recordOnly ? t('It mutes nothing: people are notified as they were.') : t('The alerts it covers notify people again.'),
    confirmLabel: t('End silence'),
    run: async () => {
      await api.del('/silences/' + encodeURIComponent(s.id))
      toast(t('Silence ended'))
      await Promise.all([refresh('/silences'), refresh('/alerts')])
    },
  })

  const columns: Column<Silence>[] = [
    {
      key: 'matchers', header: t('Matchers'), primary: true, value: s => s.matchers.map(m => matcherText(matcherOf(m))).join(' ') + ' ' + s.comment,
      render: s => <span className="silence-name"><MatcherTags matchers={s.matchers.map(matcherOf)} /><small>{s.comment}</small></span>,
    },
    { key: 'covers', header: t('Alerts covered'), width: '110px', align: 'end', searchable: false, value: s => s.covers ?? -1, render: s => (s.covers === undefined ? <span className="muted-text">–</span> : format.number(s.covers)) },
    { key: 'createdBy', header: t('By'), width: '170px', render: s => <Who name={s.createdBy} /> },
    { key: 'state', header: t('State'), width: '100px', keep: true, value: s => s.status.state, render: s => <State s={s} /> },
    {
      key: 'endsAt', header: t('Until'), width: '180px', searchable: false, value: s => s.endsAt,
      render: s => (s.status.state === 'expired' || !(s.untilEnded || s.untilResolved || byHand(s.endsAt)) ? <time dateTime={s.endsAt}>{format.dateTime(s.endsAt)}</time> : untilText(t, format, s)),
    },
  ]
  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={!!form} onClick={() => toggleForm({ matchers: [{ name: '', op: '=', value: '' }], comment: '' })}><Icon name="plus" size="xs" /><span>{t('Add silence')}</span></button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Silences')} actions={add} />
      <Counts label={t('State')} value={state} onChange={v => setQuery({ state: v, page: null })} items={[
        { key: 'active', label: t('Active'), icon: 'timer', tone: 'info', count: count('active') },
        { key: 'pending', label: t('Pending'), icon: 'clock', tone: 'neutral', count: count('pending') },
        { key: 'expired', label: t('Expired'), icon: 'check-circle', tone: 'neutral', count: count('expired') },
      ]} />
      <DataTable
        label={t('Silences')}
        rows={all?.filter(s => !state || s.status.state === state)}
        loading={list.loading || planned.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={s => s.id}
        urlState
        searchPlaceholder={t('Search silences')}
        unfolded={selected}
        expand={s => (
          <>
            <dl className="facts">
              <div><dt>{t('Why')}</dt><dd className="pre-wrap">{s.comment}</dd></div>
              <div><dt>{t('From')}</dt><dd><time dateTime={s.startsAt}>{format.dateTime(s.startsAt)}</time></dd></div>
              <div><dt>{t('Until')}</dt><dd>{s.status.state === 'expired' ? <time dateTime={s.endsAt}>{format.dateTime(s.endsAt)}</time> : untilText(t, format, s)}</dd></div>
              {s.recordOnly && <div><dt>{t('Effect')}</dt><dd>{t('People are still notified.')}</dd></div>}
            </dl>
            {canWrite && s.status.state !== 'expired' && <CoveredAlerts matchers={s.matchers.map(matcherOf)} />}
            {canWrite && (
              <div className="button-row">
                {s.status.state !== 'expired' && <button type="button" className="button" onClick={() => end(s)}>{t('End silence')}</button>}
                {s.status.state === 'expired' && <button type="button" className="button" onClick={() => toggleForm({ matchers: s.matchers.map(matcherOf), comment: s.comment })}>{t('Silence again')}</button>}
              </div>
            )}
          </>
        )}
        empty={<EmptyState icon="timer" title={t('No silences')} action={add} />}
      />
      {form && <SilenceDialog key={JSON.stringify(form)} matchers={form.matchers} comment={form.comment} onClose={closeForm} onSaved={s => { closeForm(); navigate(href(silencePath(s.id)), true) }} />}
      {confirmDialog}
    </div>
  )
}

// usePreview asks what the matchers cover now, a moment after they were last changed.
function usePreview(matchers: string[]): { data?: Preview; error?: string; loading: boolean } {
  const key = matchers.join('\n')
  const [found, setFound] = useState<{ key: string; data?: Preview; error?: string }>({ key: '' })
  useEffect(() => {
    if (!key) return
    let gone = false
    const timer = setTimeout(() => {
      api.post<Preview>('/silences/preview', { matchers: key.split('\n') })
        .then(data => { if (!gone) setFound({ key, data }) })
        .catch(err => { if (!gone) setFound({ key, error: errorText(err) }) })
    }, 350)
    return () => { gone = true; clearTimeout(timer) }
  }, [key])
  return found.key === key ? { data: found.data, error: found.error, loading: false } : { loading: key !== '' }
}

// CoveredAlerts are the firing alerts a set of matchers covers now, each to the alert it is in.
function CoveredAlerts({ matchers }: { matchers: Matcher[] }) {
  const { t, format } = useI18n()
  const texts = complete(matchers)
  const { data, error, loading } = usePreview(texts)
  if (texts.length === 0) return <p className="silence-covers muted-text">{t('Add a matcher to see the alerts it covers.')}</p>
  if (error) return <p className="operation-error" role="alert">{error}</p>
  if (loading || !data) return <SkeletonRows rows={2} />
  const name = (a: Covered) => a.summary || a.labels.alertname || a.fingerprint
  const about = (a: Covered) => [a.labels.machine, a.labels.service].filter(Boolean).join(' · ')
  return (
    <div className="silence-covers" role="status">
      <strong>{data.total === 0 ? t('No firing alert matches') : t('{count} firing alerts match', { count: data.total })}</strong>
      {data.alerts.length > 0 && (
        <ul className="mon-members">
          {data.alerts.slice(0, 20).map(a => (
            <li key={a.fingerprint}>
              {a.labels.severity && <SeverityPill severity={a.labels.severity} />}
              <span>
                {a.alert ? <Link href={href('/alerts/' + encodeURIComponent(a.alert))}>{name(a)}</Link> : name(a)}
                <small className="muted-text">{[about(a), format.relative(a.starts_at)].filter(Boolean).join(' · ')}</small>
              </span>
              {a.state === 'suppressed' && <span className="pill-status neutral">{t('Muted already')}</span>}
            </li>
          ))}
        </ul>
      )}
      {data.total > 20 && <small className="muted-text">{t('{count} more', { count: data.total - 20 })}</small>}
    </div>
  )
}

// SilenceDialog makes a silence by matchers: those given fill it, as an alert's labels do.
export function SilenceDialog({ matchers: given, comment: why = '', onClose, onSaved }: { matchers: Matcher[]; comment?: string; onClose: () => void; onSaved: (s: Silence) => void }) {
  const { t } = useI18n()
  const [matchers, setMatchers] = useState<Matcher[]>(given.length ? given : [{ name: '', op: '=', value: '' }])
  const [starts, setStarts] = useState('')
  const [ends, setEnds] = useState(() => localInput(Date.now() + 2 * 3600_000))
  const [open, setOpen] = useState(false) // without an end
  const [comment, setComment] = useState(why)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const texts = complete(matchers)

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const made = await api.post<Silence>('/silences', {
        matchers: texts, comment: comment.trim(),
        starts_at: starts ? new Date(starts).toISOString() : undefined,
        ...(open ? { until_ended: true } : { ends_at: new Date(ends).toISOString() }),
      })
      toast(t('Silence added'))
      await Promise.all([refresh('/silences'), refresh('/alerts')])
      onSaved(made)
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={t('Add silence')} wide onClose={onClose} footer={(
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="silence-new" className="button primary" disabled={busy || texts.length === 0 || !comment.trim() || (!open && !ends)}>{t('Add silence')}</button>
      </>
    )}>
      <form id="silence-new" className="ws-form" onSubmit={e => void save(e)}>
        <Field label={t('Matchers')} htmlFor="silence-matchers">
          <MatcherRows id="silence-matchers" value={matchers} onChange={setMatchers} />
        </Field>
        <div className="form-row">
          <Field label={t('Starts')} htmlFor="silence-starts" help={t('Now when left empty.')}>
            <input id="silence-starts" type="datetime-local" value={starts} onChange={e => setStarts(e.target.value)} />
          </Field>
          {!open && (
            <Field label={t('Ends')} htmlFor="silence-ends">
              <input id="silence-ends" type="datetime-local" required value={ends} onChange={e => setEnds(e.target.value)} />
            </Field>
          )}
        </div>
        <Check label={t('Until ended by hand')} checked={open} onChange={setOpen} />
        <Field label={t('Why')} htmlFor="silence-comment">
          <input id="silence-comment" required maxLength={1000} value={comment} onChange={e => setComment(e.target.value)} />
        </Field>
        <CoveredAlerts matchers={matchers} />
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
    </Dialog>
  )
}

// OldSilenceAddress is where a silence used to be shown, under the alerts: it goes to the silence's own page.
export function OldSilenceAddress({ id }: { id: string }) {
  useEffect(() => { navigate(href(silencePath(id)), true) }, [id])
  return null
}
