// A Beacon just installed, for the pictures of the first steps: nobody has an account and web-1 is not set up.
import { enrol, people, words } from './seed.mjs'
import { sleep } from './world.mjs'

export async function fresh(world) {
  world.create(world.at(0, '10:20'))
  await world.up(false)
  world.link = world.cli('setup').match(/https:\/\/\S+/)[0]
  // owner makes the first account, unless a picture has done so.
  world.owner = async () => world.first ??= await enrol(world, world.link, people[world.lang].owner, words[world.lang].owner, false)
  // machine adds web-1, and with ready set runs what the console's Run setup runs and waits for the check.
  world.machine = async () => {
    const owner = await world.owner()
    if (!(await owner.get('/machines')).machines?.length) await owner.post('/machines', { name: 'web-1', address: 'web-1.example.com' })
    await sleep(500)
    return owner
  }
}
