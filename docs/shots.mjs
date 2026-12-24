#!/usr/bin/env node
// The site's pictures of the console, all of them with one command, after a release or a change of the console:
//
//   VICTORIA_METRICS=… node docs/shots.mjs [-lang zh|en] [-out DIR] [-keep yes] [NAME…]
//
// The home page's (shots/home.mjs) go into docs/public/media/console as NAME[-phone]-LANG-THEME.webp, in both themes;
// the guide's (shots/pictures.mjs) into docs/public/media/guide as NAME-LANG.webp. Both are in Chinese and English and
// at twice their size, cut to the part that says the thing. NAMEs take only those; -keep yes leaves the world running
// for the next run.
//
// The world they are taken in is made up, and has to be made once, and again when its story or Beacon's data changes:
//
//   VICTORIA_METRICS=… node docs/shots/world/world.mjs build
//   VICTORIA_METRICS=… node docs/shots/world/world.mjs seed zh        (and en; a quarter of an hour each)
//
// VICTORIA_METRICS is VictoriaMetrics' program, WORLD_DIR where the world is kept (as a rule a temporary folder),
// WORLD_SOURCE another checkout to take Beacon from. diff shows what the home page's film left, and is taken only
// while the film's Beacon runs (shots/film/film.mjs show N).
//
// Nothing beyond Node 22, Go, macOS and a Chrome (CHROME names its binary).
import { home } from './shots/home.mjs'
import { shots } from './shots/pictures.mjs'
import { run } from './shots/take.mjs'

await run([...home, ...shots])
