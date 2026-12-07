// The alerting section's lists: the people on call (feishu.on_call, saved with the section's form), and
// the hooks that wake agents (agents, each saved on its own with its signing secret in
// secrets.agent_secrets, through PATCH /settings/alerting and if_version). A hook's secret is write-only:
// the section says only whether one is set (configured_agent_secrets). POST /agent-hooks/{name}/test
// tries a saved hook with a signed test call.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, Menu, Mono, Tag, copyText, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'

type T = (text: string, vars?: Record<string, string | number>) => string

// ---- The people on call

// OnCaller is a person on call: known to the Feishu app by their open ID, and to the Telegram and Slack
// channels that accept actions from the chat by their user ID there.
export type OnCaller = { open_id: string; name: string; telegram_id?: string; slack_id?: string }

// cleanOnCaller is a person on call as the form saves them: every field trimmed.
export function cleanOnCaller(p: OnCaller): OnCaller {
  return { open_id: p.open_id.trim(), name: p.name.trim(), telegram_id: (p.telegram_id ?? '').trim(), slack_id: (p.slack_id ?? '').trim() }
}

// onCallProblems checks the people on call as the API does: each has a name and at least one of an open
// ID (ou_…), a Telegram user ID (digits) and a Slack member ID (U… or W…), none twice, and the Feishu
// app needs at least one with an open ID.
export function onCallProblems(t: T, people: OnCaller[], appSet: boolean): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  for (const raw of people) {
    const p = cleanOnCaller(raw)
    const ids: [string, string, RegExp, string][] = [
      ['feishu', p.open_id, /^ou_/, msg('{id} is not a Feishu open ID (ou_…).')],
      ['telegram', p.telegram_id ?? '', /^[1-9][0-9]{0,19}$/, msg('{id} is not a Telegram user ID (digits).')],
      ['slack', p.slack_id ?? '', /^[UW][A-Z0-9]{2,20}$/, msg('{id} is not a Slack member ID (U… or W…).')],
    ]
    const any = ids.find(([, id]) => id)?.[1]
    if (!any) out.push(t('{name} needs a Feishu open ID, a Telegram user ID or a Slack member ID.', { name: p.name || '–' }))
    for (const [chat, id, re, wrong] of ids) {
      if (!id) continue
      if (!re.test(id)) out.push(t(wrong, { id }))
      else if (seen.has(chat + ':' + id)) out.push(t('{id} is listed twice.', { id }))
      seen.add(chat + ':' + id)
    }
    if (!p.name) out.push(t('{id} needs a name.', { id: any || '–' }))
  }
  if (appSet && !people.some(p => p.open_id.trim())) out.push(t('The Feishu app needs at least one person on call: only they may act on its cards.'))
  return out
}

export function OnCallPeople({ id, value, onChange, disabled }: { id: string; value: OnCaller[]; onChange: (v: OnCaller[]) => void; disabled: boolean }) {
  const { t } = useI18n()
  const set = (i: number, p: Partial<OnCaller>) => onChange(value.map((x, j) => (j === i ? { ...x, ...p } : x)))
  return (
    <div className="oncall-people" id={id}>
      {value.length === 0 && <p className="field-help">{t('Nobody yet.')}</p>}
      {value.map((p, i) => (
        <div key={i} className="oncall-person">
          <input aria-label={t('Name')} placeholder={t('Name')} value={p.name} disabled={disabled} onChange={e => set(i, { name: e.target.value })} />
          <input aria-label={t('Feishu open ID')} placeholder="ou_…" className="mono-input" spellCheck={false} value={p.open_id} disabled={disabled}
            onChange={e => set(i, { open_id: e.target.value })} />
          <input aria-label={t('Telegram user ID')} placeholder={t('Telegram user ID')} className="mono-input" spellCheck={false} inputMode="numeric"
            value={p.telegram_id ?? ''} disabled={disabled} onChange={e => set(i, { telegram_id: e.target.value })} />
          <input aria-label={t('Slack member ID')} placeholder={t('Slack member ID')} className="mono-input" spellCheck={false} value={p.slack_id ?? ''}
            disabled={disabled} onChange={e => set(i, { slack_id: e.target.value })} />
          {!disabled && (
            <button type="button" className="icon-btn" aria-label={t('Remove {name}', { name: p.name || p.open_id || p.telegram_id || p.slack_id || '–' })} onClick={() => onChange(value.filter((_, j) => j !== i))}>
              <Icon name="x" size="sm" />
            </button>
          )}
        </div>
      ))}
      {!disabled && (
        <button type="button" className="button btn-sm" onClick={() => onChange([...value, { open_id: '', name: '' }])}>
          <Icon name="plus" size="xs" /><span>{t('Add person')}</span>
        </button>
      )}
    </div>
  )
}

