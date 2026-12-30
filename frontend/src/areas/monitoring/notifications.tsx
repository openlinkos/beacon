// Notification channels: everything alerts go out by. A list whose rows open one's settings in a dialog, with the
// provider's own fields; secrets are written, never shown again (a channel says which are set). Test sends a message
// at once, with the form as it stands, before it is saved. A channel may word its messages itself (a title and a body
// template), previewed as they are typed. REST: /notification-channels (with the providers and their fields),
// /notification-channels/test (a form) and /{id}/test (a saved channel as it is), /notification-channels/preview.
// What the notification rules send with (the Feishu app, its group bot, Pushover, Bark) is among them
// (rule-channels.ts); the Feishu app is created by scanning, or its credentials are typed (feishu-app.tsx).
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, say, useResource } from '../../lib/api'
import { sameDestination, sameMailServer } from '../../lib/destination'
import { msg, useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, navigate, useFormLink } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { DataTable, Dialog, DurationInput, EmptyState, Field, Fold, FormProblem, PageHeader, SecretInput, Tag, toast, useConfirm, useDraft, useOpen } from '../../ui'
import type { Column, Labels } from '../../ui'
import type { Section } from '../platform/settings-form'
import { GivenField, LinkedSecret, brings, passwordItems, tokenItems, useSecretSources } from '../vault/linked-secrets'
import type { ItemType, VaultLink } from '../vault/shared'
import { LimitsFields, limitsBody, limitsOf, limitsProblem, limitsText } from './channel-limits'
import type { ChannelHours } from './channel-limits'
import { idle } from './channel-use'
import { AppPage, AppSteps, useAppCreation } from './feishu-app'
import { Check } from './monitor-form'
import { hasFeishuRecipient, isLastRuleChannel, recipientNames, removeRuleChannel, ruleChannels, ruleChannelsOf, saveRuleChannel, settingsProblem, testRuleChannel, twins } from './rule-channels'
import { ChannelMark, channelFieldWord, channelGroups, providerWords, RowName, severityWords } from './shared'

export type ProviderField = {
  name: string; secret?: boolean; required?: boolean; kind?: string; choices?: string[]; default?: string
  signs?: boolean // a secret that only signs what is sent
  server?: boolean // a choice between servers
  key?: string // what the settings call it, for the notification rules' own
  items?: ItemType[] // the kinds of vault items a secret may come from; none: as its name says
  with?: string // the secret whose item gives this one too
}

export type Channel = {
  id: string
  name: string
  type: string
  settings: Record<string, string>
  secrets_set: string[] | null
  links?: Record<string, VaultLink> // the vault items its secrets come from, by the secret's name
  destinations?: Record<string, string> // where its secrets are sent
  default: boolean
  every_monitor?: boolean // also of those that name other channels
  disabled: boolean
  title_template?: string
  body_template?: string
  monitors: number
  pending: number
  last_error?: string
  failures?: number // sends that failed in a row
  last_for?: ('default' | 'monitors')[] // without it, critical alerts would reach nobody
  actions_state?: string
  actions_error?: string
  created: string
  updated: string
  version: number
  by?: string
  severities?: string[] // what it takes, none: all (channel-limits.tsx)
  hours?: ChannelHours[]
  rule?: boolean // the notification rules send with it
  unused?: boolean // no rule does
}

export type ChannelList = { channels: Channel[]; providers: Record<string, ProviderField[]>; types: string[]; timezone: string; unheard: { monitor?: string; name?: string }[]; needs_recipients: boolean }

// choiceWords say a choice whose value is not its name.
const choiceWords: Record<string, string> = { on: msg('On'), off: msg('Off'), feishu: msg('Feishu'), lark: msg('Lark') }

