// The monitor form (/monitors/new, /monitors/:id/edit): the type first, then what to check, how often
// and from where, what counts as up, who is told, and the type's own settings, in sections. Saving sends
// the whole monitor (POST /monitors, or PUT /monitors/{id} with the version it was read at); the API's
// config.invalid says which field is wrong, in words.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { EmptyState, Field, PageHeader, SkeletonRows, Tag, copyText, toast } from '../../ui'
import { monitorTypes, severities, severityWords, typeWords, useLocations } from './shared'
import type { Monitor, MonitorItem, MonitorList, MonitorTag, MonitorType, TagView } from './shared'

type Channel = { id: string; name: string; type: string; default: boolean; disabled: boolean }

const typeIcons: Record<MonitorType, string> = {
  http: 'globe', tcp: 'plug', ping: 'radio', dns: 'search', push: 'upload', registry: 'layers', git: 'git-commit', rdap: 'calendar-clock', group: 'group',
}

const targetHelp: Partial<Record<MonitorType, string>> = {
  http: 'https://example.com/healthz',
  tcp: 'example.com:443',
  ping: 'example.com',
  dns: 'example.com',
  registry: 'https://registry.example.com',
  git: 'https://git.example.com/team/repo.git',
  rdap: 'example.com',
}

const operators = ['==', '!=', '<', '<=', '>', '>=', 'contains']
const dnsTypes = ['A', 'AAAA', 'CNAME', 'MX', 'NS', 'TXT', 'SRV', 'PTR']

function blank(type: MonitorType): Monitor {
  return { id: '', name: '', type, interval: type === 'push' ? 300 : 60, retries: 1, severity: 'critical' }
}

export function MonitorFormPage({ id }: { id?: string }) {
  const { t } = useI18n()
  const list = useResource<MonitorList>('/monitors')
  const existing = id ? list.data?.monitors.find(m => m.id === id) : undefined
  if (id && list.loading) return <SkeletonRows rows={10} />
  if (id && list.data && !existing) {
    return <EmptyState icon="search" title={t('There is no monitor called {name}.', { name: id })}>{t('It may have been removed.')}</EmptyState>
  }
  return <MonitorForm key={id ?? 'new'} existing={existing} version={list.data?.version ?? 0} monitors={list.data?.monitors ?? []} />
}

function strip(m: MonitorItem): Monitor {
  const { state: _state, push_path: _p, has_push_token: _h, ...rest } = m
  return rest
}

