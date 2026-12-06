// Notification channels: where alerts go besides the people on call (Slack, Telegram, e-mail, a signed
// webhook and the rest). A table page whose rows open a drawer with the provider's own fields; secrets
// are written, never shown again (a channel says which are set). Test sends a message at once, with the
// form as it stands, before it is saved. A channel may word its messages itself (a title and a body
// template), previewed as they are typed. REST: /notification-channels (with the providers and their
// fields), /notification-channels/test (a form) and /{id}/test (a saved channel as it is),
// /notification-channels/preview.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, Menu, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { Check } from './monitor-form'

type ProviderField = { name: string; secret?: boolean; required?: boolean; kind?: string; choices?: string[]; default?: string }

type Channel = {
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
  created: string
  updated: string
  by?: string
}

type ChannelList = { channels: Channel[]; providers: Record<string, ProviderField[]>; types: string[] }

const providerWords: Record<string, string> = {
  webhook: msg('Webhook (signed JSON)'),
  slack: msg('Slack'),
  discord: msg('Discord'),
  telegram: msg('Telegram'),
  teams: msg('Microsoft Teams'),
  email: msg('E-mail (SMTP)'),
  feishu: msg('Feishu group bot'),
  dingtalk: msg('DingTalk'),
  wecom: msg('WeCom'),
  pushover: msg('Pushover'),
  bark: msg('Bark'),
  ntfy: msg('ntfy'),
  gotify: msg('Gotify'),
  matrix: msg('Matrix'),
  google_chat: msg('Google Chat'),
  mattermost: msg('Mattermost'),
  rocket_chat: msg('Rocket.Chat'),
  pagerduty: msg('PagerDuty'),
  opsgenie: msg('Opsgenie'),
  signal: msg('Signal (signal-cli-rest-api)'),
  pushbullet: msg('Pushbullet'),
  twilio: msg('Twilio SMS'),
  serverchan: msg('ServerChan'),
  pushplus: msg('PushPlus'),
  pushdeer: msg('PushDeer'),
  home_assistant: msg('Home Assistant'),
  splunk_oncall: msg('Splunk On-Call (VictorOps)'),
  line: msg('LINE'),
  zulip: msg('Zulip'),
  webex: msg('Webex'),
  flock: msg('Flock'),
  kook: msg('KOOK'),
  pushsafer: msg('Pushsafer'),
  gorush: msg('gorush'),
  threema: msg('Threema'),
  grafana_oncall: msg('Grafana OnCall'),
  goalert: msg('GoAlert'),
  pagertree: msg('PagerTree'),
  signl4: msg('SIGNL4'),
  squadcast: msg('Squadcast'),
  alerta: msg('Alerta'),
  stackfield: msg('Stackfield'),
  bitrix24: msg('Bitrix24'),
  mailgun: msg('Mailgun'),
  sendgrid: msg('SendGrid'),
  resend: msg('Resend'),
  brevo: msg('Brevo'),
  techulus_push: msg('Techulus Push'),
  apprise_api: msg('Apprise API'),
  onebot: msg('OneBot (QQ)'),
  whapi: msg('Whapi.Cloud (WhatsApp)'),
  waha: msg('WAHA (WhatsApp HTTP API)'),
  keep: msg('Keep'),
  sevenio: msg('seven.io SMS'),
  '46elks': msg('46elks SMS'),
  octopush: msg('Octopush SMS'),
  smsc: msg('SMSC'),
  smseagle: msg('SMSEagle'),
}

