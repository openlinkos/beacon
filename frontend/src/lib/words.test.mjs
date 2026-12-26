import assert from 'node:assert/strict'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import test from 'node:test'
import { accessOf, machineAccessText, refusedText } from './words.ts'

// scopes are what the pages of an area ask for, read from its routes: a text, or the name of one.
function scopes(area) {
  const read = file => readFileSync(new URL('../areas/' + area + '/' + file, import.meta.url), 'utf8')
  const source = read('index.tsx')
  const names = {}
  const value = text => text.split('+').map(part => /^'(.*)'$/.exec(part.trim())?.[1] ?? names[part.trim()]).join('')
  for (const from of [...[...source.matchAll(/ from '\.\/([\w-]+)'/g)].map(([, file]) => file + '.tsx').filter(file => existsSync(new URL('../areas/' + area + '/' + file, import.meta.url))).map(read), source]) {
    for (const [, name, text] of from.matchAll(/^(?:export )?const (\w+) = ((?:'[^']*'|\w+)(?: \+ '[^']*')?)$/gm)) names[name] = value(text)
  }
  return [...source.matchAll(/\{ path: [^\n]*? scope: ('[^']*'|\w+)/g)].map(([, text]) => value(text))
}

test('a page that is not for one\'s role says so in words, never with a scope', () => {
  const asked = new Set(readdirSync(new URL('../areas', import.meta.url), { withFileTypes: true }).filter(a => a.isDirectory() && a.name !== 'overview').flatMap(a => scopes(a.name)))
  assert.ok(asked.size > 8, [...asked].join())
  for (const scope of asked) {
    const said = refusedText(t => t, scope)
    assert.notEqual(said, 'Your role cannot open this page', scope)
    assert.doesNotMatch(said, /\w:\w/)
  }
  assert.equal(refusedText(t => t, 'some:thing'), 'Your role cannot open this page')
})

test('an access to all is said to cover clusters and databases, one from before to cover machines alone', () => {
  const said = (access, machines) => machineAccessText((s, v = {}) => s.replace(/\{(\w+)\}/g, (_, k) => v[k]), access, machines)
  assert.equal(said(accessOf({ machine_access: 'all' })), 'All machines, including machines added later')
  assert.equal(said(accessOf({ machine_access: 'all', everything: true })), 'All machines, clusters and databases, including those added later')
  assert.equal(said('every'), 'All machines, clusters and databases, including those added later')
  assert.equal(said('named', ['web-01', 'db-01']), 'Only web-01, db-01')
  assert.equal(said('named'), 'No machines')
  assert.equal(said('none'), 'No machines')
  assert.equal(said(undefined), '—')
})