function MonitorForm({ existing, version, monitors }: { existing?: MonitorItem; version: number; monitors: MonitorItem[] }) {
  const { t } = useI18n()
  const initial = useMemo(() => (existing ? strip(existing) : blank('http')), [existing])
  const [m, setM] = useState<Monitor>(initial)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [pushPath, setPushPath] = useState('')
  const { locations } = useLocations()
  const tags = useResource<{ tags: TagView[] }>('/tags')
  const channels = useResource<{ channels: Channel[] }>('/notification-channels')
  const changed = JSON.stringify(m) !== JSON.stringify(initial)
  const groups = monitors.filter(x => x.type === 'group' && x.id !== m.id)

  useEffect(() => {
    // A new monitor names the default channels unless chosen otherwise.
    if (!existing && channels.data && m.channels === undefined) {
      const defaults = channels.data.channels.filter(c => c.default && !c.disabled).map(c => c.id)
      if (defaults.length) setM(x => ({ ...x, channels: defaults }))
    }
  }, [channels.data, existing, m.channels])

  const set = <K extends keyof Monitor>(k: K, v: Monitor[K]) => setM(x => ({ ...x, [k]: v }))
  const setHTTP = (patch: Partial<NonNullable<Monitor['http']>>) => setM(x => ({ ...x, http: clean({ ...x.http, ...patch }) }))
  const probes = m.type !== 'push' && m.type !== 'group'

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const body = tidy(m)
      const out = existing
        ? await api.put<{ monitor: { id: string } }>('/monitors/' + encodeURIComponent(existing.id), body, { query: { if_version: version } })
        : await api.post<{ monitor: { id: string }; push_token?: { secret: string } }>('/monitors', body)
      toast(existing ? t('Monitor {name} saved', { name: m.name }) : t('Monitor {name} added', { name: m.name }))
      const added = out as { monitor: { id: string }; push_token?: { secret: string } }
      if (!existing && added.push_token) {
        setPushPath('/api/v1/push/' + added.push_token.secret)
        return
      }
      navigate(href('/monitors/' + encodeURIComponent(out.monitor.id)))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'config.conflict') setProblem(t('Someone changed the monitors meanwhile. Reload the page and make your change again.'))
      else setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  if (pushPath) {
    return (
      <div className="page-stack mon-form-page">
        <PageHeader title={t('Monitor {name} added', { name: m.name })} />
        <section className="mon-card">
          <h2 className="mon-section-title">{t('Push address')}</h2>
          <p>{t('The job reports with GET or POST to this path on the gateway (port 17006). The token is shown only now.')}</p>
          <p><code className="mon-code">{pushPath}</code> <button type="button" className="button btn-sm" onClick={() => void copyText(pushPath, t('Copied'), true)}>{t('Copy')}</button></p>
          <p className="muted-text">{t('Add ?status=down&msg=… to report a failure, and &ping=… for how long the job took in milliseconds.')}</p>
          <button type="button" className="button primary" onClick={() => navigate(href('/monitors'))}>{t('Done')}</button>
        </section>
      </div>
    )
  }

  const cancel = () => navigate(href(existing ? '/monitors/' + encodeURIComponent(existing.id) : '/monitors'))
  return (
    <form className="page-stack mon-form-page" onSubmit={save}>
      <PageHeader title={existing ? t('Edit {name}', { name: existing.name }) : t('Add monitor')} />

      <Section title={t('Type')}>
        <div className="mon-types" role="radiogroup" aria-label={t('Type')}>
          {monitorTypes.map(ty => (
            <button
              key={ty}
              type="button"
              role="radio"
              aria-checked={m.type === ty}
              className="mon-type"
              disabled={!!existing && existing.type !== ty}
              onClick={() => setM(x => ({ ...blank(ty), ...keepCommon(x), type: ty }))}
            >
              <Icon name={typeIcons[ty]} size="sm" />
              <span>{t(typeWords[ty])}</span>
            </button>
          ))}
        </div>
      </Section>

      <Section title={t('What to check')}>
        <div className="form-row">
          <Field label={t('Name')} htmlFor="mon-name">
            <input id="mon-name" required maxLength={150} value={m.name} onChange={e => set('name', e.target.value)} />
          </Field>
          {!existing && (
            <Field label={t('ID')} htmlFor="mon-id" help={t('Lower-case; from the name when left empty. It names the monitor in alerts and cannot be changed.')}>
              <input id="mon-id" value={m.id} spellCheck={false} autoComplete="off" onChange={e => set('id', e.target.value.toLowerCase())} />
            </Field>
          )}
        </div>
        {m.type !== 'push' && m.type !== 'group' && (
          <Field label={m.type === 'rdap' ? t('Domain') : m.type === 'tcp' ? t('Host and port') : m.type === 'ping' || m.type === 'dns' ? t('Host name') : t('URL')} htmlFor="mon-target">
            <input id="mon-target" required value={m.target ?? ''} placeholder={targetHelp[m.type]} spellCheck={false} onChange={e => set('target', e.target.value.trim())} />
          </Field>
        )}
        <Field label={t('Description')} htmlFor="mon-description">
          <textarea id="mon-description" rows={2} maxLength={2000} value={m.description ?? ''} onChange={e => set('description', e.target.value || undefined)} />
        </Field>
        {groups.length > 0 && (
          <Field label={t('Group')} htmlFor="mon-parent">
            <select id="mon-parent" value={m.parent ?? ''} onChange={e => set('parent', e.target.value || undefined)}>
              <option value="">{t('None')}</option>
              {groups.map(g => <option key={g.id} value={g.id}>{g.name}</option>)}
            </select>
          </Field>
        )}
      </Section>

      {m.type === 'http' && <HTTPSection m={m} setHTTP={setHTTP} />}
      {m.type === 'tcp' && (
        <Section title={t('TCP')}>
          <Check label={t('Over TLS')} checked={!!m.tcp?.tls} onChange={v => set('tcp', clean({ ...m.tcp, tls: v || undefined }))} />
          {m.tcp?.tls && <Check label={t('Accept any certificate')} checked={!!m.tcp?.ignore_tls} onChange={v => set('tcp', clean({ ...m.tcp, ignore_tls: v || undefined }))} />}
        </Section>
      )}
      {m.type === 'ping' && (
        <Section title={t('Ping')}>
          <Field label={t('Packets')} htmlFor="mon-packets">
            <input id="mon-packets" type="number" min={1} max={10} value={m.ping?.packets ?? ''} placeholder="3" onChange={e => set('ping', clean({ packets: num(e.target.value) }))} />
          </Field>
        </Section>
      )}
      {m.type === 'dns' && (
        <Section title={t('DNS')}>
          <div className="form-row">
            <Field label={t('Record type')} htmlFor="mon-rr">
              <select id="mon-rr" value={m.dns?.record_type ?? 'A'} onChange={e => set('dns', clean({ ...m.dns, record_type: e.target.value === 'A' ? undefined : e.target.value }))}>
                {dnsTypes.map(x => <option key={x}>{x}</option>)}
              </select>
            </Field>
            <Field label={t('Resolver')} htmlFor="mon-resolver" help={t('Such as 1.1.1.1:53; the probe’s own when left empty.')}>
              <input id="mon-resolver" value={m.dns?.resolver ?? ''} spellCheck={false} onChange={e => set('dns', clean({ ...m.dns, resolver: e.target.value || undefined }))} />
            </Field>
          </div>
          <Field label={t('Expected answers')} htmlFor="mon-expected" help={t('One per line; any answer passes when left empty.')}>
            <textarea id="mon-expected" rows={2} value={(m.dns?.expected ?? []).join('\n')} onChange={e => set('dns', clean({ ...m.dns, expected: lines(e.target.value) }))} />
          </Field>
        </Section>
      )}
      {m.type === 'registry' && (
        <Section title={t('Container registry')}>
          <div className="form-row">
            <Field label={t('Repository')} htmlFor="mon-repo"><input id="mon-repo" required value={m.registry?.repository ?? ''} placeholder="library/nginx" onChange={e => set('registry', { ...m.registry, repository: e.target.value })} /></Field>
            <Field label={t('Tag or digest')} htmlFor="mon-ref"><input id="mon-ref" value={m.registry?.reference ?? ''} placeholder="latest" onChange={e => set('registry', { ...m.registry!, reference: e.target.value || undefined })} /></Field>
          </div>
          <Credentials value={m.registry} onChange={v => set('registry', { repository: m.registry?.repository ?? '', reference: m.registry?.reference, ...v })} />
        </Section>
      )}
      {m.type === 'git' && (
        <Section title={t('Git repository')}>
          <Credentials value={m.git} onChange={v => set('git', clean(v))} />
        </Section>
      )}
      {m.type === 'rdap' && (
        <Section title={t('Domain expiry')}>
          <Field label={t('RDAP server')} htmlFor="mon-rdap" help={t('The registry’s own, from the IANA list, when left empty.')}>
            <input id="mon-rdap" value={m.rdap?.server ?? ''} placeholder="https://rdap.example.com" onChange={e => set('rdap', clean({ server: e.target.value || undefined }))} />
          </Field>
        </Section>
      )}

      <Section title={t('How often')}>
        <div className="form-row">
          <Field label={m.type === 'push' ? t('Expect a push every (seconds)') : t('Check every (seconds)')} htmlFor="mon-interval">
            <input id="mon-interval" type="number" min={20} required value={m.interval} onChange={e => set('interval', num(e.target.value) ?? 60)} />
          </Field>
          <Field label={t('Retries')} htmlFor="mon-retries" help={t('Failed checks in a row, beyond the first, before it is down.')}>
            <input id="mon-retries" type="number" min={0} max={10} value={m.retries} onChange={e => set('retries', num(e.target.value) ?? 0)} />
          </Field>
          {probes && (
            <Field label={t('Retry every (seconds)')} htmlFor="mon-retry">
              <input id="mon-retry" type="number" min={20} value={m.retry_interval ?? ''} placeholder={String(m.interval)} onChange={e => set('retry_interval', num(e.target.value))} />
            </Field>
          )}
          {probes && (
            <Field label={t('Timeout (seconds)')} htmlFor="mon-timeout">
              <input id="mon-timeout" type="number" min={1} max={120} value={m.timeout ?? ''} placeholder="20" onChange={e => set('timeout', num(e.target.value))} />
            </Field>
          )}
        </div>
      </Section>

      {probes && (
        <Section title={t('From where')}>
          <p className="muted-text">{t('Every probe location when none is chosen. A monitor is down when at least two locations, and half of those reporting, agree.')}</p>
          <div className="mon-checks">
            {locations.map(l => (
              <Check
                key={l.id}
                label={l.name || l.id}
                hint={l.region}
                checked={(m.locations ?? []).includes(l.id)}
                onChange={v => set('locations', toggle(m.locations, l.id, v))}
              />
            ))}
            {locations.length === 0 && <p className="muted-text">{t('No probe location is registered yet.')}</p>}
          </div>
        </Section>
      )}

      <Section title={t('Alerts')}>
        <div className="form-row">
          <Field label={t('Severity')} htmlFor="mon-severity">
            <select id="mon-severity" value={m.severity} onChange={e => set('severity', e.target.value)}>
              {severities.map(s => <option key={s} value={s}>{t(severityWords[s])}</option>)}
            </select>
          </Field>
          <Field label={t('Remind every (checks)')} htmlFor="mon-resend" help={t('While it stays down; never when left empty.')}>
            <input id="mon-resend" type="number" min={0} max={1000} value={m.resend_interval ?? ''} onChange={e => set('resend_interval', num(e.target.value))} />
          </Field>
          {(m.type === 'http' || m.type === 'tcp') && (
            <Field label={t('Certificate warning (days)')} htmlFor="mon-cert" help={t('Warn this many days before the certificate expires.')}>
              <input id="mon-cert" type="number" min={0} max={365} value={m.cert_expiry_days ?? ''} placeholder="14" onChange={e => set('cert_expiry_days', num(e.target.value))} />
            </Field>
          )}
        </div>
        <Check label={t('Upside down: up when the check fails')} checked={!!m.upside_down} onChange={v => set('upside_down', v || undefined)} />
        <Field label={t('Notification channels')}>
          <div className="mon-checks">
            {(channels.data?.channels ?? []).map(c => (
              <Check key={c.id} label={c.name} hint={c.type} checked={(m.channels ?? []).includes(c.id)} onChange={v => set('channels', toggle(m.channels, c.id, v))} />
            ))}
            {channels.data && channels.data.channels.length === 0 && (
              <p className="muted-text">{t('No notification channel yet: alerts reach the people on call only.')}</p>
            )}
          </div>
        </Field>
      </Section>

      <Section title={t('Tags')}>
        <TagEditor value={m.tags ?? []} known={tags.data?.tags ?? []} onChange={v => set('tags', v.length ? v : undefined)} />
      </Section>

      {problem && <p className="operation-error" role="alert">{problem}</p>}
      <div className="mon-form-foot">
        <button type="button" className="button" onClick={cancel} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" className="button primary" disabled={busy || (!!existing && !changed)}>{existing ? t('Save') : t('Add monitor')}</button>
      </div>
    </form>
  )
}

