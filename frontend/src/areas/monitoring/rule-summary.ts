// What a list says of an alert rule in a line. A rule's summary is a template (CPU usage is high on
// {{ $labels.host }}), filled in for each alert; a list shows it without its variables, when it still reads
// as a line without them, and the rule's name otherwise.

const variable = String.raw`\{\{[^{}]*\}\}`
// a variable the line begins with, with the words that tie it on in Chinese (at … on, the host … of)
const leading = new RegExp(String.raw`^(?:\u5728|\u4e3b\u673a)?\s*${variable}\s*(?:\u4e0a\u7684|\u4e0a|\u7684)?[\s:\uff1a,\uff0c·-]*`)
// a variable the line ends with, with the mark or the preposition before it
const trailing = new RegExp(String.raw`[\s:\uff1a,\uff0c(\uff08-]*(?:\b(?:on|in|at|of|for|from|by|to|with)\s*)?${variable}[\s.\u3002)\uff09%]*$`, 'i')

// plainSummary is a summary without its variables, or nothing when one stands in the middle of it, or when what
// is left began with the variable as its subject (an English line that now starts with a small letter) or ends
// on a word that led to it.
export function plainSummary(summary: string | undefined): string {
  let out = (summary ?? '').trim()
  for (;;) {
    const next = out.replace(trailing, '').replace(leading, '').trim()
    if (next === out) break
    out = next
  }
  // (a Chinese line may begin with a Latin word: conntrack …)
  // a line that now ends on a word that wanted the variable after it (Load is) is no line either
  if (/[{}]/.test(out) || (/^[a-z]/.test(out) && !/[^\x00-\x7f]/.test(out)) || /\b(?:is|are|was|were|has|have|the|a|an|and|or|than|on|in|at|of|for|from|by|to|with)$/i.test(out)) return ''
  return out
}