// fieldWords label a provider's fields by name; a provider's own word for one, keyed type.name, comes first.
const fieldWords: Record<string, string> = {
  url: msg('URL'),
  signing_secret: msg('Signing secret'),
  webhook_url: msg('Webhook URL'),
  bot_token: msg('Bot token'),
  chat_id: msg('Chat ID'),
  api_url: msg('API address'),
  host: msg('SMTP server'),
  port: msg('Port'),
  security: msg('Security'),
  username: msg('User'),
  password: msg('Password'),
  from: msg('From'),
  to: msg('To'),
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
  'mattermost.username': msg('Username'),
  'twilio.from': msg('Sender number'),
  'twilio.to': msg('Recipient number'),
  'line.to': msg('User, group or room ID'),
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
  dialog_id: msg('Chat or user ID'),
  config_key: msg('Configuration key'),
  urls: msg('Apprise URLs'),
  tag: msg('Tags'),
  message_type: msg('Message type'),
  target_id: msg('QQ or group number'),
  session: msg('Session'),
  'sevenio.from': msg('Sender name or number'),
  '46elks.from': msg('Sender name or number'),
  '46elks.to': msg('Recipient number'),
  '46elks.username': msg('API username'),
  '46elks.password': msg('API password'),
  'whapi.to': msg('Recipient'),
}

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
  'home_assistant.service': msg('The notify action to call, such as mobile_app_my_phone.'),
  'splunk_oncall.rest_url': msg('The REST endpoint URL from Splunk On-Call, with your routing key in place of $routing_key.'),
  'feishu.webhook_url': msg('A Lark custom bot’s webhook works too.'),
  'zulip.bot_email': msg('The email address of a Zulip bot, such as alerts-bot@example.zulipchat.com.'),
  'zulip.channel': msg('The channel to post to. Leave it empty to send a direct message to the recipients.'),
  'zulip.topic': msg('Each monitor’s own topic when left empty.'),
  'zulip.recipients': msg('Comma-separated email addresses of Zulip users, for a direct message in place of a channel.'),
  'webex.room_id': msg('The ID of a space the bot is in.'),
  'kook.channel_id': msg('The ID of a text channel the bot may post in.'),
  'pushsafer.private_key': msg('Your Pushsafer private key, or an alias key.'),
  'pushsafer.device': msg('A device ID, a device group ID (gs…), or a for all your devices.'),
  'gorush.device_tokens': msg('Comma-separated device tokens of the app your gorush server pushes to.'),
  'gorush.topic': msg('For iOS: the app’s bundle ID, the APNs topic.'),
  'threema.from': msg('Your Threema Gateway ID in basic mode, beginning with *.'),
  'threema.secret': msg('The API secret of your Gateway ID.'),
  'grafana_oncall.webhook_url': msg('The URL of a Formatted Webhook integration in Grafana OnCall or Grafana IRM.'),
  'goalert.integration_url': msg('The URL of a Generic API integration key on a GoAlert service, with its token.'),
  'pagertree.integration_url': msg('The URL of a Webhook integration in PagerTree.'),
  'signl4.webhook_url': msg('Your team’s webhook: https://connect.signl4.com/webhook/ and your team secret.'),
  'squadcast.webhook_url': msg('The webhook URL of an Incident Webhook alert source in Squadcast.'),
  'alerta.api_url': msg('The address of Alerta’s API, such as https://alerta.example.com/api.'),
  'alerta.environment': msg('One of the environments your Alerta server allows.'),
  'mailgun.api_key': msg('A Mailgun API key, or a sending key of the domain.'),
  'mailgun.domain': msg('Your sending domain in Mailgun, such as mg.example.com.'),
  'mailgun.from': msg('An address of a sender the service has verified, such as Beacon <alerts@example.com>.'),
  'mailgun.to': msg('Comma-separated addresses.'),
  'mailgun.region': msg('Where your Mailgun account is: us, or eu for the European region.'),
  'sendgrid.from': msg('An address of a sender the service has verified, such as Beacon <alerts@example.com>.'),
  'sendgrid.to': msg('Comma-separated addresses.'),
  'sendgrid.region': msg('us, or eu for a SendGrid subuser in the European region.'),
  'resend.from': msg('An address of a sender the service has verified, such as Beacon <alerts@example.com>.'),
  'resend.to': msg('Comma-separated addresses.'),
  'brevo.from': msg('An address of a sender the service has verified, such as Beacon <alerts@example.com>.'),
  'brevo.to': msg('Comma-separated addresses.'),
  'sevenio.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'sevenio.from': msg('Up to 11 letters and digits, or a phone number; the account’s own when left empty.'),
  '46elks.from': msg('A name of 3 to 11 letters and digits beginning with a letter, or a phone number such as +46700000000.'),
  '46elks.to': msg('One phone number with its country code, such as +46700000000.'),
  'octopush.api_login': msg('The email address you sign in to Octopush with.'),
  'octopush.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'octopush.sender': msg('3 to 11 letters and digits, where the operator allows it.'),
  'smsc.server_url': msg('smsc.ru, or your country’s SMSC site, such as https://smsc.kz.'),
  'smsc.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'smsc.sender': msg('A sender name registered in your SMSC account.'),
  'smseagle.server_url': msg('The address of your SMSEagle device.'),
  'smseagle.access_token': msg('An API access token made on the device, allowed to send SMS.'),
  'smseagle.to': msg('Comma-separated phone numbers, such as +15551234567.'),
  'techulus_push.api_key': msg('An account or team API key from Techulus Push.'),
  'techulus_push.channel': msg('Letters, digits and hyphens; the feed when left empty.'),
  'stackfield.webhook_url': msg('The URL of a Chat Message webhook, from a room’s integrations.'),
  'bitrix24.webhook_url': msg('An inbound webhook’s URL with the im scope, such as https://example.bitrix24.com/rest/1/abc123/.'),
  'bitrix24.dialog_id': msg('chat and a group chat’s number, such as chat42, or a user’s number for a personal chat.'),
  'apprise_api.server_url': msg('The address of your Apprise API server.'),
  'apprise_api.config_key': msg('The key of a configuration saved on the server. Leave it empty to give Apprise URLs instead.'),
  'apprise_api.urls': msg('Apprise URLs to notify without a saved configuration, such as tgram://bottoken/ChatID.'),
  'apprise_api.tag': msg('Only the URLs with these tags: a comma for any of them, a space for all.'),
  'apprise_api.username': msg('When the server asks you to sign in.'),
  'keep.api_url': msg('Keep’s API: https://api.keephq.dev, or your own Keep backend.'),
  'keep.api_key': msg('A Keep API key with the write:alert scope.'),
  'onebot.server_url': msg('The HTTP address of your OneBot v11 server, such as http://127.0.0.1:5700.'),
  'onebot.access_token': msg('The access token your OneBot server is set up with, if any.'),
  'whapi.token': msg('The API token of your Whapi.Cloud channel.'),
  'whapi.to': msg('A phone number with its country code and without +, or a chat ID ending in @s.whatsapp.net or @g.us.'),
  'waha.server_url': msg('The address of your WAHA server.'),
  'waha.api_key': msg('Your WAHA server’s API key (WAHA_API_KEY).'),
  'waha.chat_id': msg('A chat ID such as 15551234567@c.us, or a group’s, ending in @g.us.'),
}

