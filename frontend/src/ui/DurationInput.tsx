// DurationInput is a length of time, typed as a number with its unit beside it: minutes, hours or days, and seconds
// where the setting is that short or its value has them. never is the word for nought, chosen among the units, where
// nought turns the thing off. The value is Beacon's own writing of it (lib/duration.ts), changed only when edited.
import { useState } from 'react'
import { goDuration, splitDuration } from '../lib/duration'
import type { DurationUnit } from '../lib/duration'
import { useI18n } from '../lib/i18n'

const first: Record<DurationUnit, string> = { s: '30', m: '10', h: '1', d: '1' } // the number a unit begins with

export function DurationInput({ id, value, onChange, disabled, never, seconds }: {
  id: string
  value: string
  onChange: (value: string) => void
  disabled?: boolean
  never?: string
  seconds?: boolean
}) {
  const { t } = useI18n()
  // what is typed stands as it was typed (60 minutes, not 1 hour) while it is what the form holds
  const [typed, setTyped] = useState<{ n: string; unit: DurationUnit } | null>(null)
  const { n, unit } = typed && goDuration(typed.n, typed.unit) === value ? typed : splitDuration(value)
  const off = never !== undefined && n === '0' && typed?.n !== '0'
  const put = (n: string, unit: DurationUnit) => { setTyped({ n, unit }); onChange(goDuration(n, unit)) }
  const turnOff = () => { setTyped(null); onChange('0s') }
  const words: [DurationUnit, string][] = [['s', t('seconds')], ['m', t('minutes')], ['h', t('hours')], ['d', t('days')]]
  return (
    <span className="duration-input" data-off={off || undefined}>
      {!off && (
        <input id={id} type="number" inputMode="numeric" min={1} step="any" required value={n} disabled={disabled}
          onChange={e => put(e.target.value, unit)} onBlur={() => { if (never !== undefined && typed && Number(typed.n || NaN) === 0) turnOff() }} />
      )}
      <select id={off ? id : undefined} aria-label={off ? undefined : t('Unit')} value={off ? '' : unit} disabled={disabled}
        onChange={e => (e.target.value === '' ? turnOff() : put(off ? first[e.target.value as DurationUnit] : n, e.target.value as DurationUnit))}>
        {never !== undefined && <option value="">{never}</option>}
        {words.filter(([u]) => u !== 's' || seconds || unit === 's').map(([u, word]) => <option key={u} value={u}>{word}</option>)}
      </select>
    </span>
  )
}
