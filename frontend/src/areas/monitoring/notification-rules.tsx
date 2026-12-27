// Notification rules: whom alerts go to, and when. First who is told now: the channels alerts go out by, each with
// the monitors or the recipients it is for. The recipients (feishu.on_call) are the list, each added and changed in a
// dialog and saved at once; under it is what sends a critical alert, what follows while nobody has
// acknowledged it, and the alerts Beacon judges from its own accounts and records. All are the settings' alerting section (GET and PATCH /settings/alerting, with if_version). The
// channels it names are with the other channels (rule-channels.ts).
import { useState } from 'react'
import { Icon } from '../../icons'
import { api, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { href, Link } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Changed, DataTable, Dialog, EmptyState, Field, Mono, PageHeader, toast, useDraft, Who } from '../../ui'
import { SettingsForm } from '../platform/settings-form'
import type { GroupDef, Section } from '../platform/settings-form'
import { limitsText } from './channel-limits'
import { heard } from './channel-use'
import type { Channel, ChannelList } from './notifications'
import { ruleChannelsOf, settingsProblem } from './rule-channels'
import { ChannelMark, providerWords } from './shared'

type T = (text: string, vars?: Record<string, string | number>) => string

// A recipient is known to the Feishu app by their open ID, and to the Telegram and Slack channels that accept actions
// from the chat by their user ID there.
type Recipient = { open_id: string; name: string; telegram_id?: string; slack_id?: string }

// clean is a recipient as the form saves them: every field trimmed.
function clean(p: Recipient): Recipient {
  return { open_id: p.open_id.trim(), name: p.name.trim(), telegram_id: (p.telegram_id ?? '').trim(), slack_id: (p.slack_id ?? '').trim() }
}

// The chats a recipient may act from, each with what it asks for. Only those there is a channel for are asked about:
// an ID for another does nothing, and the API refuses it.
type Chat = { type: 'feishu' | 'telegram' | 'slack'; key: 'open_id' | 'telegram_id' | 'slack_id'; label: string; placeholder?: string; numeric?: boolean }
const chats: Chat[] = [
  { type: 'feishu', key: 'open_id', label: msg('Feishu open ID'), placeholder: 'ou_…' },
  { type: 'telegram', key: 'telegram_id', label: msg('Telegram user ID'), numeric: true },
  { type: 'slack', key: 'slack_id', label: msg('Slack member ID'), placeholder: 'U…' },
]

// recipientProblems checks the recipients as the API does: each has a name and at least one ID in a chat, an open ID
// (ou_…), a Telegram user ID (digits) or a Slack member ID (U… or W…), none twice, and the Feishu app needs at least
// one with an open ID.
function recipientProblems(t: T, people: Recipient[], appSet: boolean): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  for (const raw of people) {
    const p = clean(raw)
    const ids: [string, string, RegExp, string][] = [
      ['feishu', p.open_id, /^ou_/, msg('{id} is not a Feishu open ID (ou_…).')],
      ['telegram', p.telegram_id ?? '', /^[1-9][0-9]{0,19}$/, msg('{id} is not a Telegram user ID (digits).')],
      ['slack', p.slack_id ?? '', /^[UW][A-Z0-9]{2,20}$/, msg('{id} is not a Slack member ID (U… or W…).')],
    ]
    const any = ids.find(([, id]) => id)?.[1]
    if (!any) out.push(t('{name} needs an ID.', { name: p.name || '–' }))
    for (const [chat, id, re, wrong] of ids) {
      if (!id) continue
      if (!re.test(id)) out.push(t(wrong, { id }))
      else if (seen.has(chat + ':' + id)) out.push(t('{id} is listed twice.', { id }))
      seen.add(chat + ':' + id)
    }
    if (!p.name) out.push(t('{id} needs a name.', { id: any || '–' }))
  }
  if (appSet && !people.some(p => p.open_id.trim())) out.push(t('The Feishu app needs at least one recipient with a Feishu open ID.'))
  return out
}

// recipients are those the section has.
function recipients(data: Section): Recipient[] {
  return (data.settings.feishu as { on_call?: Recipient[] | null } | undefined)?.on_call ?? []
}