// fieldHelp says more of a provider's field, keyed type.name.
const fieldHelp: Record<string, string> = {
  'email.to': msg('Comma-separated addresses.'),
  'webhook.version': msg('Version 1 has only the alert’s severity, title and link.'),
  'mattermost.channel': msg('The webhook’s own channel when left empty.'),
  'pagerduty.routing_key': msg('The integration key of an Events API v2 integration on a PagerDuty service.'),
  'opsgenie.api_key': msg('The key of an API integration in Opsgenie, not an account’s API key.'),
  'signal.recipients': msg('Comma-separated phone numbers or group IDs.'),
  'twilio.from': msg('A phone number of your Twilio account, such as +15551234567.'),
  'serverchan.send_key': msg('A ServerChan Turbo SendKey, beginning with SCT.'),
  'home_assistant.access_token': msg('A long-lived access token, made on your Home Assistant profile.'),
  'home_assistant.service': msg('Such as mobile_app_my_phone.'),
  'splunk_oncall.rest_url': msg('With your routing key in place of $routing_key.'),
  'feishu_app.chat_id': msg('Empty sends the cards to each recipient directly.'),
  'feishu.webhook_url': msg('A Lark custom bot’s webhook works too.'),
  'zulip.bot_email': msg('Such as alerts-bot@example.zulipchat.com.'),
  'zulip.channel': msg('Empty sends a direct message to the recipients.'),
  'zulip.topic': msg('Each monitor’s own topic when left empty.'),
  'zulip.recipients': msg('Comma-separated addresses.'),
  'webex.room_id': msg('The ID of a space the bot is in.'),
  'kook.channel_id': msg('The ID of a text channel the bot may post in.'),
  'telegram.actions': msg('Adds Acknowledge and Silence buttons, and needs a bot without a webhook.'),
  'slack.webhook_url': msg('Needed unless actions from the chat are on.'),
  'slack.actions': msg('Alerts come from the bot below, with Acknowledge and Silence buttons.'),
  'slack.bot_token': msg('With actions on: the bot token (xoxb-…), with chat:write.'),
  'slack.channel_id': msg('With actions on: the ID of a channel the bot is in, such as C0123ABCD.'),
  'slack.app_token': msg('With actions on: an app-level token (xapp-…) with connections:write, for Socket Mode.'),
  'pushsafer.private_key': msg('Your Pushsafer private key, or an alias key.'),
  'pushsafer.device': msg('A device ID, a device group ID (gs…), or a for all your devices.'),
  'gorush.device_tokens': msg('Comma-separated.'),
  'gorush.topic': msg('For iOS, the APNs topic.'),
  'threema.from': msg('Your Threema Gateway ID in basic mode, beginning with *.'),
  'grafana_oncall.webhook_url': msg('The URL of a Formatted Webhook integration in Grafana OnCall or Grafana IRM.'),
  'goalert.integration_url': msg('The URL of a Generic API integration key on a GoAlert service, with its token.'),
  'pagertree.integration_url': msg('The URL of a Webhook integration in PagerTree.'),
  'signl4.webhook_url': msg('https://connect.signl4.com/webhook/ followed by your team secret.'),
  'squadcast.webhook_url': msg('The webhook URL of an Incident Webhook alert source in Squadcast.'),
  'alerta.api_url': msg('Such as https://alerta.example.com/api.'),
  'alerta.environment': msg('One of the environments your Alerta server allows.'),
  'mailgun.api_key': msg('A Mailgun API key, or a sending key of the domain.'),
  'mailgun.domain': msg('Such as mg.example.com.'),
  'mailgun.from': msg('A verified sender, such as Beacon <alerts@example.com>.'),
  'mailgun.to': msg('Comma-separated addresses.'),
  'mailgun.region': msg('us, or eu for the European region.'),
  'sendgrid.from': msg('A verified sender, such as Beacon <alerts@example.com>.'),
  'sendgrid.to': msg('Comma-separated addresses.'),
  'sendgrid.region': msg('us, or eu for the European region.'),
  'resend.from': msg('A verified sender, such as Beacon <alerts@example.com>.'),
  'resend.to': msg('Comma-separated addresses.'),
  'brevo.from': msg('A verified sender, such as Beacon <alerts@example.com>.'),
  'brevo.to': msg('Comma-separated addresses.'),
  'sevenio.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'sevenio.from': msg('Up to 11 letters and digits, or a phone number.'),
  '46elks.from': msg('3 to 11 letters and digits starting with a letter, or a phone number.'),
  '46elks.to': msg('One phone number with its country code, such as +46700000000.'),
  'octopush.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'octopush.sender': msg('3 to 11 letters and digits, where the operator allows it.'),
  'smsc.server_url': msg('smsc.ru, or your country’s SMSC site, such as https://smsc.kz.'),
  'smsc.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'smsc.sender': msg('A sender name registered in your SMSC account.'),
  'smseagle.access_token': msg('An API access token made on the device, allowed to send SMS.'),
  'smseagle.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'techulus_push.api_key': msg('An account or team API key from Techulus Push.'),
  'techulus_push.channel': msg('Letters, digits and hyphens, the feed when left empty.'),
  'stackfield.webhook_url': msg('The URL of a Chat Message webhook, from a room’s integrations.'),
  'bitrix24.webhook_url': msg('An inbound webhook’s URL with the im scope, such as https://example.bitrix24.com/rest/1/abc123/.'),
  'bitrix24.dialog_id': msg('Such as chat42 for a group chat, or a user’s number.'),
  'apprise_api.config_key': msg('Leave empty to give Apprise URLs instead.'),
  'apprise_api.urls': msg('Such as tgram://bottoken/ChatID.'),
  'apprise_api.tag': msg('A comma matches any of the tags, a space all of them.'),
  'keep.api_url': msg('https://api.keephq.dev, or your own Keep backend.'),
  'keep.api_key': msg('A Keep API key with the write:alert scope.'),
  'onebot.server_url': msg('The HTTP address of your OneBot v11 server, such as http://127.0.0.1:5700.'),
  'whapi.to': msg('A phone number with its country code, without +, or a chat ID.'),
  'waha.api_key': msg('The server’s WAHA_API_KEY.'),
  'pushover_rule.retry': msg('At least 30 seconds.'),
  'pushover_rule.expire': msg('At most 3 hours.'),
  'waha.chat_id': msg('Such as 15551234567@c.us, or a group’s ID ending in @g.us.'),
}

