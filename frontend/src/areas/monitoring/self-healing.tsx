// Self-healing: the healing rules, what each does when an alert it takes fires: it runs a saved job, calls
// an HTTP address or dispatches a GitHub workflow. They are the settings' agents list, changed one at a time in a
// dialog and saved through PATCH /settings/alerting with if_version; a secret is write-only. GET /healing-rules says how
// each fares: its last runs, which unfold under its row, and why it could not run now, and the services there are to choose
// from (rule-services.tsx). A rule has a name for people and an id, its key everywhere, which the server makes. Its job is one of its own
// of the person who saves the rule, and runs with their rights. ?rule=ID opens a rule's row.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, refresh, say, useResource } from '../../lib/api'
import { sameDestination } from '../../lib/destination'
import { callReason, callState, jobReason } from '../../lib/healing'
import type { HealingCall } from '../../lib/healing'
import { msg, useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { href, Link, navigate, useQueryParam } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { Changed, copyText, DataTable, Dialog, DurationInput, EmptyState, Field, Mark, Menu, Mono, Moment, PageHeader, shut, Tag, toast, useConfirm, useDraft } from '../../ui'
import type { Column, Labels, MenuItem } from '../../ui'
import type { Section } from '../platform/settings-form'
import { LinkedSecret, tokenItems, useSecretSources } from '../vault/linked-secrets'
import type { VaultLink } from '../vault/shared'
import { CallState, useOwnJobs } from './alert-job'
import { ServiceField, servicesText } from './rule-services'
import type { ServiceChoice } from './rule-services'
import { RowName } from './shared'

type Kind = 'job' | 'webhook' | 'github'

// Rule is a rule as the settings have it.
type Rule = {
  id?: string // its key; none: a new one
  name: string
  kind: Kind
  enabled?: boolean // none: on
  severities?: string[]
  service?: string
  job?: string
  machines?: 'job' | 'alert'
  external?: boolean // alerts that Beacon did not judge, raised or sent with a token, start it too
  saved_by?: string // user:NAME or agent:NAME
  resolved?: boolean
  resolved_after?: string
  reporter?: string
  url?: string
  repository?: string
  workflow?: string
  ref?: string
  api?: string
}

type Run = HealingCall & { alert: string; title: string }

// Fare is how a rule fares, in GET /healing-rules.
type Fare = { id: string; name: string; target: string; saved_by?: string; problem?: { code: string; error: string }; failing?: { runs: number; since: string }; runs: Run[] }

type Row = Rule & { fare?: Fare }

type Secret = { has_secret: boolean; header_names?: string[] }

type NewSecret = { rule: string; value?: string; headers?: string; from?: Record<string, object> }

type Test = { ok: boolean; status?: number; error?: string; duration_ms: number; kind?: string }

const severities = ['critical', 'warning', 'info']
const severityLabel: Record<string, string> = { critical: msg('Critical'), warning: msg('Warning'), info: msg('Info') }
const kinds: Record<Kind, { label: string; icon: string }> = {
  job: { label: msg('Job'), icon: 'calendar-clock' }, webhook: { label: msg('HTTP callback'), icon: 'webhook' }, github: { label: msg('GitHub workflow'), icon: 'git-commit' },
}
const keyOf = (r: Rule) => r.id ?? r.name
const isOn = (r: Rule) => r.enabled !== false

export function SelfHealingPage() {
  const { t, format } = useI18n()
  const canSave = useCan('accounts:write')
  const data = useResource<Section & { configured_agent_secrets?: Record<string, Secret> }>('/settings/alerting')
  const fares = useResource<{ rules: Fare[]; services: ServiceChoice[] }>('/healing-rules', { interval: 15_000 })
  const rules = (data.data?.settings.agents as Rule[] | null | undefined) ?? []
  const secrets = data.data?.configured_agent_secrets ?? {}
  const version = data.data?.version ?? 0
  const services = fares.data?.services ?? []
  const byID = new Map((fares.data?.rules ?? []).map(f => [f.id, f]))
  const [form, toggleForm, closeForm] = useOpen<string>() // the rule being edited, by its id, or a new one ('+')
  const asked = useQueryParam('rule')
  const [confirm, confirmDialog] = useConfirm()
  const editing = rules.find(r => keyOf(r) === form)

  async function patch(list: Rule[], secret?: NewSecret, since = version) {
    await api.patch('/settings/alerting', {
      if_version: since, settings: { agents: list }, secrets: secret ? { agent_secrets: { [secret.rule]: { secret: secret.value || undefined, headers: secret.headers || undefined } } } : undefined, vault_secrets: secret?.from,
    })
    await Promise.all([data.reload(), refresh('/healing-rules')])
  }
  const turn = async (r: Rule) => {
    try {
      await patch(rules.map(x => (keyOf(x) === keyOf(r) ? { ...x, enabled: !isOn(r) } : x)))
      toast(isOn(r) ? t('Rule {name} disabled', { name: r.name }) : t('Rule {name} enabled', { name: r.name }))
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const remove = (r: Rule) => confirm({
    title: t('Remove the rule {name}?', { name: r.name }),
    consequence: r.kind === 'job' ? t('Its runs stay in the execution history.') : t('Its secret is deleted.'),
    confirmLabel: t('Remove rule'),
    run: async () => {
      await patch(rules.filter(x => keyOf(x) !== keyOf(r)))
      toast(t('Rule {name} removed', { name: r.name }))
    },
  })

  const target = (r: Row) => (r.kind === 'job' ? r.fare?.target || t('The job is gone') : r.kind === 'github' ? (r.repository ?? '') + ' · ' + (r.workflow ?? '') : r.url ?? '')
  const state = (r: Row) => (!isOn(r) ? t('Off') : r.fare?.problem ? t('Cannot run') : !r.fare?.failing ? t('On') : r.fare.failing.runs > 1 ? t('Runs keep failing') : t('Last run failed'))
  const columns: Column<Row>[] = [
    { key: 'name', header: t('Name'), primary: true, width: '18%', value: r => r.name, render: r => <strong>{r.name}</strong> },
    {
      key: 'alerts', header: t('Matching alerts'), sortable: false, className: 'healing-cell', value: r => (r.severities ?? []).join(' ') + ' ' + (r.service ?? '') + ' ' + servicesText(r.service, services, t(', ')),
      render: r => (
        <span className="tag-list">
          {(r.severities ?? ['critical']).map(s => <Tag key={s} name={t(severityLabel[s] ?? s)} />)}
          {r.service && <span title={servicesText(r.service, services, t(', '))}><Tag name={t('Services')} value={servicesText(r.service, services, t(', '), 2)} /></span>}
          {r.resolved && <Tag name={t('Also on recovery')} />}
          {r.external && <Tag name={t('External alerts')} />}
        </span>
      ),
    },
    {
      key: 'does', header: t('What it does'), width: '23%', className: 'healing-cell', value: r => t(kinds[r.kind].label) + ' ' + target(r),
      render: r => (
        <RowName mark={<Mark icon={kinds[r.kind].icon} size="sm" quiet />} name={<span title={target(r)}>{target(r)}</span>}
          sub={r.kind === 'job' ? t(kinds.job.label) + ' · ' + (r.machines === 'alert' ? t('The alert’s machine') : t('The job’s machines')) : t(kinds[r.kind].label)} />
      ),
    },
    {
      key: 'last', header: t('Last run'), className: 'healing-cell', value: r => r.fare?.runs[0]?.at ?? '',
      render: r => {
        const last = r.fare?.runs[0]
        return last
          ? <span className="job-last"><CallState call={{ ...last, kind: r.kind }} short /><small title={format.dateTime(last.at)}>{format.relative(last.at)}</small></span>
          : <span className="muted-text">{t('Never')}</span>
      },
    },
    {
      key: 'state', header: t('Status'), keep: true, value: state,
      render: r => <span className={'pill-status ' + (!isOn(r) ? 'neutral' : r.fare?.problem || r.fare?.failing ? 'danger' : 'success')}>{state(r)}</span>,
    },
    {
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px',
      render: r => {
        const items: MenuItem[] = canSave ? [
          { label: t('Edit'), icon: 'edit', onSelect: () => toggleForm(keyOf(r)) },
          { label: isOn(r) ? t('Disable') : t('Enable'), icon: isOn(r) ? 'pause' : 'play', onSelect: () => void turn(r) },
        ] : []
        if (r.kind === 'job') items.push({ label: t('Execution history'), icon: 'history', onSelect: () => navigate(href('/jobs?rule=' + encodeURIComponent(keyOf(r)))) })
        if (canSave) items.push({ label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(r) })
        return items.length ? <Menu label={t('Actions for {name}', { name: r.name })} items={items} /> : null
      },
    },
  ]
  const add = canSave && (
    <button type="button" className="button primary" aria-expanded={form === '+'} onClick={() => toggleForm('+')}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Self-healing')} actions={add} />
      <DataTable label={t('Self-healing')} rows={data.data && rules.map(r => ({ ...r, fare: byID.get(keyOf(r)) }))} loading={data.loading} error={data.error && errorText(data.error)}
        columns={columns} rowKey={keyOf} defaultSort={{ key: 'name', dir: 'asc' }} searchPlaceholder={t('Search rules')}
        expand={r => <RuleRuns rule={r} />} unfolded={asked}
        empty={<EmptyState icon="webhook" title={t('No healing rules')} action={add} />} />
      {(editing || form === '+') && (
        <RuleForm key={form} rule={editing} fare={editing && byID.get(keyOf(editing))} rules={rules} services={services} version={version} secret={editing && secrets[keyOf(editing)]} link={editing && data.data?.links?.['agent_secrets/' + keyOf(editing)]} goes={editing && data.data?.destinations?.['agent_secrets/' + keyOf(editing)]} onSave={patch} onClose={closeForm} />
      )}
      {confirmDialog}
    </div>
  )
}

// RuleRuns is what a rule's row unfolds to: why it cannot run now or keeps failing, and its last runs with the alert
// of each.
function RuleRuns({ rule: r }: { rule: Row }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const history = useCan('sessions:read|machines:ssh')
  const runs = r.fare?.runs ?? []
  const problem = isOn(r) ? r.fare?.problem : undefined
  const failing = isOn(r) && !problem ? r.fare?.failing : undefined
  const failed = failing && runs.map(x => ({ ...x, kind: r.kind })).find(x => callState(t, x).tone === 'danger' || x.status === 'refused')
  return <>
    {problem && <p className="operation-error">{jobReason(t, problem.code, problem.error)}</p>}
    {failing && (
      <p className="operation-error">
        {failing.runs > 1 ? t('{count} runs in a row failed since {when}', { count: failing.runs, when: format.dateTime(failing.since) }) : t('Last run failed')}
        {failed && callReason(t, failed) && <><br />{callReason(t, failed)}</>}
      </p>
    )}
    {r.fare?.saved_by && <p className="muted-text">{r.kind === 'job' ? t('Runs as {person}', { person: called(r.fare.saved_by) }) : t('Saved by {person}', { person: called(r.fare.saved_by) })}</p>}
    {r.kind !== 'job' && keyOf(r) !== r.name && <p className="muted-text">ID <Mono copy={v => void copyText(v, t('ID copied'))}>{keyOf(r)}</Mono></p>}
    {runs.length === 0 ? !problem && <p className="muted-text">{t('Not run yet')}</p> : (
      <div className="mon-table-wrap">
        <table className="mon-table">
          <thead><tr><th>{t('Alert')}</th>{r.kind === 'job' && <th>{t('Machines')}</th>}<th>{t('Result')}</th><th>{t('Time')}</th>{r.kind === 'job' && history && <th data-end=""><span className="sr-only">{t('Details')}</span></th>}</tr></thead>
          <tbody>
            {runs.map(x => (
              <tr key={x.delivery}>
                <td><Link href={href('/alerts/' + encodeURIComponent(x.alert))}>{x.title}</Link>{x.event === 'resolved' && <small className="muted-text"> {t('On recovery')}</small>}</td>
                {r.kind === 'job' && <td>{(x.machines ?? []).join(', ') || '–'}</td>}
                <td><CallState call={{ ...x, kind: r.kind }} /></td>
                <td className="nowrap"><Moment at={x.at} /></td>
                {r.kind === 'job' && history && <td data-end="">{x.job && <Link href={href('/jobs/' + encodeURIComponent(x.job))}>{t('Details')}</Link>}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )}
  </>
}

// newSecret is 32 random bytes as 43 URL-safe characters.
function newSecret(): string {
  const b = new Uint8Array(32)
  crypto.getRandomValues(b)
  return btoa(String.fromCharCode(...b)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

// ruleErrors puts each line of the API's settings.invalid answer under the field of this rule it is about
// (agents.NAME.url …, agents.NAME: "x" is not a severity …), and the rest above the form.
function ruleErrors(message: string, name: string): { field: Record<string, string>; rest: string[] } {
  const field: Record<string, string> = {}
  const rest: string[] = []
  const own = 'agents.' + name
  const put = (k: string, line: string) => {
    if (!k) rest.push(say(line))
    else field[k] = (field[k] ? field[k] + '\n' : '') + say(line)
  }
  for (const line of message.split('\n').map(l => l.trim()).filter(Boolean)) {
    if (line.startsWith(own + '.')) put(line.slice(own.length + 1).match(/^[a-z_]+/)?.[0] ?? '', line)
    else if (line.startsWith(own + ': another rule has ')) put('name', line)
    else if (line.startsWith(own + ':')) put(/severity/.test(line) ? 'severities' : /secret/.test(line) ? 'secret' : '', line)
    else if (/^agents\[\d+\]: name/.test(line)) put('name', line)
    else if (line.startsWith('secrets.agent_secrets.')) put('secret', line)
    else put('', line)
  }
  return { field, rest }
}

function RuleForm({ rule, fare, rules, services, version, secret, link, goes, onSave, onClose }: {
  rule?: Rule
  fare?: Fare
  rules: Rule[]
  services: ServiceChoice[]
  version: number
  secret?: Secret
  link?: VaultLink // the vault item its secret comes from
  goes?: string // where its secret is sent
  onSave: (list: Rule[], secret?: NewSecret, since?: number) => Promise<void>
  onClose: () => void
}) {
  const { t, format } = useI18n()
  const called = useCalled()
  const me = useMe()
  const { jobs } = useOwnJobs()
  const [newValue, setNewValue] = useState('')
  const [generated, setGenerated] = useState('')
  const [headers, setHeaders] = useState('')
  const from = useSecretSources()
  const typed = from.isTyped('secret')
  const draft = useDraft<Rule>(rule ?? { name: '', kind: 'job', severities: ['critical'], machines: 'job' }, version, from.chosen || typed && newValue !== '' || headers !== '')
  const { value: form, set } = draft
  const [busy, setBusy] = useState(false)
  const [errors, setErrors] = useState<{ field: Record<string, string>; rest: string[] }>({ field: {}, rest: [] })
  const [test, setTest] = useState<Test | null>(null)
  const kind = form.kind
  const github = kind === 'github'
  const changed = !rule || draft.changed
  const names = secret?.header_names ?? []
  const moved = !!rule && kind === 'webhook' && !sameDestination(rule.url ?? '', form.url ?? '') // its headers go only where they were saved to go
  const secretSet = !!secret?.has_secret && !(link && !moved) // one from the vault is not kept by leaving this empty
  const others = !!rule?.job && !!jobs && !jobs.some(j => j.id === rule.job) // the job of someone else, or gone
  const docs = me.links.docs.replace(/\/$/, '') + '/guide/agent-alerts'

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setErrors({ field: {}, rest: [] })
    setTest(null)
    const next: Rule = { id: rule?.id, name: form.name.trim(), kind, enabled: form.enabled, severities: form.severities, service: form.service?.trim() || undefined, external: form.external || undefined }
    if (kind === 'job') Object.assign(next, { job: form.job, machines: form.machines ?? 'job' })
    else {
      Object.assign(next, { resolved: form.resolved, resolved_after: form.resolved_after, reporter: form.reporter?.trim() || undefined })
      Object.assign(next, github ? { repository: form.repository, workflow: form.workflow, ref: form.ref, api: form.api } : { url: form.url })
    }
    const value = kind === 'job' || !typed ? '' : newValue.trim()
    const key = rule ? keyOf(rule) : next.name
    const item = from.body(() => 'agent_secrets/' + key)
    try {
      const secret = value || headers.trim() || item ? { rule: key, value, headers: headers.trim(), from: item } : undefined
      await draft.save((_, since) => onSave(rule ? rules.map(r => (keyOf(r) === keyOf(rule) ? next : r)) : [...rules, next], secret, since))
      toast(rule ? t('Rule {name} saved', { name: next.name }) : t('Rule {name} added', { name: next.name }))
      onClose()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'settings.invalid') setErrors(ruleErrors(err.message, next.name))
      else setErrors({ field: {}, rest: [errorText(err)] })
    } finally {
      setBusy(false)
    }
  }

  async function sendTest() {
    if (!rule) return
    setBusy(true)
    setTest(null)
    try {
      setTest(await api.post<Test>('/agent-hooks/' + encodeURIComponent(keyOf(rule)) + '/test'))
      void refresh('/healing-rules')
    } catch (err) {
      setTest({ ok: false, error: errorText(err), duration_ms: 0 })
    } finally {
      setBusy(false)
    }
  }

  const fe = errors.field
  const where = (v: 'job' | 'alert', text: string) => <label><input type="radio" name="rule-machines" checked={(form.machines ?? 'job') === v} onChange={() => set({ machines: v })} />{text}</label>
  const labels: Labels<Rule> = {
    id: 'ID', name: t('Name'), kind: [t('Kind'), k => t(kinds[k].label)], severities: [t('Severity'), list => (list ?? []).map(s => t(severityLabel[s] ?? s)).join(t(', '))],
    service: [t('Services'), s => servicesText(s, services, t(', '))], job: [t('Job'), id => jobs?.find(j => j.id === id)?.name ?? id ?? ''],
    machines: [t('Machines'), m => m === 'alert' ? t('The alert’s machine') : t('The job’s machines')], external: t('Also run for external alerts'), url: t('URL'), repository: t('Repository'),
    workflow: t('Workflow'), ref: t('Branch'), api: 'API', resolved: t('Also call it when the alert resolves'), resolved_after: t('Wait before the recovery call'), reporter: t('Reporter'), enabled: t('Enabled'), saved_by: t('Updated by'),
  }
  return (
    <Dialog title={rule ? t('Edit {name}', { name: rule.name }) : t('Add rule')} subtitle={rule && t(kinds[rule.kind].label)} onClose={onClose}
      footer={<>
        {rule && kind !== 'job' && <button type="button" className="button dialog-foot-start" disabled={busy || changed} onClick={() => void sendTest()}>{t('Send a test')}</button>}
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="rule-form" className="button primary" disabled={busy || !changed || !from.ready || !form.name.trim() || (kind === 'job' && !form.job)}>{t('Save')}</button>
      </>}>
      <form id="rule-form" className="ws-form" onSubmit={e => void save(e)}>
        {test && (
          <div className={test.ok ? 'callout' : 'operation-error'} role="status">
            <p>
              {test.ok
                ? (github
                  ? t('GitHub let the token read the workflow (HTTP {status}). No run was started.', { status: test.status ?? 0 })
                  : t('The receiver answered HTTP {status} in {ms}: the address and the signing secret work.', { status: test.status ?? 0, ms: format.duration(test.duration_ms) }))
                : t('Test failed: {error}', { error: say(test.error ?? '') })}
            </p>
            {!test.ok && test.status === 401 && !github && <p>{t('A signed receiver answering 401 usually means its secret differs from this one.')}</p>}
          </div>
        )}
        {draft.theirs ? <Changed draft={draft} labels={labels} /> : errors.rest.map((r, i) => <p key={i} className="operation-error" role="alert">{r}</p>)}
        <Field label={t('Name')} htmlFor="rule-name" error={fe.name}>
          <input id="rule-name" required autoFocus={!rule} maxLength={150} autoComplete="off" value={form.name} onChange={e => set({ name: e.target.value })} />
        </Field>
        <Field label={t('Severity')} error={fe.severities}>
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
        <ServiceField value={form.service ?? ''} services={services} error={fe.service} onChange={service => set({ service })} />
        {!rule && (
          <Field label={t('Kind')}>
            <div className="segmented-choice" role="radiogroup" aria-label={t('Kind')}>
              {(Object.keys(kinds) as Kind[]).map(k => (
                <label key={k}><input type="radio" name="rule-kind" checked={kind === k} onChange={() => { set({ kind: k, resolved: k !== 'job' }); setNewValue(''); setGenerated('') }} />{t(kinds[k].label)}</label>
              ))}
            </div>
          </Field>
        )}
        {kind === 'job' && <>
          <Field label={t('Job')} htmlFor="rule-job" error={fe.job}
            help={jobs?.length === 0 && !others ? <Link href={href('/job-schedules')}>{t('Add job')}</Link> : others ? t('Changing the rule takes one of your own jobs.') : t('Runs as {person}', { person: me.username || me.name })}>
            <select id="rule-job" required value={form.job ?? ''} onChange={e => set({ job: e.target.value })}>
              <option value="">{jobs?.length === 0 && !others ? t('No saved jobs') : t('Choose…')}</option>
              {others && <option value={rule.job}>{fare?.target ? fare.target + ' · ' + called(fare.saved_by) : t('The job is gone')}</option>}
              {jobs?.map(j => <option key={j.id} value={j.id}>{j.name}</option>)}
            </select>
          </Field>
          <Field label={t('Machines')} error={fe.machines} help={form.machines === 'alert' ? t('For alerts of machines, and of monitors or heartbeats that name one.') : undefined}>
            <div className="segmented-choice" role="radiogroup" aria-label={t('Machines')}>{where('job', t('The job’s machines'))}{where('alert', t('The alert’s machine'))}</div>
          </Field>
        </>}
        {github && <>
          <Field label={t('Repository')} htmlFor="rule-repository" error={fe.repository}>
            <input id="rule-repository" required spellCheck={false} placeholder="owner/name" value={form.repository ?? ''} onChange={e => set({ repository: e.target.value })} />
          </Field>
          <Field label={t('Workflow')} htmlFor="rule-workflow" error={fe.workflow} help={t('Its file name, such as oncall.yml, or its id.')}>
            <input id="rule-workflow" required spellCheck={false} value={form.workflow ?? ''} onChange={e => set({ workflow: e.target.value })} />
          </Field>
          <Field label={t('{field} (optional)', { field: t('Branch') })} htmlFor="rule-ref" error={fe.ref}>
            <input id="rule-ref" spellCheck={false} placeholder="main" value={form.ref ?? ''} onChange={e => set({ ref: e.target.value })} />
          </Field>
        </>}
        {kind === 'webhook' && (
          <Field label={t('URL')} htmlFor="rule-url" error={fe.url}>
            <input id="rule-url" type="url" required spellCheck={false} placeholder="https://hooks.example.com/beacon" value={form.url ?? ''} onChange={e => set({ url: e.target.value })} />
          </Field>
        )}
        {kind !== 'job' && <>
          <LinkedSecret key={kind} id="rule-secret" name="secret" label={github ? t('GitHub token') : t('Signing secret')} types={tokenItems} link={link} goes={goes} stale={moved} error={fe.secret} onChange={from.take}
            help={secretSet ? t('Set. Leave empty to keep it.') : names.length ? undefined : github ? t('A token that may dispatch the workflow.') : t('At least 24 characters.')}>
            <div className="hook-secret">
              <input id="rule-secret" type="password" autoComplete="new-password" required={!secretSet && (!names.length || !!link)} placeholder={secretSet ? '••••••••' : ''}
                value={newValue} onChange={e => { setNewValue(e.target.value); setGenerated('') }} />
              {!github && (
                <button type="button" className="button btn-sm" onClick={() => { const s = newSecret(); setNewValue(s); setGenerated(s) }}><Icon name="wand" size="xs" /><span>{t('Generate')}</span></button>
              )}
            </div>
          </LinkedSecret>
          {typed && generated && (
            <div className="callout callout-warning hook-generated" role="status">
              <p>{t('Shown once. Put it in the receiver’s secret file before saving.')}</p>
              <Mono copy={v => void copyText(v, t('Secret copied'), true)}>{generated}</Mono>
            </div>
          )}
          {names.length > 0 && (
            <Field label={t('Headers')} htmlFor="rule-headers" error={fe.headers} help={moved ? t('The destination changed. Give its secrets again.') : t('{names} set. Leave empty to keep them.', { names: names.join(', ') })}>
              <textarea id="rule-headers" rows={Math.max(2, names.length)} className="mono-input" spellCheck={false} autoComplete="off" required={moved} placeholder={names.map(n => n + ': …').join('\n')} value={headers} onChange={e => setHeaders(e.target.value)} />
            </Field>
          )}
          <label className="checkbox-row">
            <input type="checkbox" checked={form.resolved ?? false} onChange={e => set({ resolved: e.target.checked })} />
            <span>{t('Also call it when the alert resolves')}</span>
          </label>
          {form.resolved && (
            <Field label={t('Wait before the recovery call')} htmlFor="rule-resolved-after" error={fe.resolved_after} help={t('At most 5 minutes.')}>
              <DurationInput id="rule-resolved-after" value={form.resolved_after ?? '1m'} onChange={v => set({ resolved_after: v })} never={t('At once')} seconds />
            </Field>
          )}
          <Field label={t('{field} (optional)', { field: t('Reporter') })} htmlFor="rule-reporter" error={fe.reporter} help={t('agent:NAME or token:NAME, with alerts:report')}>
            <input id="rule-reporter" className="mono-input" spellCheck={false} placeholder="agent:oncall" value={form.reporter ?? ''} onChange={e => set({ reporter: e.target.value })} />
          </Field>
        </>}
        <div className="form-field">
          <label className="checkbox-row"><input type="checkbox" checked={form.external ?? false} onChange={e => set({ external: e.target.checked })} /><span>{t('Also run for external alerts')}</span></label>
          <small className="form-field-help">{t('Anyone who may raise or send alerts can then start this rule.')}</small>
        </div>
        <label className="check-line"><input type="checkbox" checked={isOn(form)} onChange={e => set({ enabled: e.target.checked })} /> {t('Enabled')}</label>
        {rule && kind === 'webhook' && (
          <p className="field-help"><a href={docs} target="_blank" rel="noopener noreferrer">{t('If the receiver is beacon-oncall, run beacon-oncall check before the first drill.')}</a></p>
        )}
      </form>
    </Dialog>
  )
}