// ---- The hooks that wake agents

export type Hook = {
  name: string
  kind: 'webhook' | 'github'
  severities?: string[]
  service?: string
  resolved?: boolean
  resolved_after?: string
  reporter?: string
  url?: string
  repository?: string
  workflow?: string
  ref?: string
  api?: string
}

export type HookSecret = { has_secret: boolean; header_names?: string[] }

type HookTest = { ok: boolean; status?: number; error?: string; duration_ms: number; kind?: string }

const severities = ['critical', 'warning', 'info']
const severityLabel: Record<string, string> = { critical: msg('Critical'), warning: msg('Warning'), info: msg('Info') }

export function AgentHooks({ version, hooks, secrets, canSave, reload }: {
  version: number
  hooks: Hook[]
  secrets: Record<string, HookSecret>
  canSave: boolean
  reload: () => Promise<unknown>
}) {
  const { t } = useI18n()
  const [open, setOpen] = useState<string | null>(null) // a hook's name, or adding (a colon is in no name)
  const adding = open === 'new:'
  const current = hooks.find(h => h.name === open)
  const columns: Column<Hook>[] = [
    { key: 'name', header: t('Name'), primary: true, width: '180px', render: h => <span className="hook-target">{h.name}</span> },
    { key: 'kind', header: t('Kind'), width: '130px', value: h => h.kind, render: h => (h.kind === 'github' ? t('GitHub workflow') : t('Webhook')) },
    {
      key: 'target', header: t('Calls'), value: h => (h.kind === 'github' ? (h.repository ?? '') + ' ' + (h.workflow ?? '') : h.url ?? ''),
      render: h => <span className="hook-target">{h.kind === 'github' ? (h.repository ?? '') + ' · ' + (h.workflow ?? '') : h.url}</span>,
    },
    {
      key: 'wakes', header: t('Wakes for'), sortable: false, value: h => (h.severities ?? []).join(' ') + ' ' + (h.service ?? ''),
      render: h => (
        <span className="tag-list">
          {(h.severities ?? ['critical']).map(s => <Tag key={s} name={t(severityLabel[s] ?? s)} />)}
          {h.service && <Tag name={t('Service')} value={h.service} />}
          {h.resolved && <Tag name={t('Also on recovery')} />}
        </span>
      ),
    },
    { key: 'reporter', header: t('Reporter'), value: h => h.reporter ?? '', render: h => (h.reporter ? <Mono>{h.reporter}</Mono> : '–') },
    {
      key: 'secret', header: t('Secret'), width: '110px', value: h => (secrets[h.name]?.has_secret ? 1 : 0),
      render: h => (secrets[h.name]?.has_secret
        ? t('Set')
        : secrets[h.name]?.header_names?.length ? t('Headers: {names}', { names: secrets[h.name].header_names!.join(', ') }) : <span className="hook-unset">{t('Not set')}</span>),
    },
  ]
  const add = canSave && (
    <button type="button" className="button primary btn-sm" onClick={() => setOpen('new:')}>
      <Icon name="plus" size="xs" /><span>{t('Add hook')}</span>
    </button>
  )
  return (
    <section className="settings-section" id="agent-hooks">
      <h2>{t('Agent hooks')}</h2>
      <p className="field-help">{t('When a new alert fires, a hook wakes the agent you choose: a signed webhook to a receiver such as beacon-oncall, or a GitHub workflow. Each saves at once.')}</p>
      <DataTable
        label={t('Agent hooks')}
        rows={hooks}
        columns={columns}
        rowKey={h => h.name}
        search={false}
        pageSize={0}
        actions={add}
        onRowClick={h => setOpen(h.name)}
        activeKey={current?.name}
        empty={<EmptyState icon="bot" title={t('No agent hooks yet')} action={add}>{t('Add a hook to wake an agent when a critical alert fires.')}</EmptyState>}
      />
      {(adding || current) && (
        <HookDrawer
          key={(open ?? '') + ':' + version} // afresh after each save, from what Beacon saved
          hook={current}
          hooks={hooks}
          version={version}
          secret={current ? secrets[current.name] : undefined}
          editable={canSave}
          onClose={() => setOpen(null)}
          onSaved={async name => { await reload(); setOpen(name) }}
          onDeleted={async () => { setOpen(null); await reload() }}
        />
      )}
    </section>
  )
}

