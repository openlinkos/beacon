// The owner's rules for new sign-in passwords (Settings › Security, security.password), as the pages that
// ask for a new password show them: joining, setting Beacon up, a reset link and My account. The server
// checks them (GET /me and GET /links/{code} say what they are); a refusal names the rule it broke.
import { ApiError, errorText } from '../../lib/api'
import { useI18n } from '../../lib/i18n'

export type PasswordRules = { min_length: number; min_character_kinds: number; min_strength: number; refuse_breached: boolean }

// minLength is the fewest characters the rules take, for the input's own check.
export function minLength(rules?: PasswordRules): number {
  return Math.max(10, rules?.min_length ?? 10)
}

// PasswordRulesHelp says what a new password must be.
export function PasswordRulesHelp({ rules }: { rules?: PasswordRules }) {
  const { t } = useI18n()
  const parts = [t('At least {count} characters; not your username, not one of the commonest passwords.', { count: minLength(rules) })]
  if (rules && rules.min_character_kinds > 0) parts.push(t('At least {count} of these: lower case, upper case, digits, symbols.', { count: rules.min_character_kinds }))
  if (rules && rules.min_strength > 0) parts.push(t('Hard to guess: a strength of at least {score} of 4, as the vault scores passwords.', { score: rules.min_strength }))
  if (rules?.refuse_breached) parts.push(t('Not found in known data breaches: Beacon asks Have I Been Pwned with the first five characters of its SHA-1 hash only.'))
  return <>{parts.join(' ')}</>
}

// usePasswordProblem says why a new password was refused, in the console's words.
export function usePasswordProblem(): (err: unknown) => string | null {
  const { t } = useI18n()
  return err => {
    if (!(err instanceof ApiError)) return null
    switch (err.code) {
      case 'password.weak': return t('At least 10 characters; not your username, not one of the commonest passwords.')
      case 'password.too_short': return t('The password is shorter than the sign-in password rules ask for.')
      case 'password.too_few_kinds': return t('The password needs more kinds of character: lower case, upper case, digits, symbols.')
      case 'password.too_guessable': return t('The password is too easy to guess; a longer one of unrelated words is stronger.')
      case 'password.breached': return t('The password appears in known data breaches; choose another.')
      case 'password.check_unavailable': return t('The password could not be checked against known breaches just now; try again in a minute.')
    }
    return null
  }
}

// passwordProblemText is a refusal's words, or the error's own.
export function passwordProblemText(problem: (err: unknown) => string | null, err: unknown): string {
  return problem(err) ?? errorText(err)
}
