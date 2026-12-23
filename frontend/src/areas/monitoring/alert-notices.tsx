// An alert's notification record: every notification channel and recipient told of an incident, what about,
// when, and how it went, or why it did not. REST: /alerts/{id}/notifications.
import { useState } from 'react'
import { errorText, say, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { Card, DataTable, Moment } from '../../ui'
import type { Column } from '../../ui'
import { ChannelMark, providerWords, RowName } from './shared'

export type Notice = {
  id: string
  event: string
  to: 'channel' | 'recipients'
  channel: string
  name?: string
  type?: string
  names?: string[]
  at: string
  result: string
  attempts: number
  tried_at?: string
  next_at?: string
  error?: string
}

const eventWords: Record<string, string> = {
  firing: msg('Firing'), severity_raised: msg('Severity raised'), alert_added: msg('Alert added'), silence_ended: msg('Silence ended'), ack_ended: msg('Acknowledgement ended'), reminder: msg('Reminder'), resolved: msg('Resolved'),
}

const results: Record<string, [string, string]> = {
  waiting: ['neutral', msg('Waiting')],
  retrying: ['warning', msg('Trying again')],
  delivered: ['success', msg('Delivered')],
  given_up: ['danger', msg('Not delivered')],
  withdrawn: ['neutral', msg('Not sent')],
  skipped: ['neutral', msg('Not sent')],
}

// why a channel did not take it (skipped)
const limits: Record<string, string> = { severity: msg('Not one of its severities'), hours: msg('Outside its hours'), open_already: msg('Open there already') }

// what the notification rules' recipients are told by: the mark and the name of each
const ways: Record<string, [string, string]> = {
  app: ['feishu_app', msg('Feishu app')], webhook: ['feishu_bot', msg('Feishu group bot')], 'feishu-buzz': ['feishu_app', msg('Feishu buzz')],
  pushover: ['pushover_rule', msg('Pushover')], bark: ['bark_rule', msg('Bark')], notification_webhook: ['webhook', msg('Webhook')], slack: ['slack', msg('Slack')],
}

// NotifyRecords is the record of one incident of an alert, or of every one kept. With none, an alert that fires says
// that nobody was told, and one that is over nothing: its records are not kept for ever.
export function NotifyRecords({ id, episode, firing }: { id: string; episode?: string; firing?: boolean }) {
  const { t, format } = useI18n()
  const of = id + ' ' + (episode ?? '')
  const [paged, setPaged] = useState<{ of: string; before: string[] }>({ of, before: [] })
  const before = paged.of === of ? paged.before : [] // another incident begins at its newest
  const setBefore = (next: string[]) => setPaged({ of, before: next })
  const page = before[before.length - 1]
  const list = useResource<{ notifications: Notice[]; before?: string }>('/alerts/' + encodeURIComponent(id) + '/notifications',
    { query: { episode, before: page }, interval: page ? undefined : 15_000 })
  if (!list.data?.notifications.length && !list.error && !before.length) {
    return firing && list.data
      ? <Card title={t('Notification record')} actions={<Link className="button" href={href('/notifications')}>{t('Notification channels')}</Link>}><p className="muted-text">{t('Nobody was notified')}</p></Card>
      : null
  }

  const columns: Column<Notice>[] = [
    {
      key: 'channel', header: t('Notification channel'), primary: true,
      render: n => {
        const [mark, way] = ways[n.channel] ?? ['', n.channel]
        if (n.to === 'recipients') return <RowName mark={<ChannelMark type={mark} />} name={t(way)} sub={n.names?.join(t(', ')) || t('Recipients')} />
        const kind = t(providerWords[n.type ?? ''] ?? n.type ?? '')
        return <RowName mark={<ChannelMark type={n.type ?? ''} />} name={n.name || n.channel} sub={kind === n.name ? undefined : kind} />
      },
    },
    { key: 'event', header: t('What'), render: n => t(eventWords[n.event] ?? n.event) },
    {
      key: 'result', header: t('Result'), keep: true,
      render: n => {
        const [tone, word] = results[n.result] ?? ['neutral', n.result]
        const more = [
          n.error && (n.result === 'skipped' && limits[n.error] ? t(limits[n.error]) : say(n.error)),
          n.attempts > 1 && t('{count} tries', { count: n.attempts }),
          n.result === 'retrying' && n.next_at && t('Next at {time}', { time: format.time(n.next_at) }),
        ].filter(Boolean).join(' · ')
        return <><span className={'pill-status now ' + tone}>{t(word)}</span>{more && <small className="notice-why muted-text">{more}</small>}</>
      },
    },
    { key: 'at', header: t('Time'), width: '150px', render: n => <Moment at={n.at} /> },
  ]
  return (
    <Card title={t('Notification record')}>
      <DataTable
        label={t('Notification record')}
        rows={list.data?.notifications}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns.map(c => ({ ...c, sortable: false }))}
        rowKey={n => n.id}
        search={false}
        pageSize={0}
        footer={(before.length > 0 || list.data?.before) && (
          <>
            <span />
            <div className="pager-btns">
              <button type="button" className="button btn-sm" disabled={!before.length} onClick={() => setBefore(before.slice(0, -1))}>{t('Newer')}</button>
              <button type="button" className="button btn-sm" disabled={!list.data?.before} onClick={() => setBefore([...before, list.data!.before!])}>{t('Older')}</button>
            </div>
          </>
        )}
      />
    </Card>
  )
}
