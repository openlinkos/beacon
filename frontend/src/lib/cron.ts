// cronWords says in words the cron expressions people write most: every so many minutes or hours, and at one time on
// every day, on days of the week or on days of the month. The rest are null, for the reader to have as written.

type T = (text: string, vars?: Record<string, string | number>) => string

const weekdays = (t: T) => [t('Sun'), t('Mon'), t('Tue'), t('Wed'), t('Thu'), t('Fri'), t('Sat')]

// numbers is a list such as 1,3 or 1-5 within its bounds; null for anything else.
function numbers(field: string, min: number, max: number): number[] | null {
  const out: number[] = []
  for (const part of field.split(',')) {
    const [, from, to] = /^(\d{1,2})(?:-(\d{1,2}))?$/.exec(part) ?? []
    if (from === undefined || Number(from) < min || Number(to ?? from) > max || Number(to ?? from) < Number(from)) return null
    for (let n = Number(from); n <= Number(to ?? from); n++) out.push(n)
  }
  return out
}

// step is the 5 of */5, when it divides the whole, so that the time between two is always the same.
function step(field: string, whole: number): number | null {
  const n = Number(/^\*\/(\d{1,2})$/.exec(field)?.[1] ?? 0)
  return n > 0 && whole % n === 0 ? n : null
}

export function cronWords(t: T, expression: string): string | null {
  const fields = expression.trim().split(/\s+/)
  const [minute, hour, day, month, weekday] = fields
  if (fields.length !== 5 || month !== '*') return null
  if (day === '*' && weekday === '*') {
    if (hour === '*') {
      if (minute === '*') return t('Every {count} minutes', { count: 1 })
      const every = step(minute, 60)
      if (every) return t('Every {count} minutes', { count: every })
      return minute === '0' ? t('Every hour') : null
    }
    const every = minute === '0' ? step(hour, 24) : null
    if (every) return t('Every {count} hours', { count: every })
  }
  if (!/^\d{1,2}$/.test(minute) || !/^\d{1,2}$/.test(hour) || Number(minute) > 59 || Number(hour) > 23) return null
  const time = hour.padStart(2, '0') + ':' + minute.padStart(2, '0')
  if (day === '*' && weekday === '*') return t('Every day at {time}', { time })
  if (day === '*') {
    const days = numbers(weekday, 0, 7)?.map(d => d % 7)
    if (!days) return null
    if (weekday === '1-5') return t('Mon to Fri at {time}', { time })
    return t('Every {days} at {time}', { days: [...new Set(days)].map(d => weekdays(t)[d]).join(t(', ')), time })
  }
  const days = weekday === '*' ? numbers(day, 1, 31) : null
  return days && t('On day {days} at {time}', { days: days.join(t(', ')), time })
}