function HTTPSection({ m, setHTTP }: { m: Monitor; setHTTP: (p: Partial<NonNullable<Monitor['http']>>) => void }) {
  const { t } = useI18n()
  const h = m.http ?? {}
  const [mode, setMode] = useState<'none' | 'present' | 'absent' | 'json'>(h.json_query ? 'json' : h.keyword ? (h.keyword_absent ? 'absent' : 'present') : 'none')
  return (
    <Section title={t('HTTP request')}>
      <div className="form-row">
        <Field label={t('Method')} htmlFor="mon-method">
          <select id="mon-method" value={h.method ?? 'GET'} onChange={e => setHTTP({ method: e.target.value === 'GET' ? undefined : e.target.value })}>
            {['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'].map(x => <option key={x}>{x}</option>)}
          </select>
        </Field>
        <Field label={t('Accepted status codes')} htmlFor="mon-codes" help={t('Comma-separated, such as 200-299, 301.')}>
          <input id="mon-codes" value={(h.accepted_status ?? []).join(', ')} placeholder="200-299" onChange={e => setHTTP({ accepted_status: list(e.target.value) })} />
        </Field>
        <Field label={t('Maximum redirects')} htmlFor="mon-redirects">
          <input id="mon-redirects" type="number" min={0} max={20} value={h.max_redirects ?? ''} placeholder="10" onChange={e => setHTTP({ max_redirects: num(e.target.value) })} />
        </Field>
      </div>
      <Field label={t('The answer must')} htmlFor="mon-match">
        <select id="mon-match" value={mode} onChange={e => {
          const v = e.target.value as typeof mode
          setMode(v)
          if (v === 'none') setHTTP({ keyword: undefined, keyword_absent: undefined, keyword_regex: undefined, json_query: undefined })
          if (v === 'present' || v === 'absent') setHTTP({ json_query: undefined, keyword_absent: v === 'absent' || undefined })
          if (v === 'json') setHTTP({ keyword: undefined, keyword_absent: undefined, keyword_regex: undefined, json_query: h.json_query ?? { path: '', value: '' } })
        }}>
          <option value="none">{t('Only have an accepted status')}</option>
          <option value="present">{t('Contain a keyword')}</option>
          <option value="absent">{t('Not contain a keyword')}</option>
          <option value="json">{t('Match a JSON query')}</option>
        </select>
      </Field>
      {(mode === 'present' || mode === 'absent') && (
        <div className="form-row">
          <Field label={t('Keyword')} htmlFor="mon-keyword"><input id="mon-keyword" required value={h.keyword ?? ''} onChange={e => setHTTP({ keyword: e.target.value || undefined })} /></Field>
          <Check label={t('A regular expression')} checked={!!h.keyword_regex} onChange={v => setHTTP({ keyword_regex: v || undefined })} />
        </div>
      )}
      {mode === 'json' && (
        <div className="form-row">
          <Field label={t('Path')} htmlFor="mon-jpath" help={t('Such as status or data.items[0].state')}>
            <input id="mon-jpath" required value={h.json_query?.path ?? ''} spellCheck={false} onChange={e => setHTTP({ json_query: { ...h.json_query!, path: e.target.value } })} />
          </Field>
          <Field label={t('Operator')} htmlFor="mon-jop">
            <select id="mon-jop" value={h.json_query?.operator ?? '=='} onChange={e => setHTTP({ json_query: { ...h.json_query!, operator: e.target.value === '==' ? undefined : e.target.value } })}>
              {operators.map(o => <option key={o}>{o}</option>)}
            </select>
          </Field>
          <Field label={t('Value')} htmlFor="mon-jval">
            <input id="mon-jval" value={h.json_query?.value ?? ''} onChange={e => setHTTP({ json_query: { ...h.json_query!, value: e.target.value } })} />
          </Field>
        </div>
      )}
      <Field label={t('Headers')} htmlFor="mon-headers" help={t('One per line, as Name: value.')}>
        <textarea id="mon-headers" rows={2} spellCheck={false} value={Object.entries(h.headers ?? {}).map(([k, v]) => `${k}: ${v}`).join('\n')}
          onChange={e => setHTTP({ headers: headers(e.target.value) })} />
      </Field>
      {h.method && h.method !== 'GET' && h.method !== 'HEAD' && (
        <Field label={t('Body')} htmlFor="mon-body">
          <textarea id="mon-body" rows={3} spellCheck={false} value={h.body ?? ''} onChange={e => setHTTP({ body: e.target.value || undefined })} />
        </Field>
      )}
      <div className="form-row">
        <Field label={t('Basic authentication user')} htmlFor="mon-buser">
          <input id="mon-buser" value={h.basic_auth?.username ?? ''} autoComplete="off" onChange={e => setHTTP({ basic_auth: e.target.value ? { ...h.basic_auth, username: e.target.value } : undefined })} />
        </Field>
        {h.basic_auth && (
          <Field label={t('Password file')} htmlFor="mon-bpass" help={t('A file name in the probes’ secrets directory, never the password.')}>
            <input id="mon-bpass" value={h.basic_auth.password_file ?? ''} onChange={e => setHTTP({ basic_auth: { ...h.basic_auth!, password_file: e.target.value || undefined } })} />
          </Field>
        )}
        <Field label={t('Bearer token file')} htmlFor="mon-bearer" help={t('A file name in the probes’ secrets directory.')}>
          <input id="mon-bearer" value={h.bearer_token_file ?? ''} onChange={e => setHTTP({ bearer_token_file: e.target.value || undefined })} />
        </Field>
      </div>
      <Check label={t('Accept any certificate')} checked={!!h.ignore_tls} onChange={v => setHTTP({ ignore_tls: v || undefined })} />
    </Section>
  )
}

