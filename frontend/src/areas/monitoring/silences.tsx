// The silences in force that no alert in the list is under now, such as one made by labels: what each covers, why,
// by whom and until when; the rest of one unfolds under its row (/alerts/silences/ID unfolds it). A silence is made
// from an alert's page, and ended there or here. Those a planned maintenance keeps its monitors quiet with are that
// maintenance's, on its own page. REST: GET /silences, GET /maintenance, DELETE /silences/{id}.
import { api, refresh, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useCan } from '../../lib/session'
import { DataTable, Tag, Who, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'

export type Silence = { id: string; matchers: { name: string; value: string }[]; startsAt: string; endsAt: string; createdBy: string; comment: string; status: { state: string }; untilResolved?: string } // untilResolved: the alert it ends with, endsAt being the latest it lasts

// useStandingSilences reads the silences in force but for those shown on an alert already; the one a link asks for
// (linked) is among them in any case.
export function useStandingSilences(on: boolean, shown: string[], linked?: string): Silence[] | undefined {
  const list = useResource<{ silences: Silence[] }>(on ? '/silences' : null, { interval: 30_000 })
  const planned = useResource<{ maintenance: { silences?: string[] }[] }>(on ? '/maintenance' : null, { interval: 30_000 })
  if (!list.data || !planned.data) return undefined
  const others = new Set([...shown, ...planned.data.maintenance.flatMap(m => m.silences ?? [])])
  return list.data.silences.filter(s => s.id === linked || (s.status.state !== 'expired' && !others.has(s.id)))
}

function State({ s }: { s: Silence }) {
  const { t } = useI18n()
  if (s.status.state === 'expired') return <span className="pill-status neutral">{t('Ended')}</span>
  return s.status.state === 'pending' ? <span className="pill-status neutral">{t('Pending')}</span> : <span className="pill-status info">{t('Active')}</span>
}

export function Silences({ rows, unfolded }: { rows: Silence[]; unfolded?: string }) {
  const { t, format } = useI18n()
  const canWrite = useCan('alerts:write')
  const [confirm, confirmDialog] = useConfirm()
  const end = (s: Silence) => confirm({
    title: t('End this silence now?'),
    consequence: t('The alerts it covers notify people again.'),
    confirmLabel: t('End silence'),
    run: async () => {
      await api.del('/silences/' + encodeURIComponent(s.id))
      toast(t('Silence ended'))
      await Promise.all([refresh('/silences'), refresh('/alerts')])
    },
  })
  const columns: Column<Silence>[] = [
    {
      key: 'matchers', header: t('Covers'), primary: true, value: s => s.matchers.map(m => m.name + '=' + m.value).join(' '),
      render: s => <span className="tag-list">{s.matchers.map(m => <Tag key={m.name} name={m.name} value={m.value} />)}</span>,
    },
    { key: 'createdBy', header: t('By'), width: '180px', render: s => <Who name={s.createdBy} /> },
    { key: 'state', header: t('State'), width: '110px', keep: true, value: s => s.status.state, render: s => <State s={s} /> },
    { key: 'endsAt', header: t('Until'), width: '170px', value: s => s.endsAt, render: s => (s.untilResolved && s.status.state !== 'expired' ? t('resolved') : <time dateTime={s.endsAt}>{format.dateTime(s.endsAt)}</time>) },
  ]
  return (
    <>
      <h2 className="mon-section-title">{t('Other silences')}</h2>
      <DataTable label={t('Other silences')} search={false} rows={rows} columns={columns} rowKey={s => s.id} unfolded={unfolded} expand={s => (
        <>
          <dl className="facts">
            <div><dt>{t('Why')}</dt><dd className="pre-wrap">{s.comment}</dd></div>
            <div><dt>{t('From')}</dt><dd><time dateTime={s.startsAt}>{format.dateTime(s.startsAt)}</time></dd></div>
          </dl>
          {canWrite && s.status.state !== 'expired' && <div className="button-row"><button type="button" className="button" onClick={() => end(s)}>{t('End silence')}</button></div>}
        </>
      )} />
      {confirmDialog}
    </>
  )
}
