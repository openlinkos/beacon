// Silences: what keeps alerts from notifying people for a while, as the router holds them: what each
// covers, why, by whom, until when and its state, the active ones first. A table page; a silence is made
// from an alert's page, and ended here or there. REST: GET /silences, DELETE /silences/{id}.
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useCan } from '../../lib/session'
import { DataTable, EmptyState, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'

export type Silence = { id: string; matchers: { name: string; value: string }[]; startsAt: string; endsAt: string; createdBy: string; comment: string; status: { state: string } }

export function SilencesPage() {
  const { t, format } = useI18n()
  const canWrite = useCan('alerts:write')
  const list = useResource<{ silences: Silence[] }>('/silences', { interval: 30_000 })
  const [confirm, confirmDialog] = useConfirm()
  const columns: Column<Silence>[] = [
    { key: 'matchers', header: t('Covers'), primary: true, value: s => s.matchers.map(m => m.name + '=' + m.value).join(' '), render: s => <span className="tag-list">{s.matchers.map(m => <Tag key={m.name} name={m.name} value={m.value} />)}</span> },
    { key: 'comment', header: t('Why') },
    { key: 'createdBy', header: t('By') },
    { key: 'endsAt', header: t('Until'), value: s => s.endsAt, render: s => <time dateTime={s.endsAt} title={format.dateTime(s.endsAt)}>{format.relative(s.endsAt)}</time> },
    {
      key: 'state', header: t('State'), value: s => (s.status.state === 'expired' ? 1 : 0),
      render: s => s.status.state === 'expired' ? <Tag name={t('Expired')} /> : s.status.state === 'pending' ? <Tag name={t('Pending')} color="var(--warning)" /> : <Tag name={t('Active')} color="var(--info)" />,
    },
  ]
  if (canWrite) {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '120px',
      render: s => s.status.state === 'expired' ? null : (
        <button type="button" className="button btn-sm" onClick={() => confirm({
          title: t('End this silence now?'),
          consequence: t('The alerts it covers notify people again.'),
          confirmLabel: t('End silence'),
          run: async () => {
            await api.del('/silences/' + encodeURIComponent(s.id))
            toast(t('Silence ended'))
            await list.reload()
          },
        })}>{t('End')}</button>
      ),
    })
  }
  return (
    <div className="page-stack">
      <PageHeader title={t('Silences')} subtitle={t('Alerts kept quiet for a while: what, why, by whom and until when.')} />
      <DataTable
        label={t('Silences')}
        rows={list.data?.silences}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={s => s.id}
        defaultSort={{ key: 'state', dir: 'asc' }}
        empty={<EmptyState icon="timer" title={t('No silences')}>{t('Silence a firing alert from its page while someone works on it.')}</EmptyState>}
      />
      {confirmDialog}
    </div>
  )
}