export function NotificationsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const me = useMe()
  const canWrite = useCan('config:write') && me.kind !== 'agent'
  const list = useResource<ChannelList>('/notification-channels', { interval: 30_000 })
  const [adding, setAdding] = useState(false)
  const close = () => navigate(href('/notifications'))
  const open = selected ? list.data?.channels.find(c => c.id === selected) : undefined

  const columns: Column<Channel>[] = [
    {
      key: 'name', header: t('Name'), primary: true, value: c => c.name + ' ' + c.type,
      render: c => (
        <span className="mon-alert-title">
          <strong>{c.name}</strong>
          <small className="muted-text">{t(providerWords[c.type] ?? c.type)}</small>
        </span>
      ),
    },
    {
      key: 'state', header: t('State'), sortable: false, searchable: false,
      render: c => (
        <span className="tag-list">
          {c.default && <Tag name={t('Default')} color="var(--accent)" />}
          {c.disabled && <Tag name={t('Off')} />}
          {c.quiet && <Tag name={t('Quiet while the old setting is in force')} color="var(--warning)" />}
          {c.pending > 0 && <Tag name={t('{count} waiting', { count: c.pending })} color="var(--warning)" />}
          {c.last_error && <Tag name={t('Last delivery failed')} color="var(--danger)" />}
        </span>
      ),
    },
    { key: 'monitors', header: t('Monitors'), width: '110px', value: c => c.monitors },
    {
      key: 'updated', header: t('Updated'), width: '150px', value: c => c.updated, phone: false,
      render: c => <time dateTime={c.updated} title={format.dateTime(c.updated)}>{format.relative(c.updated)}</time>,
    },
  ]

  const add = canWrite && (
    <button type="button" className="button primary" onClick={() => setAdding(true)}>
      <Icon name="plus" size="xs" />
      <span>{t('Add channel')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Notification channels')} subtitle={t('Where alerts go besides the people on call: chat, e-mail, push and webhooks.')} actions={add} />
      <DataTable
        label={t('Notification channels')}
        rows={list.data?.channels}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={c => c.id}
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search channels')}
        onRowClick={c => navigate(href('/notifications/' + encodeURIComponent(c.id)))}
        activeKey={selected}
        empty={
          <EmptyState icon="bell" title={t('No notification channels yet')} action={add}>
            {t('Add a channel to tell a chat, an inbox or a phone when a monitor goes down and when it recovers.')}
          </EmptyState>
        }
      />
      {adding && list.data && (
        <ChannelDrawer providers={list.data.providers} types={list.data.types} editable onClose={() => setAdding(false)}
          onSaved={async c => { setAdding(false); await list.reload(); navigate(href('/notifications/' + encodeURIComponent(c.id))) }} />
      )}
      {selected && list.data && (open
        ? <ChannelDrawer key={open.id} channel={open} providers={list.data.providers} types={list.data.types} editable={canWrite} onClose={close}
          onSaved={async () => { await list.reload() }} onDeleted={async () => { close(); await list.reload() }} />
        : (
          <Drawer open title={selected} onClose={close}>
            <EmptyState icon="search" title={t('There is no channel {id}.', { id: selected })}>{t('It may have been removed.')}</EmptyState>
          </Drawer>
        ))}
    </div>
  )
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
  const [open, setOpen] = useState(!!(title || body))
  const [preview, setPreview] = useState<Preview | null>(null)
  const [problem, setProblem] = useState('')
  useEffect(() => {
    if (!open || !canPreview) return
    let gone = false
    const timer = setTimeout(() => {
      api.post<Preview>('/notification-channels/preview', { title_template: title, body_template: body })
        .then(p => { if (!gone) { setPreview(p); setProblem('') } })
        .catch(err => { if (!gone) { setPreview(null); setProblem(errorText(err)) } })
    }, 400)
    return () => { gone = true; clearTimeout(timer) }
  }, [open, canPreview, title, body])
  if (!open) {
    return (
      <button type="button" className="button btn-sm channel-templates-open" onClick={() => setOpen(true)}>
        <Icon name="edit" size="xs" /><span>{t('Word the messages yourself')}</span>
      </button>
    )
  }
  return (
    <div className="channel-templates" role="group" aria-labelledby="channel-templates-title">
      <h3 className="mon-section-title" id="channel-templates-title">{t('Message templates')}</h3>
      <p className="muted-text">
        {t('Used for firing, recovery and reminders; Beacon’s own words when left empty. Placeholders:')}{' '}
        {placeholders.map((p, i) => <span key={p}>{i > 0 && ' '}<code>{'{' + p + '}'}</code></span>)}
      </p>
      <Field label={t('Title')} htmlFor="channel-title-template">
        <input id="channel-title-template" className="mono" maxLength={300} spellCheck={false} value={title} placeholder="[{status}] {monitor}"
          onChange={e => onTitle(e.target.value)} />
      </Field>
      <Field label={t('Message body')} htmlFor="channel-body-template"
        help={t('A Go template: {{if eq .Event "resolved"}}…{{end}} chooses, and upper, lower, trim and default change a value. Put {url} where the link goes.')}>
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

function ChannelDrawer({ channel, providers, types, editable, onClose, onSaved, onDeleted }: {
  channel?: Channel
  providers: Record<string, ProviderField[]>
  types: string[]
  editable: boolean
  onClose: () => void
  onSaved: (c: Channel) => void | Promise<void>
  onDeleted?: () => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const [type, setType] = useState(channel?.type ?? 'slack')
  const [name, setName] = useState(channel?.name ?? '')
  const [settings, setSettings] = useState<Record<string, string>>(channel?.settings ?? {})
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const [isDefault, setDefault] = useState(channel?.default ?? false)
  const [disabled, setDisabled] = useState(channel?.disabled ?? false)
  const [applyAll, setApplyAll] = useState(false)
  const [titleTemplate, setTitleTemplate] = useState(channel?.title_template ?? '')
  const [bodyTemplate, setBodyTemplate] = useState(channel?.body_template ?? '')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [test, setTest] = useState<{ ok: boolean; error?: string; duration_ms: number } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const fields = providers[type] ?? []
  const set = channel?.secrets_set ?? []
  // a new channel is named after its kind unless named otherwise
  const fallbackName = channel ? '' : t(providerWords[type] ?? type)
  const changed = !channel || name !== channel.name || isDefault !== channel.default || disabled !== channel.disabled || applyAll
    || Object.keys(secrets).length > 0 || JSON.stringify(settings) !== JSON.stringify(channel.settings)
    || titleTemplate !== (channel.title_template ?? '') || bodyTemplate !== (channel.body_template ?? '')

  // what the form says of where to send: what a test sends with, and a save keeps
  const destination = () => ({
    name: name.trim() || fallbackName, type,
    settings: Object.fromEntries(fields.filter(f => !f.secret).map(f => [f.name, settings[f.name] ?? '']).filter(([, v]) => v !== '')),
    secrets,
  })

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const body = {
        ...destination(), default: isDefault, disabled, apply_to_all: applyAll || undefined,
        title_template: titleTemplate.trim() || undefined, body_template: bodyTemplate.trim() ? bodyTemplate : undefined,
      }
      const saved = channel
        ? await api.put<Channel>('/notification-channels/' + encodeURIComponent(channel.id), body)
        : await api.post<Channel>('/notification-channels', body)
      toast(channel ? t('Channel {name} saved', { name: saved.name }) : t('Channel {name} added', { name: saved.name }))
      setSecrets({})
      setApplyAll(false)
      await onSaved(saved)
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'channel.exists' ? t('A channel with this name exists already.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  // sendTest sends a test with the form as it stands, saved or not, as Uptime Kuma's Test does; a saved
  // channel's secrets stand in for those left empty. A saved channel left as it is tests itself, and is
  // recorded so.
  async function sendTest(form: HTMLFormElement | null) {
    if (form && !form.reportValidity()) return
    setBusy(true)
    setTest(null)
    try {
      setTest(channel && !changed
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
      toast(t('The older setting is cleared; this channel sends from now on.'))
      await onSaved(channel)
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  const remove = () => confirm({
    title: t('Remove the channel {name}?', { name: channel!.name }),
    consequence: t('Monitors stop sending to it, and notices still waiting for it are dropped.'),
    confirmLabel: t('Remove channel'),
    run: async () => {
      await api.del('/notification-channels/' + encodeURIComponent(channel!.id))
      toast(t('Channel {name} removed', { name: channel!.name }))
      await onDeleted?.()
    },
  })

  return (
    <Drawer
      open
      title={channel ? channel.name : t('Add channel')}
      subtitle={channel ? t('Updated {when} by {who}', { when: format.dateTime(channel.updated), who: channel.by || '–' }) : undefined}
      onClose={onClose}
      footer={editable && (
        <>
          {channel && <span className="drawer-foot-start"><Menu items={[{ label: t('Remove channel'), icon: 'trash', danger: true, onSelect: remove }]} /></span>}
          <button type="button" form="channel-form" className="button" disabled={busy} onClick={e => void sendTest(e.currentTarget.form)}>{t('Send a test')}</button>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="channel-form" className="button primary" disabled={busy || !changed || !(name.trim() || fallbackName)}>{channel ? t('Save') : t('Add channel')}</button>
        </>
      )}
    >
      <form id="channel-form" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable} className="mon-fieldset">
          {!channel && (
            <Field label={t('Kind')} htmlFor="channel-type">
              <select id="channel-type" value={type} onChange={e => { setType(e.target.value); setSettings({}); setSecrets({}) }}>
                {groupTypes(types).map(([group, kinds]) => (
                  <optgroup key={group} label={t(group)}>
                    {kinds.map(x => <option key={x} value={x}>{t(providerWords[x] ?? x)}</option>)}
                  </optgroup>
                ))}
              </select>
            </Field>
          )}
          <Field label={t('Name')} htmlFor="channel-name" help={fallbackName ? t('{name} when left empty.', { name: fallbackName }) : undefined}>
            <input id="channel-name" required={!fallbackName} maxLength={100} value={name} placeholder={fallbackName} onChange={e => setName(e.target.value)} />
          </Field>
          {fields.map(f => {
            const id = 'channel-' + f.name
            const label = t(fieldWords[type + '.' + f.name] ?? fieldWords[f.name] ?? f.name) + (f.required ? '' : ' ' + t('(optional)'))
            const about = fieldHelp[type + '.' + f.name]
            const help = about ? t(about) : undefined
            if (f.secret) {
              const isSet = set.includes(f.name)
              return (
                <Field key={f.name} label={label} htmlFor={id} help={isSet ? t('Set. Leave empty to keep it.') : help}>
                  <SecretInput id={id} required={f.required && !isSet} value={secrets[f.name] ?? ''}
                    placeholder={isSet ? '••••••••' : ''} onChange={v => setSecrets(s => ({ ...s, [f.name]: v }))} />
                </Field>
              )
            }
            if (f.kind === 'choice') {
              return (
                <Field key={f.name} label={label} htmlFor={id} help={help}>
                  <select id={id} value={settings[f.name] ?? f.default ?? ''} onChange={e => setSettings(s => ({ ...s, [f.name]: e.target.value }))}>
                    {f.choices?.map(c => <option key={c} value={c}>{c}</option>)}
                  </select>
                </Field>
              )
            }
            return (
              <Field key={f.name} label={label} htmlFor={id} help={help}>
                <input id={id} type={f.kind === 'number' ? 'number' : f.kind === 'email' ? 'email' : f.kind === 'url' ? 'url' : 'text'} required={f.required}
                  value={settings[f.name] ?? ''} placeholder={f.default ?? ''} spellCheck={false} onChange={e => setSettings(s => ({ ...s, [f.name]: e.target.value }))} />
              </Field>
            )
          })}
          <Check label={t('Default: new monitors use this channel')} checked={isDefault} onChange={setDefault} />
          <Check label={t('Add it to every monitor now')} checked={applyAll} onChange={setApplyAll} />
          {channel && <Check label={t('Off: send nothing')} checked={disabled} onChange={setDisabled} />}
          <MessageTemplates title={titleTemplate} body={bodyTemplate} onTitle={setTitleTemplate} onBody={setBodyTemplate} preview={editable} />
        </fieldset>
        {channel?.quiet && (
          <div className="callout callout-warning">
            <p>{t('This channel came from the older notification setting. It stays quiet while that setting is in force; clear the setting to let this channel send.')}</p>
            {editable && <button type="button" className="button btn-sm" disabled={busy} onClick={() => void clearOld()}>{t('Clear the older setting')}</button>}
          </div>
        )}
        {channel?.last_error && <p className="operation-error">{t('Last delivery failed: {error}', { error: channel.last_error })}</p>}
        {test && (
          <p className={test.ok ? 'callout callout-success' : 'operation-error'} role="status">
            <Icon name={test.ok ? 'check-circle' : 'circle-alert'} size="xs" />{' '}
            {test.ok ? t('Test sent in {ms} ms.', { ms: test.duration_ms }) : t('Test failed: {error}', { error: test.error ?? '' })}
          </p>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
      {confirmDialog}
    </Drawer>
  )
}

// SecretInput is a secret field: hidden as it is typed, and shown on asking, so that a long URL or token
// can be checked before it is saved. What was saved is never sent back, so only what is typed shows.
function SecretInput({ id, value, required, placeholder, onChange }: {
  id: string
  value: string
  required?: boolean
  placeholder?: string
  onChange: (v: string) => void
}) {
  const { t } = useI18n()
  const [shown, setShown] = useState(false)
  return (
    <span className="secret-input">
      <input id={id} type={shown && value ? 'text' : 'password'} autoComplete="new-password" spellCheck={false} required={required} value={value}
        placeholder={placeholder} onChange={e => onChange(e.target.value)} />
      {value && (
        <button type="button" className="icon-button" aria-label={shown ? t('Hide') : t('Show')} aria-pressed={shown} onClick={() => setShown(!shown)}>
          <Icon name={shown ? 'eye-off' : 'eye'} size="xs" />
        </button>
      )}
    </span>
  )
}

// channelGroups sort the kinds of channel in the picker, as Uptime Kuma groups its notification types; a
// kind the server offers that is in none is listed under Other.
const channelGroups: [string, string[]][] = [
  [msg('Webhook and email'), ['webhook', 'email']],
  [msg('Email services'), ['mailgun', 'sendgrid', 'resend', 'brevo']],
  [msg('Team chat'), ['slack', 'discord', 'teams', 'google_chat', 'mattermost', 'rocket_chat', 'zulip', 'webex', 'flock', 'stackfield', 'bitrix24', 'matrix']],
  [msg('Messengers'), ['telegram', 'signal', 'line', 'threema', 'kook', 'onebot', 'whapi', 'waha']],
  [msg('Mainland China'), ['feishu', 'dingtalk', 'wecom', 'serverchan', 'pushplus', 'pushdeer']],
  [msg('Push to phones and homes'), ['pushover', 'pushbullet', 'pushsafer', 'bark', 'ntfy', 'gotify', 'gorush', 'techulus_push', 'apprise_api', 'home_assistant']],
  [msg('Incident and on-call tools'), ['pagerduty', 'opsgenie', 'splunk_oncall', 'grafana_oncall', 'goalert', 'pagertree', 'signl4', 'squadcast', 'alerta', 'keep']],
  [msg('SMS'), ['twilio', 'sevenio', '46elks', 'octopush', 'smsc', 'smseagle']],
]

function groupTypes(types: string[]): [string, string[]][] {
  const out: [string, string[]][] = channelGroups.map(([g, kinds]) => [g, kinds.filter(k => types.includes(k))])
  const known = new Set(channelGroups.flatMap(([, kinds]) => kinds))
  out.push([msg('Other'), types.filter(k => !known.has(k))])
  return out.filter(([, kinds]) => kinds.length > 0)
}
