// What an entry of the operation log says (entries.ts), in the words and the time of whoever reads it: for the log, the
// timeline, and the activity of an agent and of a vault item.
import { say } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { jobReason } from '../../lib/healing'
import { useI18n } from '../../lib/i18n'
import { roleName } from '../../lib/session'
import { partText, scopeText } from '../../lib/words'
import { channelFieldWord } from '../monitoring/shared'
import { entryWords } from './entries'
import type { AuditEntry, Words } from './entries'

export function useWords(): Words {
  const { t, format } = useI18n()
  return {
    t, duration: format.duration, bytes: bytesText, fault: say, why: r => jobReason(t, r, r), scope: s => scopeText(t, s), part: k => partText(t, k), field: name => t(channelFieldWord('', name)),
    role: r => ({ readonly: t('Read only'), custom: t('Custom') } as Record<string, string>)[r] ?? roleName(t, r),
    time: x => (/^[\d-]{10}$/.test(x) ? format.date(x + 'T00:00') : format.moment(x)),
  }
}

// useEntryWords says what an entry was done to and its detail.
export function useEntryWords(): (e: AuditEntry) => { name: string; detail: string } {
  const words = useWords()
  return e => entryWords(e, words)
}
