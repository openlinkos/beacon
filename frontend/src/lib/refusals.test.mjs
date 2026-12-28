import assert from 'node:assert/strict'
import test from 'node:test'
import { refusal, say, speak } from './refusals.ts'

// a language that marks what it says, so that what stays the server's shows
const marked = { language: 'xx', t: (text, vars) => '<' + text.replace(/\{([a-z]+)\}/g, (w, n) => vars?.[n] ?? w) + '>' }

test('a code has its words', () => {
  speak(marked)
  assert.equal(refusal(409, 'machine.exists', 'a machine with this name exists (web-1 at 10.0.0.1:22); add it with replace to pin its host key again'), '<A machine with this name exists already.>')
  assert.equal(refusal(0, 'network', 'Failed to fetch'), '<The server cannot be reached. Check your connection.>')
})

test('what a machine answered comes after them', () => {
  speak(marked)
  assert.equal(refusal(503, 'machine.unreachable', 'the machine cannot be reached: web-1: no banner'), '<The machine cannot be reached.> web-1: no banner')
  assert.equal(refusal(503, 'machine.unreachable', 'the machine cannot be reached: 10.0.0.1:22: dial tcp 10.0.0.1:22: i/o timeout'), '<The machine cannot be reached.> <10.0.0.1:22 did not answer in time.>')
  assert.equal(refusal(502, 'kube.unreachable', 'cluster shop cannot be reached: dial tcp 10.0.0.2:6443: connect: connection refused'), '<The cluster cannot be reached.> <10.0.0.2:6443 refused the connection.>')
  assert.equal(say('the machine cannot be reached: a: lookup a on 10.0.0.53:53: no such host'), '<The machine cannot be reached.> <There is no host called a.>')
})

test('one code that covers many things is told by its text', () => {
  speak(marked)
  assert.equal(refusal(400, 'bad_input', 'bad input: retries: between 0 and 10'), '<Retries are 0 to 10.>')
  assert.equal(refusal(422, 'config.invalid', 'the configuration would not pass its checks: monitor shop: target: host:port, such as example.com:443'), '<Give the host with its port, such as example.com:443.>')
  assert.equal(refusal(400, 'bad_input', 'invalid rule: no person "mei"'), '<There is no user called mei.>')
  assert.equal(refusal(400, 'bad_input', 'bad input: slack needs webhook_url, or with actions on a bot_token, a channel_id and an app_token'),
    '<Give the webhook address, or turn actions on and give the bot\'s fields.>')
  assert.equal(refusal(400, 'bad_input', 'bad input: telegram needs bot_token'), '<Fill in the required fields.>')
})

test('a kept secret is asked for again in the same words everywhere', () => {
  speak(marked)
  const more = ' again, as a kept secret goes only where it was saved to go'
  for (const [status, code, message] of [
    [400, 'bad_input', 'bad input: the destination changed: give the token' + more], [400, 'bad_input', 'bad input: the destination changed: give bot_token, app_token' + more],
    [422, 'settings.invalid', 's3_access_key_id: the destination changed: give it' + more + '\ns3_secret_access_key: the destination changed: give it' + more],
    [422, 'settings.invalid', 'agents.Restart web.headers: the destination changed: give them' + more],
  ]) assert.equal(refusal(status, code, message), '<The destination changed. Give its secrets again.>', message)
})

test('each line is told once', () => {
  speak(marked)
  assert.equal(refusal(422, 'settings.invalid', 'email.port is 1 to 65535: 587 for STARTTLS, 465 for TLS\nssh.keep is at least 24h\nchanges.keep is at least 24h'), '<The port is 1 to 65535.> <At least 24 hours.>')
  assert.equal(say('feishu.on_call: "Mei" is listed twice'), '<Mei is there twice.>')
})

test('a text without words stays, after what kind of refusal it is', () => {
  speak(marked)
  assert.equal(refusal(400, 'bad_input', 'bad input: the moon is full'), '<This was not accepted.> the moon is full')
  assert.equal(refusal(502, 'upstream', 'the operation failed; see the log'), '<The server could not do it. Try again.> the operation failed; see the log')
  assert.equal(say('exit status 1'), 'exit status 1')
  speak({ ...marked, language: 'en' })
  assert.equal(refusal(400, 'bad_input', 'bad input: the moon is full'), 'bad input: the moon is full')
})

test('what the vault refuses of a grant, a collection or a Send is said in words', () => {
  speak(marked)
  for (const [message, words] of [
    ['there is no agent called "deploy-bott"', '<There is no agent called deploy-bott. Check the name, or create the agent first.>'],
    ['there is no agent called that', '<There is no such agent. Check the name.>'],
    ['name an agent', '<Enter the agent\'s name.>'],
    ['the agent\'s owner cannot see this themselves, so their agent cannot either', '<The agent\'s owner cannot see this item.>'],
    ['there is no person called "mei"', '<There is no user called mei.>'],
    ['a collection nested under it would have a name longer than 200 characters', '<The name is too long for the collections inside it.>'],
    ['ciphertext is AES-256-GCM output (with its tag) of at most 48 KiB and iv 12 bytes, both base64url', '<The text is too long. Send it as a file.>'],
    ['the upload was cut off before it ended', '<The upload was cut off. Try again.>'],
  ]) assert.equal(refusal(400, 'bad_input', message), words, message)
})

test('what someone lacks can be asked for, and the refusal says so', () => {
  speak(marked)
  const hint = "; ask for it on the console's Access requests page"
  assert.equal(refusal(403, 'machine.forbidden', 'the machine is outside your scope db-1; machines you reach: web-1' + hint), '<You do not have the right to do this.> <You can request access.>')
  assert.equal(refusal(403, 'auth.scope', 'changing people needs accounts:write, which an owner has, and an agent or a token that was given it' + hint), '<Only an owner can do this.> <You can request access.>')
})