// newSecret is 32 random bytes as 43 URL-safe characters.
function newSecret(): string {
  const b = new Uint8Array(32)
  crypto.getRandomValues(b)
  return btoa(String.fromCharCode(...b)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

// hookErrors puts each line of the API's settings.invalid answer under the field of this hook it is
// about (agents.NAME.url …, agents.NAME: "x" is not a severity …), and the rest above the form.
function hookErrors(message: string, name: string): { field: Record<string, string>; rest: string[] } {
  const field: Record<string, string> = {}
  const rest: string[] = []
  const own = 'agents.' + name
  const put = (k: string, line: string) => {
    if (!k) rest.push(line)
    else field[k] = field[k] ? field[k] + '\n' + line : line
  }
  for (const line of message.split('\n').map(l => l.trim()).filter(Boolean)) {
    if (line.startsWith(own + '.')) put(line.slice(own.length + 1).match(/^[a-z_]+/)?.[0] ?? '', line)
    else if (line.startsWith(own + ':')) put(/severity/.test(line) ? 'severities' : /secret|headers/.test(line) ? 'secret' : '', line)
    else if (/^agents\[\d+\]: name/.test(line) || line === own + ' is listed twice') put('name', line)
    else if (line.startsWith('secrets.agent_secrets.')) put('secret', line)
    else rest.push(line)
  }
  return { field, rest }
}

function HookDrawer({ hook, hooks, version, secret, editable, onClose, onSaved, onDeleted }: {
  hook?: Hook
  hooks: Hook[]
  version: number
  secret?: HookSecret
  editable: boolean
  onClose: () => void
  onSaved: (name: string) => void | Promise<void>
  onDeleted: () => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const me = useMe()
  const [form, setForm] = useState<Hook>(hook ?? { name: '', kind: 'webhook', severities: ['critical'], resolved: true })
  const [newValue, setNewValue] = useState('')
  const [generated, setGenerated] = useState('')
  const [busy, setBusy] = useState(false)
  const [errors, setErrors] = useState<{ field: Record<string, string>; rest: string[] }>({ field: {}, rest: [] })
  const [test, setTest] = useState<HookTest | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const set = (p: Partial<Hook>) => setForm(f => ({ ...f, ...p }))
  const github = form.kind === 'github'
  const changed = !hook || newValue !== '' || JSON.stringify(form) !== JSON.stringify(hook)
  const secretSet = secret?.has_secret ?? false
  const docs = me.links.docs.replace(/\/$/, '') + '/self-hosting/install#prepare-a-first-wake-on-the-centre'

  // patch saves the hooks as list, with this hook's new secret when one was typed.
  async function patch(list: Hook[], withSecret: string) {
    await api.patch('/settings/alerting', {
      if_version: version,
      settings: { agents: list },
      secrets: withSecret ? { agent_secrets: { [form.name]: { secret: withSecret } } } : undefined,
    })
  }

  function problem(err: unknown) {
    if (err instanceof ApiError && err.code === 'settings.conflict') {
      setErrors({ field: {}, rest: [t('Someone changed the settings meanwhile; reload to see their change, then make yours again.')] })
    } else if (err instanceof ApiError && err.code === 'settings.invalid') {
      setErrors(hookErrors(err.message, form.name))
    } else {
      setErrors({ field: {}, rest: [errorText(err)] })
    }
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setErrors({ field: {}, rest: [] })
    setTest(null)
    const next: Hook = { ...form, name: form.name.trim(), service: form.service?.trim() || undefined, reporter: form.reporter?.trim() || undefined }
    if (github) delete next.url
    else { delete next.repository; delete next.workflow; delete next.ref; delete next.api }
    const list = hook ? hooks.map(h => (h.name === hook.name ? next : h)) : [...hooks, next]
    try {
      await patch(list, newValue.trim())
      toast(hook ? t('Hook {name} saved', { name: next.name }) : t('Hook {name} added', { name: next.name }))
      setNewValue('')
      await onSaved(next.name)
    } catch (err) {
      problem(err)
    } finally {
      setBusy(false)
    }
  }

  async function sendTest() {
    if (!hook) return
    setBusy(true)
    setTest(null)
    try {
      setTest(await api.post<HookTest>('/agent-hooks/' + encodeURIComponent(hook.name) + '/test'))
    } catch (err) {
      setTest({ ok: false, error: errorText(err), duration_ms: 0 })
    } finally {
      setBusy(false)
    }
  }

  const remove = () => confirm({
    title: t('Remove the hook {name}?', { name: hook!.name }),
    consequence: t('New alerts no longer wake this agent, and its secret is deleted.'),
    confirmLabel: t('Remove hook'),
    run: async () => {
      try {
        await patch(hooks.filter(h => h.name !== hook!.name), '')
      } catch (err) {
        throw new Error(err instanceof ApiError && err.code === 'settings.conflict' ? t('Someone changed the settings meanwhile; reload to see their change, then make yours again.') : errorText(err))
      }
      toast(t('Hook {name} removed', { name: hook!.name }))
      await onDeleted()
    },
  })

  const fe = errors.field
  return (
    <Drawer
      open
      title={hook ? hook.name : t('Add hook')}
      subtitle={hook ? (github ? t('GitHub workflow') : t('Webhook')) : t('Wake an agent when an alert fires.')}
      onClose={onClose}
      footer={editable && (
        <>
          {hook && <span className="drawer-foot-start"><Menu items={[{ label: t('Remove hook'), icon: 'trash', danger: true, onSelect: remove }]} /></span>}
          {hook && <button type="button" className="button" disabled={busy || changed} onClick={() => void sendTest()}>{t('Send a test')}</button>}
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="hook-form" className="button primary" disabled={busy || !changed || !form.name.trim()}>{hook ? t('Save') : t('Add hook')}</button>
        </>
      )}
    >
      <form id="hook-form" className="ws-form" onSubmit={save}>
        {test && (
          <div className={test.ok ? 'callout' : 'operation-error'} role="status">
            <p>
              {test.ok
                ? (github
                  ? t('GitHub let the token read the workflow (HTTP {status}); no run was started.', { status: test.status ?? 0 })
                  : t('The receiver answered HTTP {status} in {ms}: the address and the signing secret work.', { status: test.status ?? 0, ms: format.duration(test.duration_ms) }))
                : t('Test failed: {error}', { error: test.error ?? '' })}
            </p>
            {!test.ok && test.status === 401 && !github && <p>{t('A signed receiver answering 401 usually means its secret differs from this one.')}</p>}
          </div>
        )}
        {errors.rest.map((r, i) => <p key={i} className="operation-error" role="alert">{r}</p>)}
        <fieldset disabled={!editable} className="mon-fieldset">
          <Field label={t('Name')} htmlFor="hook-name" error={fe.name} help={hook ? undefined : t('Lower case letters, digits, dots, dashes and underscores. The receiver sees it as hook.')}>
            <input id="hook-name" required readOnly={!!hook} pattern="[a-z0-9][a-z0-9._\-]{0,62}" spellCheck={false} className="mono-input" value={form.name}
              onChange={e => set({ name: e.target.value })} />
          </Field>
          {!hook && (
            <Field label={t('Kind')} htmlFor="hook-kind">
              <select id="hook-kind" value={form.kind} onChange={e => { set({ kind: e.target.value as Hook['kind'] }); setNewValue(''); setGenerated('') }}>
                <option value="webhook">{t('Webhook')}</option>
                <option value="github">{t('GitHub workflow')}</option>
              </select>
            </Field>
          )}
          {github
            ? (
              <>
                <Field label={t('Repository')} htmlFor="hook-repository" error={fe.repository}>
                  <input id="hook-repository" required spellCheck={false} placeholder="owner/name" value={form.repository ?? ''} onChange={e => set({ repository: e.target.value })} />
                </Field>
                <Field label={t('Workflow')} htmlFor="hook-workflow" error={fe.workflow} help={t('Its file name, such as oncall.yml, or its id.')}>
                  <input id="hook-workflow" required spellCheck={false} value={form.workflow ?? ''} onChange={e => set({ workflow: e.target.value })} />
                </Field>
                <Field label={t('Branch') + ' ' + t('(optional)')} htmlFor="hook-ref" error={fe.ref}>
                  <input id="hook-ref" spellCheck={false} placeholder="main" value={form.ref ?? ''} onChange={e => set({ ref: e.target.value })} />
                </Field>
              </>
            )
            : (
              <Field label={t('URL')} htmlFor="hook-url" error={fe.url} help={t('Where Beacon POSTs the signed JSON payload.')}>
                <input id="hook-url" type="url" required spellCheck={false} placeholder="https://agents.example.com/hooks/beacon" value={form.url ?? ''} onChange={e => set({ url: e.target.value })} />
              </Field>
            )}
          <Field label={github ? t('GitHub token') : t('Signing secret')} htmlFor="hook-secret" error={fe.secret}
            help={secretSet
              ? t('Set. Leave empty to keep it; type or generate a new one to replace it.')
              : github ? t('A token that may dispatch the workflow.') : t('At least 24 characters. The receiver checks X-Beacon-Signature with the same secret.')}>
            <div className="hook-secret">
              <input id="hook-secret" type="password" autoComplete="new-password" required={!secretSet && !(secret?.header_names?.length)} placeholder={secretSet ? '••••••••' : ''}
                value={newValue} onChange={e => { setNewValue(e.target.value); setGenerated('') }} />
              {!github && (
                <button type="button" className="button btn-sm" onClick={() => { const s = newSecret(); setNewValue(s); setGenerated(s) }}>
                  <Icon name="wand" size="xs" /><span>{t('Generate')}</span>
                </button>
              )}
            </div>
          </Field>
          {generated && (
            <div className="callout callout-warning hook-generated" role="status">
              <p>{t('Shown once. Put it in the receiver\'s secret file before saving; Beacon will not show it again.')}</p>
              <Mono copy={v => void copyText(v, t('Secret copied'), true)}>{generated}</Mono>
            </div>
          )}
          <Field label={t('Wakes for')} error={fe.severities}>
            <div className="hook-severities">
              {severities.map(s => (
                <label key={s} className="checkbox-row">
                  <input type="checkbox" checked={(form.severities ?? []).includes(s)}
                    onChange={e => set({ severities: e.target.checked ? [...(form.severities ?? []), s] : (form.severities ?? []).filter(x => x !== s) })} />
                  <span>{t(severityLabel[s])}</span>
                </label>
              ))}
            </div>
          </Field>
          <Field label={t('Services') + ' ' + t('(optional)')} htmlFor="hook-service" error={fe.service}
            help={t('A regular expression over the whole service label, such as ^drill$. Empty wakes it for every service.')}>
            <input id="hook-service" className="mono-input" spellCheck={false} value={form.service ?? ''} onChange={e => set({ service: e.target.value })} />
          </Field>
          <label className="checkbox-row">
            <input type="checkbox" checked={form.resolved ?? false} onChange={e => set({ resolved: e.target.checked })} />
            <span>{t('Also call it when the alert resolves')}</span>
          </label>
          {form.resolved && (
            <Field label={t('Wait before the recovery call')} htmlFor="hook-resolved-after" error={fe.resolved_after}
              help={t('So the agent\'s earlier run can leave its closing note first: 0s to 5m.')}>
              <input id="hook-resolved-after" className="mono-input" placeholder="1m" value={form.resolved_after ?? ''} onChange={e => set({ resolved_after: e.target.value || undefined })} />
            </Field>
          )}
          <Field label={t('Reporter') + ' ' + t('(optional)')} htmlFor="hook-reporter" error={fe.reporter}
            help={t('agent:NAME or token:NAME, with alerts:report, that may report when the programme starts and how it exits.')}>
            <input id="hook-reporter" className="mono-input" spellCheck={false} placeholder="agent:oncall" value={form.reporter ?? ''} onChange={e => set({ reporter: e.target.value })} />
          </Field>
        </fieldset>
        {hook && !github && (
          <p className="field-help">
            {t('A test sends a signed call whose event is test, about no alert; beacon-oncall answers it without running anything.')}{' '}
            <a href={docs} target="_blank" rel="noopener noreferrer">{t('Before the first drill, check the receiver with beacon-oncall check.')}</a>
          </p>
        )}
      </form>
      {confirmDialog}
    </Drawer>
  )
}
