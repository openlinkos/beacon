// Notification channels: everything alerts go out by. A list whose rows open one's settings in a dialog, with the
// provider's own fields; secrets are written, never shown again (a channel says which are set). Test sends a message
// at once, with the form as it stands, before it is saved. A channel may word its messages itself (a title and a body
// template), previewed as they are typed. REST: /notification-channels (with the providers and their fields),
// /notification-channels/test (a form) and /{id}/test (a saved channel as it is), /notification-channels/preview.
// What the notification rules send with (the Feishu app, its group bot, Pushover, Bark) is among them
// (rule-channels.ts).
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, say, useResource } from '../../lib/api'
import { sameDestination, sameMailServer } from '../../lib/destination'
import { msg, useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Dialog, DurationInput, EmptyState, Field, Fold, FormProblem, PageHeader, SecretInput, Tag, toast, useConfirm, useDraft, useOpen } from '../../ui'
import type { Column, Labels } from '../../ui'
import type { Section } from '../platform/settings-form'
import { LimitsFields, limitsBody, limitsOf, limitsProblem, limitsText } from './channel-limits'
import type { ChannelHours } from './channel-limits'
import { idle } from './channel-use'
import { Check } from './monitor-form'
import { hasFeishuRecipient, isLastRuleChannel, removeRuleChannel, ruleChannels, ruleChannelsOf, saveRuleChannel, settingsProblem, testRuleChannel } from './rule-channels'
import { ChannelMark, channelGroups, providerWords, RowName, severityWords } from './shared'

export type ProviderField = {
  name: string; secret?: boolean; required?: boolean; kind?: string; choices?: string[]; default?: string
  signs?: boolean // a secret that only signs what is sent
  server?: boolean // a choice between servers
}

