// Every address inside the console is opened by the router: a plain <a href> to one, or location.assign,
// loads the whole console again and closes the terminals that are open. This reads the sources for them.
//
// Run with: node --experimental-strip-types --test src/lib/links.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

const src = fileURLToPath(new URL('..', import.meta.url))
const files = readdirSync(src, { recursive: true, withFileTypes: true })
  .filter(f => f.isFile() && /\.tsx?$/.test(f.name))
  .map(f => join(f.parentPath, f.name))

// Those that mean to load the console again, by file: signing in after the connection was lost, and
// signing out, which leaves nothing of the person in memory.
const reloads = { 'main.tsx': ['<a className="button primary" href={signIn}>'], 'shell.tsx': ["location.assign(href('/sign-in'))"] }

// tagAt is the tag that starts at i, to the > that closes it rather than one in an expression or a string.
function tagAt(text, i) {
  let depth = 0
  let quote = ''
  for (let j = i; j < text.length; j++) {
    const c = text[j]
    if (quote) {
      if (c === '\\') j++
      else if (c === quote) quote = ''
    } else if (c === '"' || c === "'" || c === '`') quote = c
    else if (c === '{') depth++
    else if (c === '}') depth--
    else if (c === '>' && depth === 0) return text.slice(i, j + 1)
  }
  return text.slice(i)
}

// leaves reports whether an anchor's address is outside the console, or opens or saves something beside it.
function leaves(tag) {
  if (/\s(target|download)=/.test(tag)) return true
  const literal = /\shref="([^"]*)"/.exec(tag)
  return !!literal && !/^\/(workspace|console)(\/|$)/.test(literal[1])
}

function found(text) {
  const out = []
  for (const m of text.matchAll(/<a\s/g)) {
    const tag = tagAt(text, m.index)
    if (!leaves(tag)) out.push(tag)
  }
  for (const m of text.matchAll(/location\.(?:assign|replace)\(href\([^\n]*?\)\)|location\.href\s*=[^=][^\n]*/g)) out.push(m[0])
  return out
}

test('the check finds what loads the console again, and nothing else', () => {
  assert.equal(found("<a className=\"button\" href={href('/jobs')} onClick={e => e.stopPropagation()}>").length, 1)
  assert.equal(found('<a\n  href="/workspace/jobs">').length, 1)
  assert.equal(found("location.href = href('/jobs/' + id)").length, 1)
  assert.equal(found("location.assign(href('/jobs'))").length, 1)
  assert.deepEqual(found("<Link href={href('/jobs')}><a href=\"#main\"><a href={docs} target=\"_blank\"><a href={apiURL('/x')} download=\"x\"><a href=\"/\">"), [])
})

test('addresses inside the console go through Link or navigate()', () => {
  const bad = []
  for (const file of files) {
    const name = relative(src, file).replaceAll('\\', '/')
    if (name === 'navigation.tsx') continue // Link itself
    const text = readFileSync(file, 'utf8')
    for (const what of found(text)) {
      if (!reloads[name]?.includes(what)) bad.push(`${name}:${text.slice(0, text.indexOf(what)).split('\n').length}: ${what}`)
    }
  }
  assert.deepEqual(bad, [], 'use <Link href> (lib/router) for a page of the console, and navigate() in code')
})
