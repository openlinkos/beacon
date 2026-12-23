import assert from 'node:assert/strict'
import { afterEach, beforeEach, test } from 'node:test'

// A browser's history as far as it matters here: a step comes a moment later, with a popstate, and a push drops
// what lay ahead.
const page = 'https://beacon.example.com'
let entries, on, listeners, shown, form, question, steps
// nap lets everything that waits for something else come, however slow the machine: each round is one after another
const nap = async () => { for (let i = 0; i < 12; i++) await new Promise(r => setTimeout(r, 3)) }
const at = () => entries[on].url
const trail = () => entries.map(e => e.url.slice(page.length) + (e.state?.dialog ? '*' : '')).join(' ') + ' @' + on
const press = n => history.go(n) // the browser's own Back (-1) and Forward (1)

let round = 0
beforeEach(async () => {
  entries = [{ state: null, url: page + '/list' }]
  on = 0
  listeners = []
  shown = []
  form = false
  question = null
  globalThis.addEventListener = (name, f) => { if (name === 'popstate') listeners.push(f) }
  globalThis.location = { get href() { return at() } }
  globalThis.history = {
    get state() { return entries[on].state },
    pushState(state, _, url) { entries = [...entries.slice(0, on + 1), { state, url: url ? new URL(url, at()).href : at() }]; on++ },
    replaceState(state, _, url) { entries[on] = { state, url: url ? new URL(url, at()).href : at() } },
    go(n) { setTimeout(() => { if (!entries[on + n]) return; on += n; for (const l of listeners) l({ state: entries[on].state }) }, 2) },
  }
  steps = await import('./steps.ts?' + ++round)
  steps.start({ changed: () => shown.push(at().slice(page.length)), unsaved: () => form, leave: go => { if (form) question = go; else go() } })
})
afterEach(nap)

const go = path => { if (!steps.waits(() => go(path))) steps.push(path) }
const dialog = (ask = () => true) => { const close = steps.addOpen(() => { if (ask()) close() }); return close }

test('Back closes the dialog and stays on the page, even on the first one of the tab', async () => {
  let open = true
  const close = steps.addOpen(() => { open = false; close() })
  await nap()
  assert.equal(trail(), '/list /list* @1')
  press(-1)
  await nap()
  assert.equal(open, false)
  assert.equal(trail(), '/list /list* @0')
  assert.deepEqual(shown, [], 'the page under it never changed')
})

test('a dialog that asks stays open, and Back asks again', async () => {
  go('/list/a')
  let asked = 0
  dialog(() => { asked++; return false })
  await nap()
  for (let i = 1; i <= 3; i++) {
    press(-1)
    await nap()
    assert.equal(asked, i)
    assert.equal(at(), page + '/list/a')
  }
  assert.deepEqual(shown, ['/list/a'])
})

test('closed by its button, the dialog takes its step back', async () => {
  go('/list/a')
  const close = dialog()
  await nap()
  assert.equal(on, 2)
  close()
  await nap()
  assert.equal(on, 1)
  press(-1)
  await nap()
  assert.equal(at(), page + '/list')
  assert.deepEqual(shown, ['/list/a', '/list'])
})

test('of two dialogs Back closes the upper one', async () => {
  const closed = []
  const lower = steps.addOpen(() => { closed.push('lower'); lower() })
  const upper = steps.addOpen(() => { closed.push('upper'); upper() })
  await nap()
  assert.equal(trail(), '/list /list* @1', 'one step for both')
  press(-1)
  await nap()
  assert.deepEqual(closed, ['upper'])
  assert.equal(on, 1, 'the lower one still has its step')
  press(-1)
  await nap()
  assert.deepEqual(closed, ['upper', 'lower'])
})

test('one dialog in the place of another keeps the step', async () => {
  const close = dialog()
  await nap()
  close()
  dialog()
  await nap()
  assert.equal(trail(), '/list /list* @1')
})

test('a page opened from a dialog takes the place of its step', async () => {
  const close = dialog()
  await nap()
  go('/list/new')
  close()
  await nap()
  assert.equal(trail(), '/list /list/new @1')
  press(-1)
  await nap()
  assert.equal(at(), page + '/list')
})

test('a filter changed under a dialog outlives it', async () => {
  const close = dialog()
  await nap()
  steps.over('/list?q=web')
  close()
  await nap()
  assert.equal(on, 0)
  assert.equal(at(), page + '/list?q=web')
})

test('a step the console takes is shown, a dialog or not', async () => {
  go('/list/a')
  dialog()
  await nap()
  steps.waits(() => void steps.step(-1))
  await nap()
  assert.equal(at(), page + '/list')
  assert.deepEqual(shown, ['/list/a', '/list'])
})

test('Back asks for what is typed on a page, and goes once it is given up', async () => {
  go('/list/a')
  form = true
  press(-1)
  await nap()
  assert.equal(at(), page + '/list/a')
  assert.ok(question)
  form = false
  question()
  await nap()
  assert.equal(at(), page + '/list')
  assert.deepEqual(shown, ['/list/a', '/list'])
})

test('the question that Back asks has a step of its own, which is taken back before going', async () => {
  go('/list/a')
  form = true
  press(-1)
  await nap()
  const close = steps.addOpen(() => close())
  await nap()
  assert.equal(trail(), '/list /list/a /list/a* @2')
  form = false
  close()
  question()
  await nap()
  assert.equal(at(), page + '/list')
  assert.deepEqual(shown, ['/list/a', '/list'])
})

test('an entry the browser made itself is counted', async () => {
  entries = [...entries, { state: null, url: page + '/list#main' }]
  on = 1
  for (const l of listeners) l({ state: null })
  assert.deepEqual(shown, ['/list#main'])
  dialog(() => false)
  await nap()
  press(-1)
  await nap()
  assert.equal(at(), page + '/list#main')
})
