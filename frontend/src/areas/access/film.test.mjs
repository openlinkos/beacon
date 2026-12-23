// Tests of a recording's shortened clock (film.ts).
//
// Run with: node --experimental-strip-types --test src/areas/access/film.test.mjs.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { runInNewContext } from 'node:vm'
import { filmClock, momentOf } from './film.ts'

const near = (a, b) => assert.ok(Math.abs(a - b) < 1e-9, `${a} is not ${b}`)
// events at 1, 10, 11 and 31 seconds of the session: with a limit of 2 they come at 1, 3, 4 and 6 of the film
const v3 = ['{"version":3,"term":{"cols":80,"rows":24}}', '[1,"o","a"]', '[9,"o","b"]', '# a comment', '[1,"m","c"]', '[20,"o","d"]', '[0.'].join('\n')
const v2 = ['{"version":2,"width":80,"height":24}', '[1,"o","a"]', '[10,"o","b"]', '[11,"m","c"]', '[31,"o","d"]'].join('\n')

test('an event of the session comes at its moment of the film, in both formats', () => {
  for (const cast of [v3, v2]) {
    const c = filmClock(cast, 2)
    for (const [session, film] of [[0, 0], [1, 1], [10, 3], [11, 4], [31, 6]]) { near(c.toFilm(session), film); near(c.toSession(film), session) }
  }
})

test('a moment in a shortened gap is at its end at the latest', () => {
  const c = filmClock(v3, 2)
  near(c.toFilm(2), 2)
  near(c.toFilm(9), 3)
  near(c.toFilm(500), 8)
})

test('a recording without gaps keeps its clock', () => {
  const c = filmClock(v3, 60)
  near(c.toFilm(10.4), 10.4)
  near(c.toSession(10.4), 10.4)
})

// the player takes the second it starts at off by the gaps cut before the events that come earlier than it
const begins = (events, limit, start) => {
  let last = 0
  let cut = 0
  for (const at of events) { if (at < start) cut += Math.max(0, at - last - limit); last = at }
  return start - cut
}

test('the player starts at the moment meant, in the middle of a shortened gap as well', () => {
  const c = filmClock(v3, 2)
  for (const session of [0, 0.5, 1, 2, 9.7, 10, 10.4, 11, 25, 30.7, 31, 40]) {
    const at = begins([1, 10, 11, 31], 2, c.toStart(session))
    assert.ok(Math.abs(at - c.toFilm(session)) < 0.0011, `${session}: ${at} is not ${c.toFilm(session)}`)
  }
})

test('an address names a moment of the session, or none', () => {
  assert.equal(momentOf('#t=22.5'), 22.5)
  assert.equal(momentOf('#t=0'), 0)
  for (const hash of ['', '#t=', '#t=1.2.3', '#t=-4', '#files', '#x=1&t=4']) assert.equal(momentOf(hash), null, hash)
})

// The page a share link opens has a script of its own (internal/web/static/beacon-player.js), without the console.
const guest = readFileSync(new URL('../../../../internal/web/static/beacon-player.js', import.meta.url), 'utf8')
const opens = async (hash, cast) => {
  let made
  const el = { getAttribute: name => (name === 'data-src' ? '/recording' : '') }
  runInNewContext(guest, {
    document: { getElementById: id => (id === 'player' ? el : null) }, location: { hash }, JSON, Array, Math, Number,
    AsciinemaPlayer: { create: (src, _, options) => { made = { src, ...options } } }, fetch: async () => ({ ok: true, text: async () => cast }),
  })
  await new Promise(done => setTimeout(done))
  return made
}

test('a share link starts at the moment the console starts at', async () => {
  for (const cast of [v3, v2]) {
    const c = filmClock(cast, 2)
    for (const t of [0, 0.5, 1.3, 9.7, 10.4, 25, 31, 40]) {
      const made = await opens('#t=' + t, cast)
      near(made.startAt, c.toStart(Math.max(0, t - 0.3)))
      assert.equal(made.autoPlay, true)
      assert.equal(made.src.data, cast)
    }
  }
})

test('a share link without a moment waits at the beginning', async () => {
  for (const hash of ['', '#t=x']) {
    const made = await opens(hash, v3)
    assert.equal(made.src, '/recording')
    assert.equal(made.startAt, undefined)
    assert.equal(made.autoPlay, undefined)
  }
})
