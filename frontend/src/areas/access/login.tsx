// The login Beacon keeps for a database's account or a Telnet device's.
import { useI18n } from '../../lib/i18n'
import { useCalled } from '../../lib/session'
import { LinkedItem } from '../vault/link'
import type { VaultLink } from '../vault/shared'

// LoginKept says whether a login is kept and where it is from: typed, by whom and when, or a vault item, and when the
// item's value last came.
export function LoginKept({ login }: { login: { login_set?: boolean; login_set_at?: string; login_set_by?: string; link?: VaultLink } }) {
  const { t, format } = useI18n()
  const called = useCalled()
  if (!login.login_set) return <span className="pill-status warning">{t('Not kept')}</span>
  const at = login.link?.pushed_at ?? login.login_set_at
  return (
    <span className="last-check">
      {login.link ? <LinkedItem link={login.link} /> : <span className="pill-status success">{t('Kept by Beacon')}</span>}
      {at && <small title={format.dateTime(at)}>{login.link ? t('Last updated {when}', { when: format.relative(at) })
        : t('Set by {who} {when}', { who: called(login.login_set_by) || '–', when: format.relative(at) })}</small>}
    </span>
  )
}
