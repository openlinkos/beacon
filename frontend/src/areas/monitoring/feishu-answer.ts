// What Feishu last answered about an app that is being created (last_answer), in the reader's words: whether nobody has
// confirmed yet or something is wrong. Being asked too often is Beacon's to mend, so it reads as not confirmed. Before
// the first answer, and for a word this console does not know, there is nothing to say.
export function lastAnswer(t: (s: string) => string, answer?: string): string {
  switch (answer) {
    case 'pending':
    case 'slow_down': return t('Not confirmed in Feishu yet')
    case 'unreachable': return t('No answer from Feishu')
    case 'empty': return t('Empty answer from Feishu')
  }
  return ''
}
