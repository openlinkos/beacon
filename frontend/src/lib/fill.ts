// fill puts the values in a text's placeholders. English has one word for one and another for more, and the texts are
// written for more: "{count} tokens" of one is "1 token", with the verb that follows, wherever a text counts
// something. Chinese has no such words, and a text whose one reads otherwise ("1 day ago", "Every hour") says so
// itself. internal/i18n/plural.go does the same for what the server writes.
export type Vars = Record<string, string | number>

const counted = /\{(\w+)\} ((?:(?!of )[a-z-]*[a-rt-z] )?)([a-z][a-z-]*s)\b(?!['’])( (?:are|were|have)\b)?/g
const alone = new Set(['is', 'was', 'has', 'its', 'as', 'this', 'us', 'less', 'access', 'status', 'always', 'does'])
const verbs: Record<string, string> = { are: 'is', were: 'was', have: 'has' }

// one is an English noun for one of what it names.
const one = (noun: string) => noun.endsWith('ies') ? noun.slice(0, -3) + 'y' : /(?:ss|sh|ch|x)es$/.test(noun) ? noun.slice(0, -2) : noun.slice(0, -1)

export function fill(text: string, vars?: Vars): string {
  if (!vars) return text
  return text
    .replace(counted, (whole, name: string, of: string, noun: string, verb?: string) =>
      String(vars[name]) !== '1' || alone.has(noun) ? whole : `{${name}} ${of}${one(noun)}${verb ? ' ' + verbs[verb.trim()] : ''}`)
    .replace(/\{([A-Za-z0-9_]+)\}/g, (whole, name: string) => (name in vars ? String(vars[name]) : whole))
}
