// Tests of a recording's shortened clock (film.ts).
//
// Run with: node --experimental-strip-types --test src/areas/access/film.test.mjs.

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { filmClock } from './film.ts'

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