// ToldNow names the channels that alerts go out by as things stand, each with whom or what it is for.
function ToldNow({ data, people, channels }: { data: Section; people: Recipient[]; channels: Channel[] }) {
  const { t } = useI18n()
  const told = [...ruleChannelsOf(data, t), ...channels].filter(heard)
  return (
    <div className="settings-page">
      <section className="settings-group">
        <header><h2>{t('Notified now')}</h2></header>
        <div className="settings-group-body">
          {told.length === 0 && <p className="told-none"><span className="pill-status warning">{t('Nobody')}</span></p>}
          {told.length > 0 && (
            <ul className="told">
              {told.map(c => (
                <li key={(c.rule ? 'rule ' : '') + c.id}>
                  <ChannelMark type={c.type} />
                  <Link href={href('/notifications/' + encodeURIComponent(c.id))}>{c.name}</Link>
                  <small className="muted-text">
                    {(c.rule ? [people.map(p => p.name).join(t(', '))]
                      : [t(providerWords[c.type] ?? c.type) !== c.name && t(providerWords[c.type] ?? c.type), c.every_monitor ? t('All monitors') : c.monitors > 0 && t('{count} monitors', { count: c.monitors }), c.default && !c.every_monitor && t('Default'), limitsText(t, c)]).filter(Boolean).join(' · ')}
                  </small>
                </li>
              ))}
            </ul>
          )}
        </div>
      </section>
    </div>
  )
}

export function NotificationRulesPage() {
  const { t } = useI18n()
  const canSave = useCan('accounts:write')
  const section = useResource<Section>('/settings/alerting')
  const data = section.data
  const people = data && recipients(data)
  const channels = useResource<ChannelList>('/notification-channels').data?.channels
  // the chats that have a channel, and those a recipient has an ID for already
  const there = data && channels && chats.filter(c => c.type === 'feishu' ? data.configured_secrets?.feishu_app : channels.some(x => x.type === c.type))
  const known = there && chats.filter(c => there.includes(c) || people?.some(p => p[c.key]))
  const [open, toggle, close] = useOpen<number>() // the place of the one being edited; -1 for a new one
  const add = canSave && !!there?.length && (
    <button type="button" className="button primary" aria-expanded={open === -1} onClick={() => toggle(-1)}><Icon name="plus" size="xs" /><span>{t('Add recipient')}</span></button>
  )
  const id = (v?: string) => (v ? <Mono>{v}</Mono> : <span className="muted-text">–</span>)
  const groups: GroupDef[] = [{
    title: t('Escalation'),
    fields: [
      {
        path: 'escalation.critical.channel', label: t('Critical alerts go to'), kind: 'select',
        options: [['app', t('Feishu app')], ['webhook', t('Feishu group bot')], ['none', t('Only the channels of the monitor')]],
      },
      { path: 'escalation.critical.buzz', label: t('Buzz recipients in Feishu after'), kind: 'duration', never: t('Do not send') },
      { path: 'escalation.critical.pushover', label: t('Send to Pushover after'), kind: 'duration', never: t('Do not send') },
      { path: 'escalation.critical.bark', label: t('Send to Bark after'), kind: 'duration', never: t('Do not send') },
      { path: 'ack_ttl', label: t('An acknowledgement holds for'), help: t('At least 10 minutes.'), kind: 'duration' },
    ],
  }, {
    title: t('Security alerts'),
    fields: [
      { path: 'own_alerts_off', off: 'OwnerRoleGiven', label: t('Owner role given'), kind: 'bool' },
      { path: 'own_alerts_off', off: 'SignInFailures', label: t('Repeated sign-in failures'), help: t('10 within 10 minutes, from one address or on one account'), kind: 'bool' },
      { path: 'own_alerts_off', off: 'SecretReadsUnusual', label: t('An agent reads many secrets'), help: t('10 different ones within 10 minutes, or an export'), kind: 'bool' },
      { path: 'own_alerts_off', off: 'SecretReflected', label: t('A service gives a secret back'), help: t('The answer is withheld.'), kind: 'bool' },
    ],
  }]
  return (
    <div className="page-stack">
      <PageHeader title={t('Notification rules')} actions={add} />
      {data && people && channels && <ToldNow data={data} people={people} channels={channels} />}
      {(!section.error || data) && (
        <DataTable
          label={t('Recipients')}
          rows={people?.map((p, i) => ({ ...p, i }))}
          loading={section.loading}
          search={(people?.length ?? 0) > 10}
          rowKey={p => String(p.i)}
          columns={[
            { key: 'name', header: t('Recipient'), primary: true, width: '28%', render: p => <Who name={p.name || '–'} /> },
            ...(known ?? []).map(c => ({ key: c.key, header: t(c.label), render: (p: Recipient) => id(p[c.key]) })),
          ]}
          onRowClick={p => toggle(p.i)}
          activeKey={open === null ? undefined : String(open)}
          empty={there?.length === 0
            ? <EmptyState icon="users" title={t('No recipients')} action={<Link className="button" href={href('/notifications?add=1')}><Icon name="plus" size="xs" /><span>{t('Add channel')}</span></Link>}>{t('A recipient needs a Feishu app, Telegram or Slack channel.')}</EmptyState>
            : <EmptyState icon="users" title={t('No recipients')} action={add} />}
        />
      )}
      <SettingsForm id="alerting" from={section} groups={groups} />
      {open !== null && data && there && <RecipientDialog key={open} data={data} there={there} at={open} canSave={canSave} onClose={close} onSaved={async () => { await section.reload(); close() }} />}
    </div>
  )
}

