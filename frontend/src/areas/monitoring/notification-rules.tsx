// Notification rules: whom alerts go to, and when. First who is told now: the channels alerts go out by, each with
// the monitors or the recipients it is for. Then the rules in their order, of which the first that applies to an alert
// (its severity, its labels and the time) decides who among the recipients is told of it and how often; the default
// rule is last and decides for the rest. A rule is changed in a dialog and moved up and down in its row (REST:
// /notification-rules, with the settings' version). The recipients (feishu.on_call) are a list under them, each added
// and changed in a dialog and saved at once; under it is what sends a critical alert, what follows while nobody has
// acknowledged it, and the alerts Beacon judges from its own accounts and records. Those are the settings' alerting
// section (GET and PATCH /settings/alerting, with if_version). The channels it names are with the other channels
// (rule-channels.ts).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { durationMillis } from '../../lib/duration'
import { msg, useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { href, Link } from '../../lib/router'
import { useCan } from '../../lib/session'
import { timeZoneNamed } from '../../lib/timezone'
import { Changed, DataTable, Dialog, DurationInput, EmptyState, Field, Mono, PageHeader, shut, Tag, toast, useDraft, Who } from '../../ui'
import type { Column } from '../../ui'
import { SettingsForm } from '../platform/settings-form'
import type { GroupDef, Section } from '../platform/settings-form'
import { limitsText } from './channel-limits'
import { heard } from './channel-use'
import { weekdayWords } from './maintenance'
import { complete, MatcherRows, MatcherTags, parseMatcher } from './matchers'
import type { Matcher } from './matchers'
import { Check } from './monitor-form'
import type { Channel, ChannelList } from './notifications'
import { ruleChannelsOf, settingsProblem } from './rule-channels'
import { afterDoubleClick, ChannelMark, providerWords, severities, severityWords } from './shared'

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
  const [rule, toggleRule, closeRule] = useOpen<string>() // the rule being edited, by its id, 'default', or a new one ('+')
  const add = canSave && !!there?.length && (
    <button type="button" className="button" aria-expanded={open === -1} onClick={() => toggle(-1)}><Icon name="plus" size="xs" /><span>{t('Add recipient')}</span></button>
  )
  const addRule = canSave && (
    <button type="button" className="button primary" aria-expanded={rule === '+'} onClick={() => toggleRule('+')}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>
  )
  const rules = useResource<RuleList>('/notification-rules')
  const version = Math.max(rules.data?.version ?? 0, data?.version ?? 0)
  const reread = async () => { await Promise.all([rules.reload(), section.reload()]) }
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
      <PageHeader title={t('Notification rules')} actions={addRule} />
      {data && people && channels && <ToldNow data={data} people={people} channels={channels} />}
      <Rules list={rules.data} loading={rules.loading} error={rules.error && errorText(rules.error)} version={version} canSave={canSave} active={rule ?? undefined} onOpen={toggleRule} onMoved={reread} />
      <div className="section-head"><h2 className="mon-section-title">{t('Recipients')}</h2>{add}</div>
      {(!section.error || data) && (
        <DataTable
          label={t('Recipients')}
          rows={people?.map((p, i) => ({ ...p, i }))}
          loading={section.loading}
          search={false}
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
      {open !== null && data && there && <RecipientDialog key={open} data={data} there={there} at={open} canSave={canSave} onClose={close} onSaved={async () => { await reread(); close() }} />}
      {rule !== null && rules.data && (rule === '+' || rule === 'default' || rules.data.rules.some(r => r.id === rule)) && (
        <RuleDialog key={rule} rule={rule === 'default' ? rules.data.default : rules.data.rules.find(r => r.id === rule)} recipients={rules.data.recipients} version={version} canSave={canSave} onClose={closeRule}
          onSaved={async () => { await reread(); closeRule() }} />
      )}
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

// A notification rule, as GET /notification-rules answers it.
type TimeRange = { days?: string[]; from: string; to: string }
type Rule = {
  id: string; name?: string; default?: boolean; disabled?: boolean; severities?: string[]; labels?: string[]; times?: TimeRange[]; timezone?: string
  recipients?: string[]; repeat_interval?: string; max_notifications?: number
}
type RuleList = { version: number; rules: Rule[]; default: Rule; recipients: string[] }

const weekdays = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun']
const dayWord = (d: string) => weekdayWords[(weekdays.indexOf(d) + 1) % 7]

function timeText(t: T, r: TimeRange): string {
  const days = r.days?.length ? weekdays.filter(d => r.days!.includes(d)).map(d => t(dayWord(d))).join(t(', ')) : t('Every day')
  return days + ' ' + r.from + '–' + r.to
}

// ruleBody is a rule as PUT and POST take it.
function ruleBody(r: Rule) {
  return { name: r.name, disabled: r.disabled, severities: r.severities, labels: r.labels, times: r.times, timezone: r.timezone, recipients: r.recipients, repeat_interval: r.repeat_interval, max_notifications: r.max_notifications }
}

// Rules lists the rules in the order they are asked, the default rule last: a click opens one, and the arrows of a
// row move it before the one above or after the one below.
function Rules({ list, loading, error, version, canSave, active, onOpen, onMoved }: {
  list?: RuleList; loading: boolean; error?: string; version: number; canSave: boolean; active?: string; onOpen: (id: string) => void; onMoved: () => Promise<void>
}) {
  const { t, format } = useI18n()
  const [busy, setBusy] = useState(false)
  const rows = list && [...list.rules.map((r, i) => ({ ...r, at: i })), { ...list.default, at: list.rules.length }]
  async function move(r: Rule, to: number) {
    setBusy(true)
    try {
      await api.put('/notification-rules/' + encodeURIComponent(r.id), { ...ruleBody(r), position: to, if_version: version })
      await onMoved()
    } catch (err) {
      toast(settingsProblem(t, err), 'danger')
    } finally {
      afterDoubleClick(() => setBusy(false))
    }
  }
  const repeats = (r: Rule) => {
    const ms = durationMillis(r.repeat_interval ?? '')
    if (!ms) return <span className="muted-text">{t('Do not repeat')}</span>
    return r.max_notifications ? t('Every {time}, {count} at most', { time: format.duration(ms), count: r.max_notifications }) : t('Every {time}', { time: format.duration(ms) })
  }
  const columns: Column<Rule & { at: number }>[] = [
    { key: 'at', header: t('Order'), width: '64px', render: r => (r.default ? '' : String(r.at + 1)) },
    { key: 'name', header: t('Name'), primary: true, width: '20%', render: r => (r.default ? <strong>{t('Default rule')}</strong> : <strong>{r.name}</strong>) },
    {
      key: 'applies', header: t('Applies to'), render: r => (r.default ? <span className="muted-text">{t('All other alerts')}</span> : (
        <span className="tag-list rule-applies">
          {(r.severities ?? []).map(s => <Tag key={s} name={t(severityWords[s] ?? s)} />)}
          {!!r.labels?.length && <MatcherTags matchers={r.labels.map(parseMatcher)} />}
          {(r.times ?? []).map((x, i) => <Tag key={i} name={timeText(t, x)} />)}
          {!r.severities?.length && !r.labels?.length && !r.times?.length && <span className="muted-text">{t('Every alert')}</span>}
        </span>
      )),
    },
    { key: 'recipients', header: t('Recipients'), width: '20%', render: r => (r.recipients?.length && !r.default ? r.recipients.join(t(', ')) : <span className="muted-text">{t('All recipients')}</span>) },
    { key: 'repeat', header: t('Repeat'), width: '170px', render: r => repeats(r) },
    { key: 'state', header: t('State'), width: '90px', keep: true, render: r => (r.disabled ? <span className="pill-status neutral">{t('Disabled')}</span> : <span className="pill-status success">{t('On')}</span>) },
  ]
  if (canSave) {
    columns.push({
      key: 'move', header: '', align: 'end', width: '76px', render: r => !r.default && (
        <span className="rule-move">
          <button type="button" className="icon-btn" disabled={busy || r.at === 0} aria-label={t('Move {name} up', { name: r.name ?? '' })} onClick={() => void move(r, r.at - 1)}><Icon name="arrow-up" size="xs" /></button>
          <button type="button" className="icon-btn" disabled={busy || r.at >= (list?.rules.length ?? 0) - 1} aria-label={t('Move {name} down', { name: r.name ?? '' })} onClick={() => void move(r, r.at + 1)}><Icon name="arrow-down" size="xs" /></button>
        </span>
      ),
    })
  }
  return (
    <DataTable label={t('Notification rules')} search={false} pageSize={0} rows={rows} loading={loading} error={error} columns={columns.map(c => ({ ...c, sortable: false }))}
      rowKey={r => r.id} onRowClick={r => onOpen(r.default ? 'default' : r.id)} activeKey={active} />
  )
}

type RuleDraft = {
  name: string; enabled: boolean; severities: string[]; labels: Matcher[]; times: TimeRange[]; timezone: string; recipients: string[]; repeat: string; most: string
}

// RuleDialog adds or changes a rule. Of the default rule only the repeats are changed here: it is for every alert and
// tells every recipient.
function RuleDialog({ rule, recipients, version, canSave, onClose, onSaved }: { rule?: Rule; recipients: string[]; version: number; canSave: boolean; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useI18n()
  const [form, setForm] = useState<RuleDraft>(() => ({
    name: rule?.name ?? '', enabled: !rule?.disabled, severities: rule?.severities ?? [], labels: (rule?.labels ?? []).map(parseMatcher), times: rule?.times ?? [], timezone: rule?.timezone ?? '',
    recipients: rule?.recipients ?? [], repeat: rule?.repeat_interval || '0s', most: String(rule?.max_notifications ?? 0),
  }))
  const set = (change: Partial<RuleDraft>) => setForm(f => ({ ...f, ...change }))
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const isDefault = !!rule?.default
  const names = [...new Set([...recipients, ...form.recipients])]
  const setTime = (i: number, change: Partial<TimeRange>) => set({ times: form.times.map((x, at) => (at === i ? { ...x, ...change } : x)) })

  async function send(run: () => Promise<unknown>, done: string) {
    setBusy(true)
    setProblem('')
    try {
      await run()
      toast(done)
      await onSaved()
    } catch (err) {
      setProblem(settingsProblem(t, err))
      setBusy(false)
    }
  }
  function save(e: FormEvent) {
    e.preventDefault()
    if (form.times.length && form.timezone && !timeZoneNamed(form.timezone)) return setProblem(t('No time zone is called {name}.', { name: form.timezone }))
    const repeats = { repeat_interval: form.repeat || '0s', max_notifications: Number(form.most) || 0, if_version: version }
    const body = isDefault ? repeats : {
      ...repeats, name: form.name.trim(), disabled: !form.enabled, severities: form.severities, labels: complete(form.labels), times: form.times,
      timezone: form.times.length ? timeZoneNamed(form.timezone) || form.timezone : '', recipients: form.recipients,
    }
    void send(() => (rule ? api.put('/notification-rules/' + encodeURIComponent(rule.id), body) : api.post('/notification-rules', body)),
      rule ? t('Rule {name} saved', { name: isDefault ? t('Default rule') : form.name.trim() }) : t('Rule {name} added', { name: form.name.trim() }))
  }
  const remove = () => void send(() => api.del('/notification-rules/' + encodeURIComponent(rule!.id), { query: { if_version: version } }), t('Rule {name} removed', { name: rule!.name ?? '' }))

  return (
    <Dialog title={isDefault ? t('Default rule') : rule ? t('Edit {name}', { name: rule.name ?? '' }) : t('Add rule')} onClose={onClose} footer={canSave && (
      <>
        {rule && !isDefault && <button type="button" className="button danger dialog-foot-start" disabled={busy} onClick={remove}><Icon name="trash" size="xs" /><span>{t('Remove')}</span></button>}
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="notify-rule-form" className="button primary" disabled={busy || (!isDefault && !form.name.trim())}>{t('Save')}</button>
      </>
    )}>
      <form id="notify-rule-form" className="ws-form" onSubmit={save}>
        {!isDefault && <>
          <Field label={t('Name')} htmlFor="notify-rule-name">
            <input id="notify-rule-name" required autoFocus={!rule} maxLength={64} autoComplete="off" value={form.name} disabled={!canSave} onChange={e => set({ name: e.target.value })} />
          </Field>
          <Field label={t('Applies to severities')} help={form.severities.length === 0 ? t('Every severity when none is chosen.') : undefined}>
            <div className="hook-severities">
              {severities.map(s => <Check key={s} label={t(severityWords[s])} checked={form.severities.includes(s)} onChange={v => set({ severities: v ? [...form.severities, s] : form.severities.filter(x => x !== s) })} />)}
            </div>
          </Field>
          <Field label={t('Applies to labels')} htmlFor="notify-rule-labels">
            <MatcherRows id="notify-rule-labels" value={form.labels} onChange={labels => set({ labels })} disabled={!canSave} />
          </Field>
          <Field label={t('Applies at times')} help={form.times.length === 0 ? t('Always when none is set.') : undefined}>
            <div className="rule-times">
              {form.times.map((x, i) => (
                <div key={i} className="rule-time">
                  <div className="mon-weekdays">
                    {weekdays.map(d => <Check key={d} label={t(dayWord(d))} checked={(x.days ?? []).includes(d)} onChange={v => setTime(i, { days: v ? [...(x.days ?? []), d] : (x.days ?? []).filter(y => y !== d) })} />)}
                  </div>
                  <div className="rule-time-span">
                    <input type="time" required aria-label={t('From')} value={x.from} onChange={e => setTime(i, { from: e.target.value })} />
                    <span aria-hidden="true">–</span>
                    <input type="time" required aria-label={t('Until')} value={x.to === '24:00' ? '00:00' : x.to} onChange={e => setTime(i, { to: e.target.value })} />
                    <button type="button" className="icon-btn" aria-label={t('Remove time')} onClick={() => set({ times: form.times.filter((_, at) => at !== i) })}><Icon name="x" size="xs" /></button>
                  </div>
                </div>
              ))}
              <div><button type="button" className="button btn-sm" onClick={() => set({ times: [...form.times, { days: ['mon', 'tue', 'wed', 'thu', 'fri'], from: '09:00', to: '18:00' }] })}><Icon name="plus" size="xs" /><span>{t('Add time')}</span></button></div>
            </div>
          </Field>
          {form.times.length > 0 && (
            <Field label={t('Time zone')} htmlFor="notify-rule-tz" help={t('The system’s when left empty.')}>
              <input id="notify-rule-tz" spellCheck={false} placeholder="Asia/Shanghai" value={form.timezone} onChange={e => set({ timezone: e.target.value })} />
            </Field>
          )}
          <Field label={t('Recipients')} help={form.recipients.length === 0 ? t('Every recipient when none is chosen.') : undefined}>
            {names.length === 0 ? <p className="muted-text">{t('No recipients')}</p> : (
              <div className="hook-severities">
                {names.map(n => <Check key={n} label={n} checked={form.recipients.includes(n)} onChange={v => set({ recipients: v ? [...form.recipients, n] : form.recipients.filter(x => x !== n) })} />)}
              </div>
            )}
          </Field>
        </>}
        <div className="form-row">
          <Field label={t('Repeat interval')} htmlFor="notify-rule-repeat" help={t('While it fires and nobody has acknowledged or silenced it.')}>
            <DurationInput id="notify-rule-repeat" value={form.repeat} onChange={v => set({ repeat: v })} never={t('Do not repeat')} disabled={!canSave} />
          </Field>
          <Field label={t('Maximum notifications')} htmlFor="notify-rule-most" help={t('The first one counted. 0 is no limit.')}>
            <input id="notify-rule-most" type="number" min={0} max={1000} value={form.most} disabled={!canSave} onChange={e => set({ most: e.target.value })} />
          </Field>
        </div>
        {!isDefault && <Check label={t('Enabled')} checked={form.enabled} onChange={v => set({ enabled: v })} />}
        {problem.split('\n').filter(Boolean).map((p, i) => <p key={i} className="operation-error" role="alert">{p}</p>)}
      </form>
    </Dialog>
  )
}