export type Channel = {
  id: string
  name: string
  type: string
  settings: Record<string, string>
  secrets_set: string[] | null
  default: boolean
  disabled: boolean
  replaces_setting?: string
  quiet?: boolean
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

// fieldWords label a provider's fields by name; a provider's own word for one, keyed type.name, comes first.
const fieldWords: Record<string, string> = {
  url: msg('URL'),
  signing_secret: msg('Signing secret'),
  webhook_url: msg('Webhook URL'),
  bot_token: msg('Bot token'),
  chat_id: msg('Chat ID'),
  actions: msg('Actions from the chat'),
  'slack.app_token': msg('App-level token'),
  api_url: msg('API address'),
  host: msg('SMTP server'),
  port: msg('Port'),
  security: msg('Security'),
  username: msg('Username'),
  password: msg('Password'),
  from: msg('Sender'),
  to: msg('Recipients'),
  sign_secret: msg('Signing secret'),
  user_key: msg('User key'),
  app_token: msg('Application token'),
  priority: msg('Priority'),
  device_url: msg('Device URL'),
  server_url: msg('Server address'),
  topic: msg('Topic'),
  token: msg('Access token'),
  homeserver_url: msg('Homeserver address'),
  room_id: msg('Room ID'),
  access_token: msg('Access token'),
  channel: msg('Channel'),
  routing_key: msg('Integration key'),
  region: msg('Region'),
  api_key: msg('API key'),
  number: msg('Sender number'),
  recipients: msg('Recipients'),
  account_sid: msg('Account SID'),
  auth_token: msg('Auth token'),
  send_key: msg('SendKey'),
  push_key: msg('Push key'),
  service: msg('Notify action'),
  rest_url: msg('REST endpoint URL'),
  channel_access_token: msg('Channel access token'),
  'twilio.from': msg('Sender number'),
  'twilio.to': msg('Recipient number'),
  'line.to': msg('Recipient'),
  integration_url: msg('Integration URL'),
  environment: msg('Environment'),
  private_key: msg('Private key'),
  device: msg('Device'),
  device_tokens: msg('Device tokens'),
  platform: msg('Platform'),
  site_url: msg('Site address'),
  bot_email: msg('Bot email'),
  channel_id: msg('Channel ID'),
  secret: msg('API secret'),
  'gorush.topic': msg('Bundle ID'),
  'threema.from': msg('Gateway ID'),
  'threema.to': msg('Recipient’s Threema ID'),
  domain: msg('Sending domain'),
  api_login: msg('Account email'),
  sender: msg('Sender name'),
  sms_type: msg('SMS type'),
  login: msg('Login name'),
  dialog_id: msg('Chat ID'),
  config_key: msg('Configuration key'),
  urls: msg('Apprise URLs'),
  tag: msg('Tags'),
  message_type: msg('Message type'),
  target_id: msg('Recipient'),
  session: msg('Session'),
  'sevenio.from': msg('Sender'),
  '46elks.from': msg('Sender'),
  '46elks.to': msg('Recipient number'),
  '46elks.username': msg('API username'),
  '46elks.password': msg('API password'),
  'whapi.to': msg('Recipient'),
  'feishu_app.domain': msg('Feishu edition'),
  'feishu_app.chat_id': msg('Alert chat ID'),
  app_id: msg('App ID'),
  app_secret: msg('App secret'),
  retry: msg('Repeats every'),
  expire: msg('Stops after'),
}

// choiceWords say a choice whose value is not its name.
const choiceWords: Record<string, string> = { on: msg('On'), off: msg('Off'), feishu: msg('Feishu'), lark: msg('Lark') }

// fieldHelp says more of a provider's field, keyed type.name.
const fieldHelp: Record<string, string> = {
  'email.to': msg('Comma-separated addresses.'),
  'mattermost.channel': msg('The webhook’s own channel when left empty.'),
  'pagerduty.routing_key': msg('The integration key of an Events API v2 integration on a PagerDuty service.'),
  'opsgenie.api_key': msg('The key of an API integration in Opsgenie, not an account’s API key.'),
  'signal.recipients': msg('Comma-separated phone numbers or group IDs.'),
  'twilio.from': msg('A phone number of your Twilio account, such as +15551234567.'),
  'serverchan.send_key': msg('A ServerChan Turbo SendKey, beginning with SCT.'),
  'home_assistant.access_token': msg('A long-lived access token, made on your Home Assistant profile.'),
  'home_assistant.service': msg('Such as mobile_app_my_phone.'),
  'splunk_oncall.rest_url': msg('With your routing key in place of $routing_key.'),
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
    { key: 'monitors', header: t('Monitors'), width: '110px', align: 'end', phone: false, searchable: false, value: c => (c.rule && !c.unused ? Infinity : c.monitors), render: c => (c.rule && !c.unused ? t('All') : c.monitors) },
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

// useCover has a channel hear of every monitor, those added later as well.
function useCover(done: () => unknown) {
  const { t } = useI18n()
  const [covering, setCovering] = useState(false)
  async function cover(c: Channel) {
    setCovering(true)
    try {
      await api.put('/notification-channels/' + encodeURIComponent(c.id), {
        name: c.name, type: c.type, settings: c.settings, default: true, disabled: c.disabled, apply_to_all: true, title_template: c.title_template,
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
  if (c.quiet) return <span className="pill-status warning">{t('Old setting in force')}</span>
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

const addressHelp = msg('An http:// or https:// address, without credentials or a fragment.')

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
  const [type, setType] = useState(channel?.type ?? 'slack')
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [applyAll, setApplyAll] = useState(first)
  const draft = useDraft({
    name: channel?.name ?? '', settings: channel?.settings ?? {}, default: channel?.default ?? first, disabled: channel?.disabled ?? false,
    title_template: channel?.title_template ?? '', body_template: channel?.body_template ?? '', ...limitsOf(channel),
  }, channel ? channel.version : ruleChannels[type] && rules?.version, applyAll !== first || Object.keys(secrets).length > 0)
  const { value: v, set: setFields } = draft
  const { name, settings, default: isDefault, disabled, title_template: titleTemplate, body_template: bodyTemplate } = v
  const limits = { severities: v.severities, hours: v.hours }
  const setSetting = (name: string, value: string) => setFields(now => ({ ...now, settings: { ...now.settings, [name]: value } }))
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [errors, setErrors] = useState<Record<string, string>>({}) // by field
  const [test, setTest] = useState<{ ok: boolean; error?: string; duration_ms: number } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const { cover, covering } = useCover(onSaved)
  const rule = ruleChannels[type]
  const fields: ProviderField[] = rule?.fields ?? providers[type] ?? []
  const set = channel?.secrets_set ?? []
  const moved = !!channel && goesElsewhere(type, fields, channel.settings, settings)
  const again = (f: ProviderField) => moved && !!f.secret && !f.signs && set.includes(f.name)
  const labelOf = (name: string) => t(fieldWords[type + '.' + name] ?? fieldWords[name] ?? name)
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
    settings: Object.fromEntries(fields.filter(f => !f.secret).map(f => [f.name, settings[f.name] ?? '']).filter(([, v]) => v !== '')),
    secrets: { ...Object.fromEntries(fields.filter(again).map(f => [f.name, ''])), ...secrets },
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
      wrong[f.name] = input.validity.valueMissing ? t('Fill this in.') : input.validationMessage
    }
    const pair = eitherOf[type]
    if (pair && !pair.some(name => settings[name] || secrets[name] || set.includes(name))) {
      wrong[pair[0]] = t('Fill in {one} or {other}.', { one: labelOf(pair[0]), other: labelOf(pair[1]) })
    }
    point(wrong)
    return Object.keys(wrong).length === 0
  }

  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setProblem('')
    setTest(null)
    if (!complete(e.currentTarget)) return
    if (rule) return saveRule()
    const missing = limitsProblem(t, limits)
    if (missing) return setProblem(missing)
    if ((disabled && channel?.last_for?.length) || (!isDefault && channel?.last_for?.includes('default'))) {
      return confirm({ title: t('Save the channel {name}?', { name: channel.name }), consequence: t('Nobody will receive critical alerts.'), confirmLabel: t('Save'), run: keep })
    }
    await keep()
  }

  async function keep() {
    setBusy(true)
    try {
      const body = {
        ...destination(), default: isDefault, disabled, apply_to_all: applyAll || undefined,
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

  // saveRule keeps what the notification rules send with, in the settings.
  async function saveRule() {
    if (!rules) return
    if (type === 'feishu_app' && !hasFeishuRecipient(rules)) return setProblem(t('Add a recipient with a Feishu open ID on Notification rules first.'))
    setBusy(true)
    try {
      await draft.save((_, version) => saveRuleChannel(version, type, settings, secrets))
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
    setBusy(true)
    try {
      setTest(rule
        ? await testRuleChannel(type, settings, secrets)
        : channel && !changed
          ? await api.post('/notification-channels/' + encodeURIComponent(channel.id) + '/test')
          : await api.post('/notification-channels/test', { ...destination(), id: channel?.id }))
    } catch (err) {
      setTest({ ok: false, error: errorText(err), duration_ms: 0 })
    } finally {
      setBusy(false)
    }
  }

  // clearOld clears the older setting this channel replaces, so that the channel sends from now on.
  async function clearOld() {
    if (!channel?.replaces_setting) return
    setBusy(true)
    try {
      const current = await api.get<{ version: number }>('/settings/alerting')
      const secrets: Record<string, string> = channel.replaces_setting === 'slack'
        ? { slack_webhook_url: '' }
        : { notification_webhook_url: '', notification_webhook_secret: '' }
      await api.patch('/settings/alerting', { if_version: current.version, secrets })
      toast(t('Old setting cleared'))
      await onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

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

  const labels: Labels<typeof v> = {
    name: t('Name'), settings: Object.fromEntries(fields.map(f => [f.name, labelOf(f.name)])), default: t('Default for new monitors'), disabled: t('Disabled'),
    severities: [t('Severities'), list => list.map(s => t(severityWords[s] ?? s)).join(t(', '))], hours: [t('Hours'), list => list.map(h => h.start_time + '–' + h.end_time).join(t(', '))],
    title_template: t('Title'), body_template: t('Body'),
  }
  return (
    <Dialog
      open
      title={channel ? channel.name : t('Add channel')}
      subtitle={rule ? undefined : channel ? t(providerWords[channel.type] ?? channel.type) + ' · ' + t('Updated {when} by {who}', { when: format.dateTime(channel.updated), who: channel.by || '–' }) : undefined}
      onClose={onClose}
      footer={editable && (
        <>
          {channel && <button type="button" className="button danger dialog-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Remove channel')}</span></button>}
          <button type="button" form="channel-form" className="button" disabled={busy} onClick={e => void sendTest(e.currentTarget.form)}>{t('Send a test')}</button>
          <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="channel-form" className="button primary" disabled={busy || !changed || !(name.trim() || fallbackName)}>{channel ? t('Save') : t('Add channel')}</button>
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
        <fieldset disabled={!editable} className="mon-fieldset">
          {!channel && (
            <Field label={t('Kind')} htmlFor="channel-type" help={rule && t('Notification rules send with it, for every monitor.')}>
              <span className="channel-kind">
                <ChannelMark type={type} />
                <select id="channel-type" value={type} onChange={e => { setType(e.target.value); setFields({ settings: {} }); setSecrets({}); setErrors({}); setProblem(''); setTest(null) }}>
                  {ruleTypes.length > 0 && (
                    <optgroup label={t('Notification rules')}>
                      {ruleTypes.map(x => <option key={x} value={x}>{t(ruleChannels[x].word)}</option>)}
                    </optgroup>
                  )}
                  {groupTypes(types).map(([group, kinds]) => (
                    <optgroup key={group} label={t(group)}>
                      {kinds.map(x => <option key={x} value={x}>{t(providerWords[x] ?? x)}</option>)}
                    </optgroup>
                  ))}
                </select>
              </span>
            </Field>
          )}
          {!rule && (
            <Field label={t('Name')} htmlFor="channel-name" help={fallbackName ? t('{name} when left empty.', { name: fallbackName }) : undefined}>
              <input id="channel-name" required={!fallbackName} maxLength={100} value={name} placeholder={fallbackName} onChange={e => setFields({ name: e.target.value })} />
            </Field>
          )}
          {fields.map(f => {
            const id = 'channel-' + f.name
            const need = needed(type, f, settings) || (type === 'email' && f.name === 'password' && again(f) && !!settings.username)
            const field = labelOf(f.name)
            const label = !need ? t('{field} (optional)', { field }) : f.secret && set.includes(f.name) && !again(f) ? field : t('{field} (required)', { field })
            const error = errors[f.name] || undefined
            const right = () => { if (errors[f.name]) setErrors(({ [f.name]: _, ...rest }) => rest) } // changed: no longer said to be wrong
            const about = fieldHelp[type + '.' + f.name]
            const help = about ? t(about) : undefined
            if (f.secret) {
              const isSet = set.includes(f.name)
              return (
                <Field key={f.name} label={label} htmlFor={id} error={error} help={again(f) ? t('The destination changed. Give its secrets again.') : isSet ? t('Set. Leave empty to keep it.') : help}>
                  <SecretInput id={id} required={need && (!isSet || again(f))} value={secrets[f.name] ?? ''}
                    placeholder={isSet && !again(f) ? '••••••••' : ''} onChange={v => { right(); setSecrets(s => ({ ...s, [f.name]: v })) }} />
                </Field>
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
          {!rule && (
            <>
              <LimitsFields value={limits} zone={zone} onChange={setFields} />
              <Check label={t('Default for new monitors')} checked={isDefault} onChange={on => setFields({ default: on })} />
              <Check label={t('Add to every monitor')} checked={applyAll} onChange={setApplyAll} />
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
        {channel?.quiet && (
          <div className="callout callout-warning">
            <p>{t('This channel stays quiet until the old setting is cleared.')}</p>
            {editable && <button type="button" className="button btn-sm" disabled={busy} onClick={() => void clearOld()}>{t('Clear old setting')}</button>}
          </div>
        )}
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

// groupTypes sorts the kinds of channel the server offers in the picker.
function groupTypes(types: string[]): [string, string[]][] {
  const out: [string, string[]][] = channelGroups.map(g => [g.label, g.kinds.filter(k => types.includes(k))])
  const known = new Set(channelGroups.flatMap(g => g.kinds))
  out.push([msg('Other'), types.filter(k => !known.has(k))])
  return out.filter(([, kinds]) => kinds.length > 0)
}
