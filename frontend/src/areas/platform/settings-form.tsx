// The form of a section of the settings, on whichever page has it: its fields in groups, saved together. It reads
// GET /settings/{section} and saves a merge patch of what changed with PATCH /settings/{section} and if_version, so
// that a change made meanwhile is refused rather than overwritten. The API's settings.invalid answer has one
// complaint a line; each line that names a field goes under it.
import { useEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { api, ApiError, errorText, say, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useForm } from '../../lib/panels'
import { useLocation } from '../../lib/router'
import { useCan } from '../../lib/session'
import { Changed, DurationInput, Field, SkeletonRows, toast, useDraft } from '../../ui'
import type { Labels } from '../../ui'
import { GivenField, LinkedSecret, brings, useSecretSources } from '../vault/linked-secrets'
import type { ItemType, VaultLink } from '../vault/shared'
import { SettingsGroup, SettingsPage } from './parts'

export type Section = {
  version: number
  section: string
  settings: Record<string, unknown>
  configured_secrets?: Record<string, boolean>
  links?: Record<string, VaultLink> // the vault items its secrets come from, by the secret's key
  destinations?: Record<string, string> // where those that may come from one are sent
}

// Read is a setting as text, by its path.
type Read = (path: string) => string

export type FieldDef = {
  path: string // key.sub within the section's settings
  off?: string // for a bool: what the list at path has while it is off
  label: string
  help?: string
  kind: 'text' | 'number' | 'bool' | 'duration' | 'list' | 'select' | 'secret'
  options?: [string, string][]
  secret?: string // the secret's key, for kind secret
  configured?: string // the configured_secrets flag that says it is set
  moved?: (was: Read, now: Read) => boolean // whether the form sends the secret to another server than the saved settings do
  user?: string // the user name a password goes with: without one there is none, and the one kept is cleared
  items?: ItemType[] // for a secret: the kinds of vault items it may come from
  with?: string // for a secret: the other whose item gives this one too, as its user name
  only?: [string, string] // shown only while that other field has that value
  never?: string // the word for a duration of nought, where nought turns it off
  seconds?: boolean // a duration that may be under a minute
}

export type GroupDef = {
  title: string
  fields: FieldDef[]
  configured?: string // the flag that says the service it is about is set up
  more?: ReactNode // after its fields: where a setting that belongs beside them is
}

// ListInput is a list, one a line, as typed until the field is left.
function ListInput({ id, value, onChange, disabled }: { id: string; value: string[]; onChange: (v: string[]) => void; disabled: boolean }) {
  const [text, setText] = useState<string | null>(null)
  return (
    <textarea id={id} className="mono-textarea" rows={3} value={text ?? value.join('\n')} disabled={disabled} spellCheck={false}
      onChange={e => { setText(e.target.value); onChange(e.target.value.split('\n').map(s => s.trim()).filter(Boolean)) }} onBlur={() => setText(null)} />
  )
}

function get(obj: Record<string, unknown>, path: string): unknown {
  return path.split('.').reduce<unknown>((o, k) => (o && typeof o === 'object' ? (o as Record<string, unknown>)[k] : undefined), obj)
}

function patchFor(path: string, value: unknown): Record<string, unknown> {
  const keys = path.split('.')
  const out: Record<string, unknown> = {}
  let cur = out
  keys.forEach((k, i) => {
    if (i === keys.length - 1) cur[k] = value
    else { cur[k] = {}; cur = cur[k] as Record<string, unknown> }
  })
  return out
}

// fieldErrors puts each line of a settings.invalid answer under the field whose key it begins with
// (feishu.on_call: …, pushover.retry must …), the longest key first; the rest stay above the form.
function fieldErrors(message: string, keys: string[]): { byKey: Record<string, string>; rest: string[] } {
  const byKey: Record<string, string> = {}
  const rest: string[] = []
  for (const line of message.split('\n').map(l => l.trim()).filter(Boolean)) {
    const key = keys.filter(k => k && line.startsWith(k) && /^[\s:.[]/.test(line.slice(k.length))).sort((a, b) => b.length - a.length)[0]
    if (key) byKey[key] = (byKey[key] ? byKey[key] + '\n' : '') + say(line)
    else rest.push(say(line))
  }
  return { byKey, rest }
}

function merge(a: Record<string, unknown>, b: Record<string, unknown>): Record<string, unknown> {
  const out = { ...a }
  for (const [k, v] of Object.entries(b)) {
    out[k] = v && typeof v === 'object' && !Array.isArray(v) && out[k] && typeof out[k] === 'object' ? merge(out[k] as Record<string, unknown>, v as Record<string, unknown>) : v
  }
  return out
}

// SettingsForm is a section's form under its page's heading, with what comes before it: while it is read, and if it
// cannot be; children come after the last group.
export function SettingsForm({ id, from, groups, children }: {
  id: string
  from: ReturnType<typeof useResource<Section>>
  groups: GroupDef[]
  children?: ReactNode
}) {
  const got = from.data?.section === id ? from.data : undefined
  return (
    <>
      {from.error && <p className="operation-error" role="alert">{errorText(from.error)}</p>}
      {!got && !from.error && <SkeletonRows rows={4} />}
      {got && <SettingsPage key={id}><Groups id={id} groups={groups} data={got} reload={from.reload}>{children}</Groups></SettingsPage>}
    </>
  )
}

// Groups is the form itself: the button stays at the foot of the window while there is more of the form below.
function Groups({ id, groups, data, reload, children }: { id: string; groups: GroupDef[]; data: Section; reload: () => Promise<unknown>; children?: ReactNode }) {
  const canSave = useCan('accounts:write')
  const { t } = useI18n()
  const [secrets, setSecrets] = useState<Record<string, string>>({})
  const from = useSecretSources()
  const [round, setRound] = useState(0) // the items chosen are of one round: the next begins as the settings stand
  const fields = groups.flatMap(g => g.fields).filter(f => f.path)
  const draft = useDraft<Record<string, unknown>>(Object.fromEntries(fields.map(f => [f.path, get(data.settings, f.path)])), data.version, from.chosen || Object.values(from.typed(secrets)).some(v => v !== ''))
  const { value: values, changed } = draft
  const [errors, setErrors] = useState<{ byKey: Record<string, string>; rest: string[] }>({ byKey: {}, rest: [] })
  const [busy, setBusy] = useState(false)
  const root = useRef<HTMLFormElement>(null)
  // the first field the API complains of may be out of sight
  useEffect(() => { if (Object.keys(errors.byKey).length) root.current?.querySelector('[data-invalid]')?.scrollIntoView({ block: 'center' }) }, [errors])
  // an address names the setting it is about, as the search's do
  const { hash } = new URL(useLocation())
  useEffect(() => {
    const at = hash && document.getElementById(decodeURIComponent(hash.slice(1)))
    if (!at || !root.current?.contains(at)) return
    const timer = setTimeout(() => { at.scrollIntoView({ block: 'center' }); at.focus({ preventScroll: true }) }, 50) // the page's own scroll comes first
    return () => clearTimeout(timer)
  }, [hash])
  const value = (path: string) => (path in values ? values[path] : get(data.settings, path))
  useForm(changed)
  const isSet = (f: FieldDef) => f.kind === 'secret' && (data.configured_secrets?.[f.configured ?? ''] ?? false)
  const hidden = (f: FieldDef) => !!f.only && value(f.only[0]) !== f.only[1]
  const alone = (f: FieldDef) => !!f.user && !value(f.user) && !from.item(f.secret!) // a password without its user name
  // giver is the secret whose item gives this field as well, now or by the link it has: it is shown, and not asked for
  const giver = (f: FieldDef) => {
    const of = groups.flatMap(g => g.fields).find(x => x.kind === 'secret' && (f.kind === 'secret' ? x.secret === f.with : x.user === f.path))
    if (!of || from.isTyped(of.secret!)) return undefined
    const item = from.item(of.secret!)
    if (item) return item.summary.username ? { value: item.summary.username } : undefined
    const linked = brings(data.links?.[of.secret!], f.kind === 'secret' ? f.secret! : 'username') && (f.kind === 'secret' || value(f.path))
    return linked ? { value: f.kind === 'secret' ? '' : String(value(f.path)) } : undefined
  }
  const moved = (f: FieldDef) => isSet(f) && !alone(f) && !!f.moved?.(p => String(get(data.settings, p) ?? ''), p => String(value(p) ?? ''))

  async function save(e: FormEvent) {
    e.preventDefault()
    setErrors({ byKey: {}, rest: [] })
    setBusy(true)
    let patch: Record<string, unknown> = {}
    const unseen = groups.flatMap(g => g.fields).filter(f => hidden(f) || giver(f)).map(f => f.path)
    for (const [path, v] of Object.entries(draft.own)) if (!unseen.includes(path)) patch = merge(patch, patchFor(path, v))
    const given = groups.flatMap(g => g.fields).filter(giver).map(f => f.secret)
    const secretPatch = Object.fromEntries(Object.entries(from.typed(secrets)).filter(([k, v]) => v !== '' && !given.includes(k)))
    for (const f of groups.flatMap(g => g.fields)) if (isSet(f) && alone(f) && !secretPatch[f.secret!]) secretPatch[f.secret!] = ''
    try {
      await draft.save((_, version) => api.patch('/settings/' + id, { if_version: version, settings: patch, secrets: Object.keys(secretPatch).length ? secretPatch : undefined, vault_secrets: from.body() }))
      toast(t('Settings saved'))
      setSecrets({})
      setRound(n => n + 1)
      await reload()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'settings.invalid') {
        setErrors(fieldErrors(err.message, groups.flatMap(g => g.fields).flatMap(f => [f.path, f.secret ?? ''])))
      } else {
        setErrors({ byKey: {}, rest: [errorText(err)] })
      }
    } finally {
      setBusy(false)
    }
  }

  const labels: Labels<Record<string, unknown>> = Object.fromEntries(groups.flatMap(g => g.fields.map(f => [f.path, f.off ? g.title : f.options ? [f.label, (v: unknown) => f.options!.find(([x]) => x === v)?.[1] ?? String(v ?? '')] : f.label])).filter(([path]) => path))
  return (
    <form ref={root} onSubmit={e => void save(e)}>
      {groups.map(g => (
        <SettingsGroup key={g.title} title={g.title} status={g.configured && (data.configured_secrets?.[g.configured]
          ? <span className="pill-status success">{t('Set')}</span> : <span className="pill-status neutral">{t('Not set')}</span>)}>
          {g.fields.filter(f => !hidden(f)).map(f => {
            const fid = 'set-' + (f.off || f.path || f.secret)
            const set = (v: unknown) => draft.set({ [f.path]: v })
            const error = errors.byKey[f.path || f.secret || '']
            if (f.kind === 'bool') {
              const off = f.off ? (value(f.path) as string[] | null) ?? [] : []
              return (
                <label key={fid} className="choice">
                  <input id={fid} type="checkbox" checked={f.off ? !off.includes(f.off) : Boolean(value(f.path))} onChange={e => set(!f.off ? e.target.checked : e.target.checked ? off.filter(x => x !== f.off) : [...off, f.off].sort())} disabled={!canSave} />
                  <span className="choice-text"><span>{f.label}</span>{f.help && <small className="field-help">{f.help}</small>}</span>
                </label>
              )
            }
            const own = value(f.path)
            const given = giver(f) // it comes with the vault item of its password
            if (given) return <GivenField key={fid} label={f.label} value={given.value} error={error} />
            if (f.kind === 'secret') {
              const link = data.links?.[f.secret!]
              const kept = isSet(f) && !moved(f) && !link // one from the vault is not kept by leaving this empty
              const help = moved(f) ? t('The destination changed. Give its secrets again.') : kept && !alone(f) ? t('Set. Leave empty to keep it.') : f.help
              const input = (
                <input id={fid} type="password" autoComplete="off" required={moved(f) || !!link && !alone(f)} placeholder={kept ? '••••••••' : ''}
                  value={secrets[f.secret ?? ''] ?? ''} onChange={e => setSecrets({ ...secrets, [f.secret ?? '']: e.target.value })} disabled={!canSave} />
              )
              if (!f.items) return <Field key={fid} label={f.label} help={help} htmlFor={fid} error={error}>{input}</Field>
              return (
                <LinkedSecret key={fid + round} id={fid} name={f.secret!} label={f.label} help={help} types={f.items} link={link} goes={data.destinations?.[f.secret!]} stale={moved(f)} error={error} disabled={!canSave} onChange={from.take}>
                  {input}
                </LinkedSecret>
              )
            }
            return (
              <Field key={fid} label={f.label} help={f.help} htmlFor={fid} error={error}>
                {f.kind === 'select' ? (
                  <select id={fid} value={String(own || f.options?.[0]?.[0] || '')} onChange={e => set(e.target.value)} disabled={!canSave}>
                    {f.options?.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                  </select>
                ) : f.kind === 'number' ? (
                  <input id={fid} type="number" inputMode="numeric" min={0} className="mono-input setting-short" value={String(own ?? '')} disabled={!canSave}
                    onChange={e => set(e.target.value === '' ? 0 : Number(e.target.value))} />
                ) : f.kind === 'list' ? (
                  <ListInput id={fid} value={(own as string[] | null) ?? []} onChange={set} disabled={!canSave} />
                ) : f.kind === 'duration' ? (
                  <DurationInput id={fid} value={String(own ?? '')} onChange={set} disabled={!canSave} never={f.never} seconds={f.seconds} />
                ) : (
                  <input id={fid} value={String(own ?? '')} onChange={e => set(e.target.value)} disabled={!canSave} />
                )}
              </Field>
            )
          })}
          {g.more}
        </SettingsGroup>
      ))}
      {children}
      {canSave && (
        <footer className="settings-save">
          {draft.theirs ? <Changed draft={draft} labels={labels} /> : errors.rest.map((r, i) => <p key={i} className="operation-error" role="alert">{r}</p>)}
          <button type="submit" className="button primary" disabled={!changed || !from.ready || busy}>{t('Save')}</button>
          {changed && <button type="button" className="button" disabled={busy} onClick={() => { draft.reset(); setSecrets({}); setRound(n => n + 1); setErrors({ byKey: {}, rest: [] }) }}>{t('Discard')}</button>}
        </footer>
      )}
    </form>
  )
}
