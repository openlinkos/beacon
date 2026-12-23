import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { functionSettings, settingsFor } from './settings-search.ts'

const read = file => readFileSync(new URL(file, import.meta.url), 'utf8')
const pages = { '/ssh-access': '../access/ssh-access.tsx', '/notification-rules': '../monitoring/notification-rules.tsx', '/vault/settings': '../vault/tools.tsx' }

test('every setting is on its page', () => {
  for (const s of functionSettings) {
    const source = read(pages[s.path])
    for (const text of [s.group, s.label]) assert.ok(source.includes(`t('${text}')`), `${s.path} has no ${text}`)
    if (s.field) assert.ok(source.includes(`path: '${s.field}', label: t('${s.label}')`), `${s.path} has no field ${s.field}`)
  }
})

test('a setting is found by its name, its group and a word for it', () => {
  const words = { 'Keep sessions for': 'K', Retention: 'R', Recordings: 'V', Recipients: 'P' }
  const t = text => words[text] ?? text
  const fields = q => settingsFor(q, functionSettings, t).map(s => s.path + '#' + (s.field ?? ''))
  assert.deepEqual(fields('retention'), ['/ssh-access#ssh.keep'])
  assert.deepEqual(fields(' Recording '), ['/ssh-access#ssh.keep', '/ssh-access#ssh.recordings'])
  assert.deepEqual(fields('recipients'), ['/notification-rules#', '/notification-rules#escalation.critical.buzz'])
  assert.deepEqual(fields('  '), [])
})
