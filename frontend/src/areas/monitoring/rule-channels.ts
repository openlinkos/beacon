// The channels that notification rules send with: the Feishu app, its group bot, Pushover and Bark. There is one of
// each, for the alerts of every monitor. They are listed, added and changed with the other channels, in the same form,
// where a kind that monitors send with too is one kind, and what it is told of is a choice (twins);
// while Beacon keeps them in the settings' alerting section (GET and PATCH /settings/alerting, with if_version, and
// POST /settings/alerting/test).
import { api, ApiError, errorText, say } from '../../lib/api'
import { durationMillis } from '../../lib/duration'
import { msg } from '../../lib/i18n'
import { passwordItems, tokenItems } from '../vault/linked-secrets'
import type { Section } from '../platform/settings-form'
import type { SecretSources } from '../vault/linked-secrets'
import type { Channel, ProviderField } from './notifications'

type T = (text: string, vars?: Record<string, string | number>) => string

// A field stands in the section under path, or among its secrets under key.
type RuleField = ProviderField & { path?: string; key?: string }

type Policy = { channel?: string; buzz?: string; pushover?: string; bark?: string }

type RuleChannel = {
  word: string
  set: string // the configured_secrets flag that says it is there
  fields: RuleField[]
  uses: (p: Policy) => boolean // whether the rule for alerts of a severity sends with it
  leave: (p: Policy, others: { bot: boolean }) => Policy // that rule once the channel is gone
}

const waits = (d?: string) => (durationMillis(d ?? '') ?? 0) > 0
const chats = (p: Policy) => p.channel === 'app' || p.channel === 'webhook'

export const ruleChannels: Record<string, RuleChannel> = {
  feishu_app: {
    word: msg('Feishu app'), set: 'feishu_app',
    fields: [
      { name: 'app_id', key: 'feishu_app_id', secret: true, required: true, with: 'app_secret' },
      { name: 'app_secret', key: 'feishu_app_secret', secret: true, required: true, items: [...passwordItems, ...tokenItems] },
      { name: 'domain', path: 'feishu.domain', kind: 'choice', server: true, required: true, choices: ['feishu', 'lark'], default: 'feishu' },
      { name: 'chat_id', path: 'feishu.chat_id' },
    ],
    uses: p => p.channel === 'app',
    leave: (p, others) => (p.channel === 'app' ? { ...p, channel: others.bot ? 'webhook' : 'none', buzz: '0s' } : p),
  },
  // the group bot takes over from the app when the app cannot deliver, and Pushover from both
  feishu_bot: {
    word: msg('Feishu group bot'), set: 'feishu_group_bot',
    fields: [
      { name: 'webhook_url', key: 'feishu_webhook_url', secret: true, required: true, kind: 'url' },
      { name: 'sign_secret', key: 'feishu_webhook_secret', secret: true },
    ],
    uses: chats,
    leave: p => (p.channel === 'webhook' ? { ...p, channel: 'none' } : p),
  },
  pushover_rule: {
    word: msg('Pushover'), set: 'pushover',
    fields: [
      { name: 'user_key', key: 'pushover_user_key', secret: true, required: true },
      { name: 'app_token', key: 'pushover_token', secret: true, required: true },
      { name: 'retry', path: 'pushover.retry', kind: 'duration', default: '1m', required: true },
      { name: 'expire', path: 'pushover.expire', kind: 'duration', default: '3h', required: true },
    ],
    uses: p => waits(p.pushover) || chats(p),
    leave: p => ({ ...p, pushover: '0s' }),
  },
  bark_rule: {
    word: msg('Bark'), set: 'bark',
    fields: [{ name: 'device_url', key: 'bark_url', secret: true, required: true, kind: 'url' }],
    uses: p => waits(p.bark),
    leave: p => ({ ...p, bark: '0s' }),
  },
}

// twins are the kinds that monitors send with, each by the notification rules' channel of the same service.
export const twins: Record<string, string> = { feishu: 'feishu_bot', pushover: 'pushover_rule', bark: 'bark_rule' }

function read(settings: Record<string, unknown>, path: string): string {
  const v = path.split('.').reduce<unknown>((o, k) => (o as Record<string, unknown> | undefined)?.[k], settings)
  return typeof v === 'string' ? v : ''
}

const policies = (s: Section) => (s.settings.escalation as Record<string, Policy> | null | undefined) ?? {}

function isSet(s: Section, f: RuleField, rule: RuleChannel): boolean {
  if (f.name === 'sign_secret') return s.configured_secrets?.feishu_group_bot_secret ?? false
  return s.configured_secrets?.[rule.set] ?? false
}