function RecipientDialog({ data, there, at, canSave, onClose, onSaved }: { data: Section; there: Chat[]; at: number; canSave: boolean; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useI18n()
  const people = recipients(data)
  // The list may have another order once it is read again: a recipient is known by an ID they had.
  const known = (p?: Recipient) => p && (p.open_id || p.telegram_id || p.slack_id || p.name)
  const [id] = useState(() => known(people[at]))
  const was = id ? people.find(p => known(p) === id) : undefined
  const draft = useDraft<Recipient>(clean(was ?? { open_id: '', name: '' }), data.version)
  const { value: form, set } = draft
  const [problems, setProblems] = useState<string[]>([])
  const [busy, setBusy] = useState(false)

  async function save(list: Recipient[]) {
    const wrong = recipientProblems(t, list, data.configured_secrets?.feishu_app ?? false)
    setProblems(wrong)
    if (wrong.length) return
    setBusy(true)
    try {
      await draft.save((_, version) => api.patch('/settings/alerting', { if_version: version, settings: { feishu: { on_call: list.map(clean) } } }))
      toast(t('Settings saved'))
      await onSaved()
    } catch (err) {
      setProblems(settingsProblem(t, err).split('\n'))
      setBusy(false)
    }
  }

  return (
    <Dialog title={was ? was.name : t('Add recipient')} onClose={onClose}
      footer={canSave && (
        <>
          {was && <button type="button" className="button danger dialog-foot-start" disabled={busy} onClick={() => void save(people.filter(p => p !== was))}><Icon name="trash" size="xs" /><span>{t('Remove')}</span></button>}
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="recipient-form" className="button primary" disabled={busy || !form.name.trim() || (!!was && !draft.changed)}>{was ? t('Save') : t('Add recipient')}</button>
        </>
      )}>
      <form id="recipient-form" className="admin-form" onSubmit={e => { e.preventDefault(); void save(was ? people.map(p => (p === was ? form : p)) : [...people, form]) }}>
        {draft.theirs
          ? <Changed draft={draft} labels={{ name: t('Name'), open_id: t('Feishu open ID'), telegram_id: t('Telegram user ID'), slack_id: t('Slack member ID') }} />
          : problems.map((p, i) => <p key={i} className="operation-error" role="alert">{p}</p>)}
        <Field label={t('Name')} htmlFor="recipient-name">
          <input id="recipient-name" required value={form.name} disabled={!canSave} onChange={e => set({ name: e.target.value })} />
        </Field>
        {chats.filter(c => there.includes(c) || was?.[c.key]).map(c => (
          <Field key={c.key} label={t(c.label)} htmlFor={'recipient-' + c.type}>
            <input id={'recipient-' + c.type} className="mono-input" placeholder={c.placeholder} inputMode={c.numeric ? 'numeric' : undefined} spellCheck={false} value={form[c.key] ?? ''} disabled={!canSave} onChange={e => set({ [c.key]: e.target.value })} />
          </Field>
        ))}
      </form>
    </Dialog>
  )
}