function Credentials({ value, onChange }: { value?: { username?: string; password_file?: string }; onChange: (v: { username?: string; password_file?: string }) => void }) {
  const { t } = useI18n()
  return (
    <div className="form-row">
      <Field label={t('User')} htmlFor="mon-cuser"><input id="mon-cuser" autoComplete="off" value={value?.username ?? ''} onChange={e => onChange({ ...value, username: e.target.value || undefined })} /></Field>
      <Field label={t('Password file')} htmlFor="mon-cpass" help={t('A file name in the probes’ secrets directory, never the password.')}>
        <input id="mon-cpass" value={value?.password_file ?? ''} onChange={e => onChange({ ...value, password_file: e.target.value || undefined })} />
      </Field>
    </div>
  )
}

function TagEditor({ value, known, onChange }: { value: MonitorTag[]; known: TagView[]; onChange: (v: MonitorTag[]) => void }) {
  const { t } = useI18n()
  const [name, setName] = useState('')
  const [val, setVal] = useState('')
  const colours = new Map(known.map(k => [k.name, k.color]))
  const add = () => {
    const n = name.trim()
    if (!n || value.some(x => x.name === n && (x.value ?? '') === val.trim())) return
    onChange([...value, { name: n, value: val.trim() || undefined }])
    setName('')
    setVal('')
  }
  return (
    <div className="mon-tags">
      <span className="tag-list">
        {value.map((x, i) => (
          <Tag key={i} name={x.name} value={x.value} color={colours.get(x.name)} removeLabel={t('Remove tag {name}', { name: x.name })}
            onRemove={() => onChange(value.filter((_, j) => j !== i))} />
        ))}
        {value.length === 0 && <span className="muted-text">{t('No tags')}</span>}
      </span>
      <div className="mon-tag-add">
        <input list="mon-known-tags" value={name} placeholder={t('Tag')} aria-label={t('Tag')} onChange={e => setName(e.target.value)}
          onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } }} />
        <datalist id="mon-known-tags">{known.map(k => <option key={k.name} value={k.name} />)}</datalist>
        <input value={val} placeholder={t('Value (optional)')} aria-label={t('Value (optional)')} onChange={e => setVal(e.target.value)}
          onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } }} />
        <button type="button" className="button btn-sm" onClick={add} disabled={!name.trim()}>{t('Add tag')}</button>
      </div>
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <fieldset className="mon-card mon-form-section">
      <legend className="mon-section-title">{title}</legend>
      {children}
    </fieldset>
  )
}