// ruleChannelsOf are those that are set up, as the list of channels has the others.
export function ruleChannelsOf(s: Section, t: T): Channel[] {
  return Object.entries(ruleChannels).filter(([, rule]) => s.configured_secrets?.[rule.set]).map(([id, rule]) => ({
    id, type: id, name: t(rule.word), rule: true, unused: !Object.values(policies(s)).some(rule.uses),
    settings: Object.fromEntries(rule.fields.flatMap(f => (f.path ? [[f.name, read(s.settings, f.path)]] : []))),
    secrets_set: rule.fields.filter(f => f.key && isSet(s, f, rule)).map(f => f.name),
    links: Object.fromEntries(rule.fields.flatMap(f => (f.key && s.links?.[f.key] ? [[f.name, s.links[f.key]]] : []))),
    default: false, disabled: false, monitors: 0, pending: 0, created: '', updated: '', version: s.version,
  }))
}

// isLastRuleChannel reports whether the notification rules tell nobody of a critical alert once the channel is gone.
export function isLastRuleChannel(s: Section, type: string): boolean {
  const critical = policies(s).critical
  if (!critical || !ruleChannels[type].uses(critical)) return false
  const rest = ruleChannels[type].leave(critical, { bot: type !== 'feishu_bot' && (s.configured_secrets?.feishu_group_bot ?? false) })
  return !Object.entries(ruleChannels).some(([id, r]) => id !== type && s.configured_secrets?.[r.set] && r.uses(rest))
}

// recipientNames are the recipients there are, by name.
export function recipientNames(s: Section): string[] {
  return (s.settings.feishu as { on_call?: { name?: string }[] | null } | undefined)?.on_call?.flatMap(p => p.name || []) ?? []
}

// hasFeishuRecipient reports whether an alert's card in Feishu has anybody who may act on it.
export function hasFeishuRecipient(s: Section): boolean {
  const people = (s.settings.feishu as { on_call?: { open_id?: string }[] | null } | undefined)?.on_call
  return people?.some(p => p.open_id) ?? false
}

// ruleForm is what the form says, as the settings take it.
function ruleForm(type: string, settings: Record<string, string>, secrets: Record<string, string>) {
  const patch: Record<string, Record<string, string>> = {}
  const sealed: Record<string, string> = {}
  for (const f of ruleChannels[type].fields) {
    if (f.key) {
      if (secrets[f.name]) sealed[f.key] = secrets[f.name]
      continue
    }
    const [group, name] = f.path!.split('.')
    patch[group] = { ...patch[group], [name]: settings[f.name] ?? f.default ?? '' }
  }
  return { settings: patch, secrets: sealed }
}

type Recipient = { name: string; open_id: string }

// withRecipient adds the first recipient in Feishu to a form.
function withRecipient(s: Section, form: ReturnType<typeof ruleForm>, recipient?: Recipient) {
  const people = (s.settings.feishu as { on_call?: object[] | null } | undefined)?.on_call ?? []
  if (recipient) Object.assign(form.settings.feishu, { on_call: [...people, recipient] })
  return form
}

// saveRuleChannel keeps what the form says, with the secrets that come from the vault; what is left empty of the others
// stays as it is. The Feishu app needs somebody who may act on its cards: recipient is the first, saved with it.
export async function saveRuleChannel(s: Section, version: number | undefined, type: string, settings: Record<string, string>, secrets: Record<string, string>, from: SecretSources, recipient?: Recipient): Promise<void> {
  const form = withRecipient(s, ruleForm(type, settings, secrets), recipient)
  const keyOf = (name: string) => ruleChannels[type].fields.find(f => f.name === name)?.key ?? name
  await api.patch('/settings/alerting', { if_version: version, ...form, vault_secrets: from.body(keyOf) })
}

// testRuleChannel sends a test with the form as it stands, and keeps nothing.
export function testRuleChannel<Result>(s: Section, type: string, settings: Record<string, string>, secrets: Record<string, string>, recipient?: Recipient): Promise<Result> {
  return api.post<Result>('/settings/alerting/test', { channel: ruleChannels[type].set, ...withRecipient(s, ruleForm(type, settings, secrets), recipient) })
}

// removeRuleChannel clears what the channel sends with, and takes it out of the rules that name it.
export async function removeRuleChannel(s: Section, type: string): Promise<void> {
  const rule = ruleChannels[type]
  const secrets = Object.fromEntries(rule.fields.flatMap(f => (f.key ? [[f.key, '']] : [])))
  const others = { bot: type !== 'feishu_bot' && (s.configured_secrets?.feishu_group_bot ?? false) }
  try {
    // rules nobody has changed follow what is set up by themselves
    await api.patch('/settings/alerting', { if_version: s.version, secrets })
  } catch (err) {
    if (!(err instanceof ApiError) || err.code !== 'settings.invalid') throw err
    const escalation = Object.fromEntries(Object.entries(policies(s)).map(([severity, p]) => [severity, rule.leave(p, others)]))
    await api.patch('/settings/alerting', { if_version: s.version, settings: { escalation }, secrets })
  }
}

// settingsProblem is why the settings were not saved, in the reader's words.
export function settingsProblem(t: T, err: unknown): string {
  if (err instanceof ApiError && err.code === 'settings.invalid') return err.message.split('\n').map(say).join('\n')
  return errorText(err)
}
