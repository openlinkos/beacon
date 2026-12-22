import assert from 'node:assert/strict'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import test from 'node:test'
import { refusedText } from './words.ts'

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