export function NotificationsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const canWrite = useCan('config:write') && me.kind !== 'agent'
  const list = useResource<ChannelList>('/notification-channels', { interval: 30_000 })
  const canRead = useCan('config:write|accounts:write') && me.kind !== 'agent' && me.features.settings
  const canSettings = useCan('accounts:write') && canRead
  const rules = useResource<Section>(canRead ? '/settings/alerting' : null)
  const [adding, toggleAdding, closeAdding] = useOpen()
  useFormLink('add', () => { if (!adding) toggleAdding() }, canWrite)
  const open = (id: string) => navigate(href('/notifications/' + encodeURIComponent(id)) + location.search)
  const close = () => navigate(href('/notifications') + location.search)
  const reload = () => Promise.all([list.reload(), rules.reload()])
  const channels = list.data && (!canRead || rules.data || rules.error) ? [...list.data.channels, ...(rules.data ? ruleChannelsOf(rules.data, t) : [])] : undefined
  const shown = selected ? channels?.find(c => c.id === selected) : undefined
  // of what the rules send with there is one each: those not set up yet may be added
  const addable = canSettings && rules.data ? Object.keys(ruleChannels).filter(k => !channels?.some(c => c.rule && c.type === k)) : []

  const columns: Column<Channel>[] = [
    {
      key: 'name', header: t('Name'), primary: true, value: c => c.name + ' ' + c.type,
      render: c => {
        const kind = t(providerWords[c.type] ?? c.type) // a channel named after its kind says it once
        return (
          <RowName mark={<ChannelMark type={c.type} />} name={c.name} sub={c.rule ? undefined : [kind !== c.name && kind, limitsText(t, c)].filter(Boolean).join(' · ') || undefined}>
            {c.default && <Tag name={t('Default')} />}
            {c.rule && <Tag name={t('Notification rules')} />}
          </RowName>
        )
      },
    },
    { key: 'state', header: t('State'), width: '240px', keep: true, sortable: false, searchable: false, render: c => <ChannelState c={c} /> },
    { key: 'monitors', header: t('Monitors'), width: '110px', align: 'end', phone: false, searchable: false, value: c => (hearsAll(c) ? Infinity : c.monitors), render: c => (hearsAll(c) ? t('All') : c.monitors) },
  ]

  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={!!adding} onClick={() => toggleAdding()}>
      <Icon name="plus" size="xs" />
      <span>{t('Add channel')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Notification channels')} actions={add} />
      {list.data && list.data.unheard.length > 0 && <Unheard of={list.data.unheard} unused={list.data.channels.filter(idle)} editable={canWrite} onCovered={list.reload} />}
      <DataTable
        label={t('Notification channels')}
        rows={channels}
        loading={list.loading || (canRead && rules.loading)}
        error={(list.error ?? rules.error) && errorText(list.error ?? rules.error)}
        columns={columns}
        rowKey={c => c.id}
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search channels')}
        onRowClick={c => open(c.id)}
        activeKey={selected}
        empty={
          <EmptyState icon="bell" title={t('No notification channels')} action={add} />
        }
      />
      {adding && list.data && (
        <ChannelForm first={!list.data.channels.length} providers={list.data.providers} types={list.data.types} zone={list.data.timezone} ruleTypes={addable} rules={rules.data} editable onClose={closeAdding}
          onSaved={async () => { closeAdding(); await reload() }} onChanged={reload} />
      )}
      {selected && list.data && channels && (shown
        ? <ChannelForm key={shown.id} channel={shown} providers={list.data.providers} types={list.data.types} zone={list.data.timezone} needsRecipients={list.data.needs_recipients} rules={rules.data} editable={shown.rule ? canSettings : canWrite} onClose={close}
          onSaved={async () => { close(); await reload() }} onChanged={reload} />
        : (
          <Dialog title={selected} onClose={close}>
            <EmptyState icon="search" title={t('No channel {id}', { id: selected })} />
          </Dialog>
        ))}
    </div>
  )
}

// hearsAll reports whether a channel takes the alerts of all monitors, whichever channels they name.
const hearsAll = (c: Channel) => (c.rule ? !c.unused : !!c.every_monitor)

// useCover has a channel hear of every monitor, those added later as well.
function useCover(done: () => unknown) {
  const { t } = useI18n()
  const [covering, setCovering] = useState(false)
  async function cover(c: Channel) {
    setCovering(true)
    try {
      await api.put('/notification-channels/' + encodeURIComponent(c.id), {
        name: c.name, type: c.type, settings: c.settings, default: c.default, every_monitor: true, disabled: c.disabled, title_template: c.title_template,
        body_template: c.body_template, severities: c.severities, hours: c.hours, if_version: c.version,
      })
      toast(t('{name} now hears of every monitor', { name: c.name }))
      await done()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setCovering(false)
    }
  }
  return { cover, covering }
}

// Unheard says which critical alerts reach nobody: no channel and no recipient. A channel that is there and that
// no monitor uses is why, and can be used at once.
function Unheard({ of, unused, editable, onCovered }: { of: ChannelList['unheard']; unused: Channel[]; editable: boolean; onCovered: () => unknown }) {
  const { t } = useI18n()
  const { cover, covering } = useCover(onCovered)
  const names = of.map(u => u.name)
  const all = of.some(u => !u.monitor)
  return (
    <div className="callout callout-warning channel-unheard" role="status">
      <span>
        <Icon name="triangle-alert" size="xs" />{' '}
        {all && unused.length ? t('No monitor uses {names}, and critical alerts reach nobody.', { names: unused.map(c => c.name).join(t(', ')) })
          : all ? t('Critical alerts reach nobody. Add a channel or a recipient.')
            : names.length > 3 ? t('Critical alerts of {count} monitors reach nobody.', { count: names.length })
              : t('Critical alerts of {names} reach nobody.', { names: names.join(t(', ')) })}
      </span>
      {all && editable && unused.length === 1 && <button type="button" className="button btn-sm" disabled={covering} onClick={() => void cover(unused[0])}>{t('Cover every monitor')}</button>}
    </div>
  )
}

// ChannelState is what a person must know of a channel: off, failing, held back, used by nothing, or on.
function ChannelState({ c }: { c: Channel }) {
  const { t } = useI18n()
  if (c.disabled) return <span className="pill-status neutral">{t('Disabled')}</span>
  if ((c.failures ?? 0) > 1) return <span className="pill-status danger" title={c.last_error}>{t('Keeps failing')}</span>
  if (c.last_error) return <span className="pill-status danger" title={c.last_error}>{t('Last delivery failed')}</span>
  if (c.actions_error) return <span className="pill-status danger" title={c.actions_error}>{t('Chat actions off')}</span>
  if (c.unused) return <span className="pill-status neutral">{t('Not used')}</span>
  if (idle(c)) return <span className="pill-status warning">{t('No monitor uses it')}</span>
  if (c.pending > 0) return <span className="pill-status warning">{t('{count} waiting', { count: c.pending })}</span>
  return <span className="pill-status success">{t('On')}</span>
}

type Preview = { firing: { title: string; text: string }; resolved: { title: string; text: string } }

// placeholders are what a template may say in braces (internal/channels/templates.go).
const placeholders = ['monitor', 'status', 'reason', 'locations', 'url', 'time', 'severity', 'title', 'event']