export function Check({ label, hint, checked, onChange }: { label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className="checkbox-row">
      <input type="checkbox" checked={checked} onChange={e => onChange(e.target.checked)} />
      <span>{label}</span>
      {hint && <small className="muted-text">{hint}</small>}
    </label>
  )
}

function keepCommon(x: Monitor): Partial<Monitor> {
  return { id: x.id, name: x.name, description: x.description, locations: x.locations, tags: x.tags, channels: x.channels, severity: x.severity, parent: x.parent }
}

function num(s: string): number | undefined {
  if (s.trim() === '') return undefined
  const n = Number(s)
  return Number.isFinite(n) ? n : undefined
}

function lines(s: string): string[] | undefined {
  const out = s.split('\n').map(x => x.trim()).filter(Boolean)
  return out.length ? out : undefined
}

function list(s: string): string[] | undefined {
  const out = s.split(',').map(x => x.trim()).filter(Boolean)
  return out.length ? out : undefined
}

function headers(s: string): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  for (const line of s.split('\n')) {
    const at = line.indexOf(':')
    if (at > 0) out[line.slice(0, at).trim()] = line.slice(at + 1).trim()
  }
  return Object.keys(out).length ? out : undefined
}

function toggle(list: string[] | undefined, id: string, on: boolean): string[] | undefined {
  const out = (list ?? []).filter(x => x !== id)
  if (on) out.push(id)
  return out.length ? out : undefined
}

// clean drops the keys whose value is undefined, and gives undefined for an object left empty.
function clean<T extends object>(o: T): T | undefined {
  const out = Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined)) as T
  return Object.keys(out).length ? out : undefined
}

// tidy sends what the type uses, without the empty parts.
function tidy(m: Monitor): Monitor {
  const out: Monitor = { ...m }
  for (const k of ['http', 'tcp', 'ping', 'dns', 'registry', 'git', 'rdap'] as const) {
    if (k !== m.type) delete out[k]
  }
  if (m.type === 'push' || m.type === 'group') delete out.target
  return out
}
