import assert from 'node:assert/strict'
import test from 'node:test'

process.env.TZ = 'America/Los_Angeles' // the browser's zone here
const { inFull, localInput, offset, sayTimes } = await import('./zone.ts')

test('a zone is said by how far it is from UTC at that moment', () => {
  const winter = new Date('2026-12-23T16:18:05Z'), summer = new Date('2026-07-01T16:18:05Z')
  assert.equal(offset(winter), 'UTC-8')
  assert.equal(offset(summer), 'UTC-7')
  assert.equal(offset(winter, 'Asia/Shanghai'), 'UTC+8')
  assert.equal(offset(winter, 'Asia/Kolkata'), 'UTC+5:30')
  assert.equal(offset(winter, 'America/St_Johns'), 'UTC-3:30')
  assert.equal(offset(winter, 'UTC'), 'UTC')
  assert.equal(offset(winter, 'Mars/Olympus'), '')
})

test('a moment in full names its zone, and Beacon\'s time where that is another', () => {
  const at = new Date('2026-12-23T16:18:05Z')
  assert.equal(inFull(at, 'en-GB'), '23 Dec 2026, 08:18:05 UTC-8')
  assert.equal(inFull(at, 'en-GB', 'America/Los_Angeles'), '23 Dec 2026, 08:18:05 UTC-8')
  assert.equal(inFull(at, 'en-GB', 'Asia/Shanghai'), '23 Dec 2026, 08:18:05 UTC-8\n24 Dec 2026, 00:18:05 UTC+8 (Asia/Shanghai)')
  assert.match(inFull(at, 'zh-CN', 'Asia/Shanghai'), /^2026.12.23. 08:18:05 UTC-8\n2026.12.24. 00:18:05 UTC\+8 \(Asia\/Shanghai\)$/)
  assert.equal(inFull(at, 'en-GB', 'Mars/Olympus'), '23 Dec 2026, 08:18:05 UTC-8')
})

test('a moment goes in a field in the browser\'s zone, and no moment leaves it empty', () => {
  assert.equal(localInput('2026-12-23T16:18:05Z'), '2026-12-23T08:18')
  assert.equal(localInput(new Date('2026-07-01T06:59:59Z')), '2026-06-30T23:59')
  assert.equal(localInput(Date.parse('2026-01-01T08:00:00Z')), '2026-01-01T00:00')
  for (const none of [undefined, '', 'tomorrow', new Date(NaN)]) assert.equal(localInput(none), '')
})

test('every time says itself in full on hover, and keeps what else its title says', () => {
  let over
  const root = { addEventListener: (_, fn) => { over = fn }, removeEventListener: () => { over = undefined } }
  const dateTime = at => new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short' }).format(at)
  const stop = sayTimes(root, dateTime, 'en-GB')
  const time = (at, title = '') => { const el = { dateTime: at, title }; el.closest = () => el; return el }
  const hover = el => { over({ target: el }); return el.title }

  const bare = time('2026-12-23T16:18:05Z')
  assert.equal(hover(bare), '23 Dec 2026, 08:18:05 UTC-8')
  bare.dateTime = '2026-12-23T17:00:00Z' // the row now shows a later one
  assert.equal(hover(bare), '23 Dec 2026, 09:00:00 UTC-8')

  const dated = time('2026-12-23T16:18:05Z', 'Changed 23 Dec 2026, 08:18 by ada')
  assert.equal(hover(dated), 'Changed 23 Dec 2026, 08:18:05 UTC-8 by ada')
  assert.equal(hover(dated), 'Changed 23 Dec 2026, 08:18:05 UTC-8 by ada')

  const other = time('2026-12-23T16:18:05Z', 'in 2 hours')
  assert.equal(hover(other), 'in 2 hours\n23 Dec 2026, 08:18:05 UTC-8')
  assert.equal(hover(other), 'in 2 hours\n23 Dec 2026, 08:18:05 UTC-8')

  assert.equal(hover(time('0001-01-01T00:00:00Z')), '')
  over({ target: null })
  stop()
  assert.equal(over, undefined)
})