// MessageTemplates edits a channel's own title and body, with what they make of a firing and a recovery
// of a sample monitor, read from the server as they are typed.
function MessageTemplates({ title, body, onTitle, onBody, preview: canPreview }: {
  title: string
  body: string
  onTitle: (v: string) => void
  onBody: (v: string) => void
  preview: boolean // whether the reader may ask for a preview (config:write)
}) {
  const { t } = useI18n()
  const [preview, setPreview] = useState<Preview | null>(null)
  const [problem, setProblem] = useState('')
  useEffect(() => {
    if (!canPreview) return
    let gone = false
    const timer = setTimeout(() => {
      api.post<Preview>('/notification-channels/preview', { title_template: title, body_template: body })
        .then(p => { if (!gone) { setPreview(p); setProblem('') } })
        .catch(err => { if (!gone) { setPreview(null); setProblem(errorText(err)) } })
    }, 400)
    return () => { gone = true; clearTimeout(timer) }
  }, [canPreview, title, body])
  return (
    <div className="channel-templates">
      <p className="muted-text">
        {t('Placeholders')}{' '}
        {placeholders.map((p, i) => <span key={p}>{i > 0 && ' '}<code>{'{' + p + '}'}</code></span>)}
      </p>
      <Field label={t('Title')} htmlFor="channel-title-template">
        <input id="channel-title-template" className="mono" maxLength={300} spellCheck={false} value={title} placeholder="[{status}] {monitor}"
          onChange={e => onTitle(e.target.value)} />
      </Field>
      <Field label={t('Message body')} htmlFor="channel-body-template"
        help={t('A Go template, with upper, lower, trim and default.')}>
        <textarea id="channel-body-template" className="mono" rows={4} maxLength={4000} spellCheck={false} value={body}
          placeholder={'{monitor}: {reason}\n{locations}\n{url}'} onChange={e => onBody(e.target.value)} />
      </Field>
      {problem && <p className="operation-error" role="alert">{problem}</p>}
      {preview && (
        <div className="channel-preview" aria-live="polite">
          {([['firing', t('Firing')], ['resolved', t('Resolved')]] as const).map(([k, words]) => (
            <div key={k} className="channel-preview-message" data-event={k}>
              <small className="muted-text">{words}</small>
              <strong>{preview[k].title}</strong>
              <pre>{preview[k].text}</pre>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

// eitherOf are the kinds that need one of two fields.
const eitherOf: Record<string, [string, string]> = { zulip: ['channel', 'recipients'], apprise_api: ['config_key', 'urls'] }

// needed reports whether a kind of channel needs a field as the form stands: Slack a webhook, or with
// actions from the chat on its app's own fields.
function needed(type: string, f: ProviderField, settings: Record<string, string>): boolean {
  if (type !== 'slack' || f.name === 'actions') return !!f.required
  return (f.name === 'webhook_url') !== (settings.actions === 'on')
}

// goesElsewhere reports whether a form sends to another server than the saved channel does (channels.go: carried): its
// kept secrets are then given again. An address that is itself a secret is compared by the API alone.
function goesElsewhere(type: string, fields: ProviderField[], saved: Record<string, string>, form: Record<string, string>): boolean {
  const read = (s: Record<string, string>, name: string) => s[name] || (fields.find(f => f.name === name)?.default ?? '')
  const mail = (s: Record<string, string>) => ({ host: read(s, 'host'), port: read(s, 'port'), security: read(s, 'security') })
  if (type === 'email') return !sameMailServer(mail(saved), mail(form))
  return fields.some(f => !f.secret && (f.kind === 'url' ? !sameDestination(read(saved, f.name), read(form, f.name))
    : (f.server || f.name === 'region') && read(saved, f.name) !== read(form, f.name)))
}

// What a channel is told of: every monitor's alerts, those of the monitors that name no channel, those of the
// monitors that name it, or, for a kind the notification rules send with, what they say.
type Scope = 'all' | 'default' | 'named' | 'rules'
const scopeWords: Record<Scope, string> = {
  all: msg('All monitors'), default: msg('Monitors without a channel'), named: msg('Monitors that name it'), rules: msg('Notification rules'),
}

const addressHelp = msg('An http:// or https:// address, without credentials or a fragment.')

// giverOf is the secret whose vault item gives a field as well: a password's gives the user name.
function giverOf(f: ProviderField, fields: ProviderField[]): string {
  if (f.with) return f.with
  return (f.name === 'username' || f.name === 'login') && fields.some(x => x.secret && x.name === 'password') ? 'password' : ''
}

// refusedField is the field a refusal is about, when it names one: "bad input: to is a list of …".
function refusedField(message: string, fields: ProviderField[]): string {
  const name = /^bad input: (?:with actions on, )?(?:\w+ needs )?(\w+)\b/.exec(message)?.[1]
  return fields.find(f => f.name === name)?.name ?? ''
}

function ChannelForm({ channel, first = false, providers, types, zone, needsRecipients, ruleTypes = [], rules, editable, onClose, onSaved, onChanged }: {
  channel?: Channel
  first?: boolean // the first channel there is: it takes every alert, unless told otherwise
  providers: Record<string, ProviderField[]>
  types: string[]
  zone: string // the time zone of the channels' hours
  needsRecipients?: boolean // some critical alerts go to no channel, only to the recipients
  ruleTypes?: string[] // the channels for the notification rules that may be added
  rules?: Section // the settings those are kept in
  editable: boolean
  onClose: () => void
  onSaved: () => void | Promise<void> // or removed: the form is done
  onChanged: () => unknown // something of the channel changed, and the form stays
}) {
  const { t, format, language } = useI18n()
  const called = useCalled()
  const me = useMe()
  const [type, setType] = useState(channel?.type ?? (language === 'zh' ? 'feishu' : 'slack'))
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const from = useSecretSources()
  const [recipient, setRecipient] = useState({ name: '', open_id: '' }) // the Feishu app's first
  const draft = useDraft({
    name: channel?.name ?? '', settings: channel?.settings ?? {}, scope: (channel ? channel.every_monitor ? 'all' : channel.default ? 'default' : 'named' : first ? 'all' : 'named') as Scope, disabled: channel?.disabled ?? false,
    title_template: channel?.title_template ?? '', body_template: channel?.body_template ?? '', ...limitsOf(channel),
  }, channel ? channel.version : ruleChannels[type] && rules?.version, from.chosen || Object.keys(from.typed(secrets)).length > 0 || !!recipient.name || !!recipient.open_id)
  const { value: v, set: setFields } = draft
  const { name, settings, scope, disabled, title_template: titleTemplate, body_template: bodyTemplate } = v
  const every = scope === 'all'
  const isDefault = scope === 'default' || (every && !!channel?.default)
  const limits = { severities: v.severities, hours: v.hours }
  const setSetting = (name: string, value: string) => setFields(now => ({ ...now, settings: { ...now.settings, [name]: value } }))
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [errors, setErrors] = useState<Record<string, string>>({}) // by field
  const [test, setTest] = useState<{ ok: boolean; error?: string; duration_ms: number } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const { cover, covering } = useCover(onSaved)
  const rule = ruleChannels[type]
  // the Feishu app is created by scanning, unless its credentials are typed; one that is there may be replaced so
  const [byHand, setByHand] = useState(false)
  const [replacing, setReplacing] = useState(false)
  const creating = type === 'feishu_app' && (replacing || (!channel && !byHand))
  const app = useAppCreation(creating, onChanged)
  const [person, setPerson] = useState(me.display_name || me.username || '')
  const [checked, setChecked] = useState<ReturnType<typeof useAppCreation>['now']>()
  // the kind in the list: a channel of the notification rules is of the kind monitors send with, told of something else
  const kind = Object.keys(twins).find(k => twins[k] === type) ?? type
  const firstRecipient = type === 'feishu_app' && !channel && !!rules && !hasFeishuRecipient(rules)
  const fields: ProviderField[] = rule?.fields ?? providers[type] ?? []
  const set = channel?.secrets_set ?? []
  const moved = !!channel && goesElsewhere(type, fields, channel.settings, settings)
  const again = (f: ProviderField) => moved && !!f.secret && !f.signs && set.includes(f.name)
  const labelOf = (name: string) => t(channelFieldWord(type, name))
  // given is a field that comes with the vault item of its password, now or by the link it has: it is shown, and not asked for
  const given = (f: ProviderField) => {
    const giver = giverOf(f, fields)
    if (!giver || from.isTyped(giver)) return undefined
    const item = from.item(giver)
    if (item) return item.summary.username ? { value: item.summary.username } : undefined
    const linked = brings(channel?.links?.[giver], f.key ?? 'username') && (f.secret || channel?.settings[f.name])
    return linked ? { value: f.secret ? '' : channel?.settings[f.name] ?? '' } : undefined
  }
  const chosen = (f: ProviderField) => !!from.item(giverOf(f, fields)) && !!given(f)
  const typed = Object.fromEntries(Object.entries(from.typed(secrets)).filter(([name]) => !fields.some(f => f.name === name && given(f))))
  // what became of a save or a test comes last in a long form: it is brought into view
  const outcome = useRef<HTMLParagraphElement>(null)
  useEffect(() => { if (test) outcome.current?.scrollIntoView({ block: 'nearest' }) }, [test])
  // a new channel is named after its kind unless named otherwise
  const fallbackName = channel ? '' : t(providerWords[type] ?? type)
  const changed = !channel || draft.changed

  // what the form says of where to send: what a test sends with, and a save keeps
  // (an optional secret left empty for another server is none: the one kept does not go there)
  const destination = () => ({
    name: name.trim() || fallbackName, type,
    settings: Object.fromEntries(fields.filter(f => !f.secret && !chosen(f)).map(f => [f.name, settings[f.name] ?? '']).filter(([, v]) => v !== '')),
    secrets: { ...Object.fromEntries(fields.filter(f => again(f) && from.isTyped(f.name)).map(f => [f.name, ''])), ...typed },
  })

  // point marks the fields that are wrong and goes to the first.
  function point(wrong: Record<string, string>) {
    setErrors(wrong)
    const first = fields.find(f => wrong[f.name])
    if (first) document.getElementById('channel-' + first.name)?.focus()
  }

  // complete checks the form before it is sent: what is needed is there, and is what its field takes.
  function complete(form: HTMLFormElement | null): boolean {
    const wrong: Record<string, string> = {}
    for (const f of fields) {
      const input = form?.elements.namedItem('channel-' + f.name)
      if (!(input instanceof HTMLInputElement) || input.checkValidity()) continue
      wrong[f.name] = input.validity.valueMissing ? t('Fill this in.') : f.kind === 'url' ? t(addressHelp) : input.validationMessage
    }
    const pair = eitherOf[type]
    if (pair && !pair.some(name => settings[name] || secrets[name] || !from.isTyped(name) || set.includes(name))) {
      wrong[pair[0]] = t('Fill in {one} or {other}.', { one: labelOf(pair[0]), other: labelOf(pair[1]) })
    }
    point(wrong)
    return Object.keys(wrong).length === 0
  }

  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (creating) return app.start({ domain: settings.domain || 'feishu', recipient: person.trim(), replace: replacing || undefined })
    setProblem('')
    setTest(null)
    if (!complete(e.currentTarget)) return
    if (rule) return saveRule()
    const missing = limitsProblem(t, limits)
    if (missing) return setProblem(missing)
    if (channel?.last_for?.some(who => disabled || (!every && (who === 'default' ? !isDefault : !!channel.every_monitor)))) {
      return confirm({ title: t('Save the channel {name}?', { name: channel.name }), consequence: t('Nobody will receive critical alerts.'), confirmLabel: t('Save'), run: keep })
    }
    await keep()
  }

  async function keep() {
    setBusy(true)
    try {
      const body = {
        ...destination(), vault_secrets: from.body(), default: isDefault, every_monitor: every, disabled,
        title_template: titleTemplate.trim() || undefined, body_template: bodyTemplate.trim() ? bodyTemplate : undefined,
        ...limitsBody(limits),
      }
      const saved = await draft.save((_, version) => channel
        ? api.put<Channel>('/notification-channels/' + encodeURIComponent(channel.id), { ...body, if_version: version })
        : api.post<Channel>('/notification-channels', body))
      toast(channel ? t('Channel {name} saved', { name: saved.name }) : t('Channel {name} added', { name: saved.name }))
      await onSaved()
    } catch (err) {
      // a refusal goes under the field it names, in the words that say what the field takes
      const refused = err instanceof ApiError && err.code === 'bad_input' ? refusedField(err.message, fields) : ''
      const about = refused && (fieldHelp[type + '.' + refused] ?? (fields.find(f => f.name === refused)?.kind === 'url' ? addressHelp : undefined))
      if (about) point({ [refused]: t('Not accepted. {help}', { help: t(about) }) })
      else setProblem(err instanceof ApiError && err.code === 'channel.exists' ? t('A channel with this name exists already.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  // typedRecipient is the first recipient as typed; undefined, with the fields to blame marked, when it is none.
  function typedRecipient() {
    const person = { name: recipient.name.trim(), open_id: recipient.open_id.trim() }
    const wrong = { recipient: person.name ? '' : t('Fill this in.'), open_id: !person.open_id ? t('Fill this in.') : /^ou_/.test(person.open_id) ? '' : t('{id} is not a Feishu open ID (ou_…).', { id: person.open_id }) }
    setErrors(wrong)
    if (!wrong.recipient && !wrong.open_id) return person
    document.getElementById('channel-' + (wrong.recipient ? 'recipient' : 'open_id'))?.focus()
  }

  // saveRule keeps what the notification rules send with, in the settings.
  async function saveRule() {
    const person = firstRecipient ? typedRecipient() : undefined
    if (!rules || (firstRecipient && !person)) return
    setBusy(true)
    try {
      await draft.save((_, version) => saveRuleChannel(rules, version, type, settings, typed, from, person))
      toast(channel ? t('Channel {name} saved', { name: t(rule.word) }) : t('Channel {name} added', { name: t(rule.word) }))
      await onSaved()
    } catch (err) {
      setProblem(settingsProblem(t, err))
    } finally {
      setBusy(false)
    }
  }

  // sendTest sends a test with the form as it stands, saved or not, as Uptime Kuma's Test does; a saved
  // channel's secrets stand in for those left empty. A saved channel left as it is tests itself, and is
  // recorded so.
  async function sendTest(form: HTMLFormElement | null) {
    setProblem('')
    setTest(null)
    if (!complete(form)) return
    const alone = firstRecipient && !settings.chat_id?.trim() // without a chat the test goes to the recipient too
    const person = alone ? typedRecipient() : undefined
    if (alone && !person) return
    setBusy(true)
    try {
      setTest(rule && rules
        ? await testRuleChannel(rules, type, settings, typed, person)
        : channel && !changed
          ? await api.post('/notification-channels/' + encodeURIComponent(channel.id) + '/test')
          : await api.post('/notification-channels/test', { ...destination(), id: channel?.id }))
    } catch (err) {
      setTest({ ok: false, error: errorText(err), duration_ms: 0 })
    } finally {
      setBusy(false)
    }
  }

  // checkApp asks what the Feishu app that is there still needs in Feishu.
  async function checkApp() {
    setBusy(true)
    setProblem('')
    try {
      setChecked(await api.post('/settings/alerting/feishu-app/check'))
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const replaceApp = () => confirm({
    title: t('Replace the Feishu app?'),
    consequence: [t('Cards already sent stop changing, and their buttons stop working.'), t('Other recipients need new open IDs.')].join(language === 'zh' ? '' : ' '),
    confirmLabel: t('Replace app'),
    run: () => { setChecked(undefined); setTest(null); setProblem(''); setReplacing(true); return Promise.resolve() },
  })

  const last = rule ? !!needsRecipients && !!rules && isLastRuleChannel(rules, type) : !!channel?.last_for?.length
  const remove = () => confirm({
    title: t('Remove the channel {name}?', { name: channel!.name }),
    consequence: [last && t('Nobody will receive critical alerts.'), rule ? t('Notification rules stop sending to it.') : t('Monitors stop sending to it, and notices still waiting for it are dropped.')].filter(Boolean).join(language === 'zh' ? '' : ' '),
    confirmLabel: t('Remove channel'),
    run: async () => {
      if (rule) await removeRuleChannel(rules!, type)
      else await api.del('/notification-channels/' + encodeURIComponent(channel!.id))
      toast(t('Channel {name} removed', { name: channel!.name }))
      await onSaved()
    },
  })

  // what it is told of: one of the notification rules' own, once it is there, is always theirs
  const scopes: Scope[] = channel?.rule || type === 'feishu_app' ? [] : ['all', 'default', 'named', ...(ruleTypes.includes(twins[kind]) ? ['rules' as const] : [])]
  function choose(to: Scope) {
    setType(to === 'rules' ? twins[kind] : kind) // the same service: what was typed stays
    setFields({ scope: to })
    setErrors({})
    setProblem('')
    setTest(null)
  }

  const labels: Labels<typeof v> = {
    name: t('Name'), settings: Object.fromEntries(fields.map(f => [f.name, labelOf(f.name)])), scope: [t('Used for'), s => t(scopeWords[s])], disabled: t('Disabled'),
    severities: [t('Severities'), list => list.map(s => t(severityWords[s] ?? s)).join(t(', '))], hours: [t('Hours'), list => list.map(h => h.start_time + '–' + h.end_time).join(t(', '))],
    title_template: t('Title'), body_template: t('Body'),
  }
  // what of the app that is there or being created is shown
  const steps = creating ? app.now?.steps : checked?.steps
  const foot = !creating ? undefined
    : app.connected ? (
      <>
        <button type="button" className="button" disabled={app.busy || !!app.now?.checking} onClick={() => void app.check()}>{t('Check again')}</button>
        <button type="button" className="button primary" onClick={() => void onSaved()}>{t('Done')}</button>
      </>
    ) : app.waiting ? (
      <>
        <button type="button" className="button dialog-foot-start" disabled={app.busy} onClick={() => void app.stop()}>{t('Stop creation')}</button>
        <button type="button" className="button" onClick={() => shut(onClose)}>{t('Close')}</button>
      </>
    ) : (
      <>
        {app.other && <button type="button" className="button dialog-foot-start" disabled={app.busy} onClick={() => void app.stop()}>{t('Stop creation')}</button>}
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={app.busy}>{t('Cancel')}</button>
        <button type="submit" form="channel-form" className="button primary" disabled={app.busy || !!app.other || !person.trim()}>{app.busy ? t('Asking Feishu…') : t('Create app')}</button>
      </>
    )
  return (
    <Dialog
      open
      title={channel ? channel.name : t('Add channel')}
      subtitle={rule ? undefined : channel ? t(providerWords[channel.type] ?? channel.type) + ' · ' + t('Updated {when} by {who}', { when: format.dateTime(channel.updated), who: called(channel.by) || '–' }) : undefined}
      onClose={onClose}
      footer={editable && (foot ??
        <>
          {channel && <button type="button" className="button danger dialog-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Remove channel')}</span></button>}
          <button type="button" form="channel-form" className="button" disabled={busy || from.chosen || !from.ready}
            title={from.chosen ? t('Save the channel to test an item of the vault.') : undefined} onClick={e => void sendTest(e.currentTarget.form)}>{t('Send a test')}</button>
          <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="channel-form" className="button primary" disabled={busy || !changed || !from.ready || !(name.trim() || fallbackName)}>{channel ? t('Save') : t('Add channel')}</button>
        </>
      )}
    >
      <form id="channel-form" className="ws-form" noValidate onSubmit={save}>
        {channel && idle(channel) && (
          <div className="callout callout-warning channel-unheard" role="status">
            <span>{t('No monitor uses this channel.')}</span>
            {editable && <button type="button" className="button btn-sm" disabled={busy || covering || changed} onClick={() => void cover(channel)}>{t('Cover every monitor')}</button>}
          </div>
        )}
        {creating && app.waiting && <AppPage now={app.waiting} />}
        {creating && app.connected && (
          <p className="callout callout-success" role="status">
            <Icon name="check-circle" size="xs" />{' '}{t('Feishu app connected, with {name} as a recipient.', { name: app.now?.recipient ?? '' })}
          </p>
        )}
        {creating && app.now?.checking && <p className="muted-text" role="status">{t('Checking the app…')}</p>}
        <fieldset disabled={!editable || (creating && app.busy)} className="mon-fieldset" hidden={creating && (!!app.waiting || app.connected)}>
          {!channel && (
            <Field label={t('Kind')} htmlFor="channel-type" help={type === 'feishu_app' && t('Notification rules send with it, for every monitor.')}>
              <span className="channel-kind">
                <ChannelMark type={type} />
                <select id="channel-type" value={kind} onChange={e => { setType(e.target.value); setFields({ settings: {}, ...(scope === 'rules' && { scope: first ? 'all' : 'named' }) }); setSecrets({}); setErrors({}); setProblem(''); setTest(null) }}>
                  {groupTypes([...types, ...ruleTypes.filter(x => x === 'feishu_app')], language === 'zh').map(([group, kinds]) => (
                    <optgroup key={group} label={t(group)}>
                      {kinds.map(x => <option key={x} value={x}>{t(providerWords[x] ?? x)}</option>)}
                    </optgroup>
                  ))}
                </select>
              </span>
            </Field>
          )}
          {type === 'feishu_app' && !channel && (
            <Field label={t('App')} htmlFor="channel-app">
              <select id="channel-app" value={byHand ? 'hand' : 'scan'} onChange={e => { setByHand(e.target.value === 'hand'); setErrors({}); setProblem(''); setTest(null) }}>
                <option value="scan">{t('One-click creation')}</option>
                <option value="hand">{t('Existing app')}</option>
              </select>
            </Field>
          )}
          {!rule && (
            <Field label={t('Name')} htmlFor="channel-name" help={fallbackName ? t('{name} when left empty.', { name: fallbackName }) : undefined}>
              <input id="channel-name" required={!fallbackName} maxLength={100} value={name} placeholder={fallbackName} onChange={e => setFields({ name: e.target.value })} />
            </Field>
          )}
          {fields.filter(f => !creating || f.name === 'domain').map(f => {
            const id = 'channel-' + f.name
            const need = needed(type, f, settings) || (type === 'email' && f.name === 'password' && again(f) && !!settings.username)
            const field = labelOf(f.name)
            const label = !need ? t('{field} (optional)', { field }) : f.secret && set.includes(f.name) && !again(f) ? field : t('{field} (required)', { field })
            const error = errors[f.name] || undefined
            const right = () => { if (errors[f.name]) setErrors(({ [f.name]: _, ...rest }) => rest) } // changed: no longer said to be wrong
            const about = fieldHelp[type + '.' + f.name]
            const help = about ? t(about) : undefined
            const other = given(f)
            if (other) return <GivenField key={f.name} label={field} value={other.value} error={error} />
            if (f.secret) {
              const link = channel?.links?.[f.name]
              const isSet = set.includes(f.name) && !link // one from the vault is not kept by leaving this empty
              const input = {
                id, required: need && (!isSet || again(f)) || !!link && !again(f), value: secrets[f.name] ?? '', placeholder: isSet && !again(f) ? '••••••••' : '',
                onChange: (v: string) => { right(); setSecrets(s => ({ ...s, [f.name]: v })) },
              }
              const note = again(f) ? t('The destination changed. Give its secrets again.') : isSet ? t('Set. Leave empty to keep it.') : help
              const typing = f.kind === 'url' // an address is read as it is typed, and shown to nobody once it is saved
                ? <input {...input} type="url" autoComplete="off" spellCheck={false} onChange={e => input.onChange(e.target.value)} />
                : <SecretInput {...input} />
              if (f.with) return <Field key={f.name} label={label} htmlFor={id} error={error} help={note}>{typing}</Field> // it has no item of its own
              return (
                <LinkedSecret key={type + f.name} id={id} name={f.name} label={field} typedLabel={label} types={f.items ?? (f.name === 'password' ? passwordItems : tokenItems)}
                  link={link} goes={rule ? rules?.destinations?.[f.key ?? ''] : channel?.destinations?.[f.name]} stale={moved} error={error} help={note} disabled={!editable} onChange={from.take}>
                  {typing}
                </LinkedSecret>
              )
            }
            if (f.kind === 'choice') {
              return (
                <Field key={f.name} label={label} htmlFor={id} error={error} help={help}>
                  <select id={id} value={settings[f.name] ?? f.default ?? ''} onChange={e => { setErrors({}); setSetting(f.name, e.target.value) }}>
                    {f.choices?.map(c => <option key={c} value={c}>{choiceWords[c] ? t(choiceWords[c]) : c}</option>)}
                  </select>
                </Field>
              )
            }
            if (f.kind === 'duration') {
              return (
                <Field key={f.name} label={label} htmlFor={id} error={error} help={help}>
                  <DurationInput id={id} seconds value={settings[f.name] ?? f.default ?? ''} onChange={v => { right(); setSetting(f.name, v) }} />
                </Field>
              )
            }
            return (
              <Field key={f.name} label={label} htmlFor={id} error={error} help={help}>
                <input id={id} type={f.kind === 'number' ? 'number' : f.kind === 'email' ? 'email' : f.kind === 'url' ? 'url' : 'text'} required={need}
                  value={settings[f.name] ?? ''} placeholder={f.default ?? ''} spellCheck={false} onChange={e => { right(); setSetting(f.name, e.target.value) }} />
              </Field>
            )
          })}
          {creating && (
            <Field label={t('Recipient')} htmlFor="channel-person" help={t('Whoever confirms in Feishu becomes this recipient.')}>
              <input id="channel-person" maxLength={100} value={person} list="channel-people" onChange={e => setPerson(e.target.value)} />
              <datalist id="channel-people">{(rules ? recipientNames(rules) : []).map(n => <option key={n} value={n} />)}</datalist>
            </Field>
          )}
          {firstRecipient && !creating && (
            <>
              <Field label={t('Recipient')} htmlFor="channel-recipient" error={errors.recipient || undefined} help={t('Only recipients can use the buttons on its cards.')}>
                <input id="channel-recipient" value={recipient.name} onChange={e => { setErrors({}); setRecipient({ ...recipient, name: e.target.value }) }} />
              </Field>
              <Field label={t('Feishu open ID')} htmlFor="channel-open_id" error={errors.open_id || undefined}>
                <input id="channel-open_id" className="mono-input" placeholder="ou_…" spellCheck={false} value={recipient.open_id} onChange={e => { setErrors({}); setRecipient({ ...recipient, open_id: e.target.value }) }} />
              </Field>
            </>
          )}
          {scopes.length > 0 && (
            <Field label={t('Used for')} htmlFor="channel-scope" help={rule && t('Notification rules send with it, for every monitor.')}>
              <select id="channel-scope" value={scope} onChange={e => choose(e.target.value as Scope)}>
                {scopes.map(x => <option key={x} value={x}>{t(scopeWords[x])}</option>)}
              </select>
            </Field>
          )}
          {!rule && (
            <>
              <LimitsFields value={limits} zone={zone} onChange={setFields} />
              {channel && <Check label={t('Disabled')} checked={disabled} onChange={on => setFields({ disabled: on })} />}
            </>
          )}
        </fieldset>
        {!rule && (
          <Fold title={t('Message templates')} open={!!(titleTemplate || bodyTemplate)}>
            <fieldset disabled={!editable} className="mon-fieldset">
              <MessageTemplates title={titleTemplate} body={bodyTemplate} onTitle={text => setFields({ title_template: text })} onBody={text => setFields({ body_template: text })} preview={editable} />
            </fieldset>
          </Fold>
        )}
        {channel && type === 'feishu_app' && !creating && editable && (
          <div className="channel-app">
            <button type="button" className="button btn-sm" disabled={busy || changed} onClick={() => void checkApp()}>{t('Check setup')}</button>
            <button type="button" className="button btn-sm" disabled={busy || changed} onClick={replaceApp}>{t('Replace app')}</button>
          </div>
        )}
        {creating && app.other && <p className="callout callout-warning" role="status">{t('{who} is creating a Feishu app.', { who: app.other })}</p>}
        {creating && app.problem && <p className="operation-error" role="alert">{app.problem}</p>}
        {steps && <AppSteps steps={steps} />}
        {channel?.last_error && <p className="operation-error">{t('Last delivery failed: {error}', { error: channel.last_error })}</p>}
        {channel?.actions_error && <p className="operation-error">{t('Presses in the chat are not received: {error}', { error: channel.actions_error })}</p>}
        {test && (
          <p ref={outcome} className={test.ok ? 'callout callout-success' : 'operation-error'} role="status">
            <Icon name={test.ok ? 'check-circle' : 'circle-alert'} size="xs" />{' '}
            {test.ok ? t('Test sent in {ms} ms.', { ms: test.duration_ms }) : t('Test failed: {error}', { error: say(test.error ?? '') })}
          </p>
        )}
        <FormProblem draft={draft} labels={labels} error={problem} />
      </form>
      {confirmDialog}
    </Dialog>
  )
}

// groupTypes sorts the kinds of channel the server offers in the picker, Mainland China's first for whoever reads Chinese.
function groupTypes(types: string[], chinese: boolean): [string, string[]][] {
  const china = (g: { label: string }) => (g.label === 'Mainland China' ? 0 : 1)
  const groups = chinese ? [...channelGroups].sort((a, b) => china(a) - china(b)) : channelGroups
  const out: [string, string[]][] = groups.map(g => [g.label, g.kinds.filter(k => types.includes(k))])
  const known = new Set(channelGroups.flatMap(g => g.kinds))
  out.push([msg('Other'), types.filter(k => !known.has(k))])
  return out.filter(([, kinds]) => kinds.length > 0)
}
