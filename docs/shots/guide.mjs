#!/usr/bin/env node
// The guide's pictures (docs/public/media/guide), after a release or a change of the console:
//
//   VICTORIA_METRICS=… node docs/shots/guide.mjs [-lang zh|en] [-out DIR] [-keep yes] [NAME…]
//
// See docs/shots.mjs, which takes the home page's too.
import { shots } from './pictures.mjs'
import { run } from './take.mjs'

await run(shots)
