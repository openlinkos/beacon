// Label matchers as Alertmanager has them, which silences, inhibit rules and notification rules all choose alerts
// by: a label's name, an operator (= equals, != does not equal, =~ matches the regular expression, !~ does not match
// it) and a value. The API takes and answers them as texts (severity="critical"); a silence answers Alertmanager's
// objects. MatcherRows is the form's part for them, a row each, added and removed.
import { Icon } from '../../icons'
import { useI18n } from '../../lib/i18n'

export const operators = ['=', '!=', '=~', '!~'] as const
export type Operator = (typeof operators)[number]
export type Matcher = { name: string; op: Operator; value: string }
export type MatcherObject = { name: string; value: string; isRegex?: boolean; isEqual?: boolean }

// The labels Beacon's own alerts have, offered while a name is typed.
const knownLabels = ['alertname', 'severity', 'service', 'machine', 'rule', 'location', 'instance', 'job', 'sender']

// matcherText is a matcher as the API takes it.
export function matcherText(m: Matcher): string {
  return m.name.trim() + m.op + JSON.stringify(m.value)
}

// parseMatcher reads a matcher's text; what is no matcher is a name alone, for the person to finish.
export function parseMatcher(text: string): Matcher {
  const m = /^\s*([^=!~\s]+)\s*(=~|!~|!=|=)\s*(.*?)\s*$/.exec(text)
  if (!m) return { name: text.trim(), op: '=', value: '' }
  let value = m[3]
  if (value.startsWith('"')) {
    try { value = String(JSON.parse(value)) } catch { value = value.replace(/^"|"$/g, '') }
  }
  return { name: m[1], op: m[2] as Operator, value }
}

// matcherOf is a silence's matcher, which the API answers as Alertmanager's object.
export function matcherOf(m: MatcherObject): Matcher {
  const equal = m.isEqual !== false
  return { name: m.name, op: m.isRegex ? (equal ? '=~' : '!~') : (equal ? '=' : '!='), value: m.value }
}

// complete are the matchers that are filled in, as texts.
export function complete(list: Matcher[]): string[] {
  return list.filter(m => m.name.trim()).map(matcherText)
}

// MatcherTags shows matchers in a row: the name, the operator and the value of each.
export function MatcherTags({ matchers }: { matchers: Matcher[] }) {
  return (
    <span className="tag-list">
      {matchers.map((m, i) => <span key={i} className="tag matcher-tag"><span>{m.name}</span><span className="matcher-op">{m.op}</span><span className="tag-value">{m.value || '""'}</span></span>)}
    </span>
  )
}

export function MatcherRows({ id, value, onChange, disabled }: { id: string; value: Matcher[]; onChange: (v: Matcher[]) => void; disabled?: boolean }) {
  const { t } = useI18n()
  const put = (i: number, change: Partial<Matcher>) => onChange(value.map((m, at) => (at === i ? { ...m, ...change } : m)))
  return (
    <div className="matcher-rows">
      {value.map((m, i) => (
        <div key={i} className="matcher-row">
          <input id={i === 0 ? id : undefined} aria-label={t('Label')} placeholder={t('Label')} list={id + '-labels'} spellCheck={false} autoComplete="off" value={m.name} disabled={disabled} onChange={e => put(i, { name: e.target.value })} />
          <select aria-label={t('Comparison')} value={m.op} disabled={disabled} onChange={e => put(i, { op: e.target.value as Operator })}>
            {operators.map(op => <option key={op} value={op}>{op}</option>)}
          </select>
          <input aria-label={t('Value')} placeholder={m.op.endsWith('~') ? t('Regular expression') : t('Value')} spellCheck={false} autoComplete="off" value={m.value} disabled={disabled} onChange={e => put(i, { value: e.target.value })} />
          {!disabled && <button type="button" className="icon-btn" aria-label={t('Remove matcher')} onClick={() => onChange(value.filter((_, at) => at !== i))}><Icon name="x" size="xs" /></button>}
        </div>
      ))}
      <datalist id={id + '-labels'}>{knownLabels.map(l => <option key={l} value={l} />)}</datalist>
      {!disabled && value.length < 20 && (
        <div><button type="button" className="button btn-sm" onClick={() => onChange([...value, { name: '', op: '=', value: '' }])}><Icon name="plus" size="xs" /><span>{t('Add matcher')}</span></button></div>
      )}
    </div>
  )
}
