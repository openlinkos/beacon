<script setup lang="ts">
// The recording, played: asciinema-player (the site's own copy) with the commands beside it, as on the console's page
// of a session, and among them the files changed meanwhile, which a terminal does not show. The list follows the film,
// and what is pressed in it is where the film goes. The player is loaded when the section comes near, and starts when it
// is seen; with reduced motion it waits to be asked.
//
// Over the film is the loop it closes, in four stages with the seconds each took, as wide as it was long where there
// is room. The first two were over before the session began: when the film is first seen they are told, a beat of the
// page to a second as on the first screen, and then the film starts. From there the line follows the film, also to
// where a command is pressed, and the stage it is in counts its seconds, which are the session's own. Before
// JavaScript, and when the film cannot be had, all four are done. The frame stands in the same light as the sheet of
// the first screen: the fire's while the loop is open, the green once when the probes agree.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue';
import { data as recording } from './recording.data';
import { beat } from './story';
import { useWords } from './words';

type Player = {
  play: () => Promise<void>;
  pause: () => Promise<void>;
  seek: (to: number) => Promise<void>;
  getCurrentTime: () => number | Promise<number>;
  addEventListener: (name: string, then: () => void) => void;
  dispose: () => void;
};
type Library = { create: (source: { data: string }, box: HTMLElement, options: Record<string, unknown>) => Player };

const t = useWords();
const { size, phone } = recording;
const count = recording.steps.filter((s) => s.command).length;
const room = { '--c': size.cols, '--r': size.rows, '--phone-c': phone.cols, '--phone-r': phone.rows };
const screen = ref<HTMLElement>();
const list = ref<HTMLElement>();
const player = shallowRef<Player>();
const mounted = ref(false);
const current = ref(-1);
const { loop, marks } = recording;
const place = ref(4); // how far the loop is: 2.5 is half-way through the third stage
const pace = ref(0); // the milliseconds the line takes to get there
const relieved = ref(false); // the loop has just closed before the reader's eyes
const stages = computed(() =>
  [loop.judged, loop.called, loop.worked, loop.confirmed].map((seconds, i) => {
    const line = Math.min(Math.max(place.value - i, 0), 1);
    const now = place.value > i && place.value < i + 1;
    return {
      name: t.value.stages[i],
      took: t.value.seconds(seconds),
      shown: t.value.seconds(now ? Math.round(line * seconds) : seconds),
      state: ['down', '', '', 'up'][i],
      reached: place.value > i,
      done: place.value >= i + 1,
      now,
      line,
    };
  }),
);
// The session's own second at a second of the film, which leaves its long pauses out.
const real = (film: number): number => film + (marks.cuts.findLast((c) => c.at <= film)?.lost ?? 0);
const [mended, confirmed] = [real(marks.mended), real(marks.confirmed)];
// Where the loop is at a second of the film: the agent had been started marks.opened seconds before it begins.
const where = (film: number): number => {
  const now = real(film);
  if (now >= confirmed) return 4;
  if (now >= mended) return 3 + (now - mended) / (confirmed - mended);
  return 2 + Math.max((marks.opened + now) / (marks.opened + mended), 0.002);
};
let moving = 0;
const widths = [loop.judged, loop.called, loop.worked, loop.confirmed].map((seconds) => `minmax(max-content, ${seconds}fr)`).join(' ');
let told = true; // the stages before the film have been told, or need not be
let watching: IntersectionObserver[] = [];
let ticking: ReturnType<typeof setInterval> | undefined;
let loading: Promise<Player | undefined> | undefined;

const library = (): Promise<Library> =>
  new Promise((resolve, reject) => {
    const there = () => (window as unknown as { AsciinemaPlayer?: Library }).AsciinemaPlayer;
    const ready = there();
    if (ready) return resolve(ready);
    const style = Object.assign(document.createElement('link'), { rel: 'stylesheet', href: '/landing/asciinema-player.css' });
    const script = Object.assign(document.createElement('script'), { src: '/landing/asciinema-player.min.js', async: true });
    const styled = new Promise((r) => {
      style.onload = r;
      style.onerror = r;
    });
    script.onload = () => void styled.then(() => (there() ? resolve(there()!) : reject(new Error('no player'))));
    script.onerror = () => reject(new Error('the player did not load'));
    document.head.append(style, script);
  });

// follow marks the command the film is at.
const follow = async (): Promise<void> => {
  const now = Number(await player.value?.getCurrentTime());
  current.value = recording.steps.findLastIndex((c) => c.at <= now + 0.05);
  if (!told || Number.isNaN(now)) return;
  pace.value = 120;
  const to = where(now);
  if (to === 4 && place.value < 4 && place.value > 2) relieved.value = true;
  if (to < 4) relieved.value = false;
  place.value = to;
};

// tell moves the line to a place in so many seconds of the event, a frame at a time, so that its seconds count.
const tell = (to: number, seconds: number): Promise<void> =>
  new Promise((done) => {
    const [from, lasts, began] = [place.value, seconds * beat * 1000, performance.now()];
    pace.value = 0;
    const step = (now: number): void => {
      const part = Math.min((now - began) / lasts, 1);
      place.value = from + (to - from) * part;
      if (part < 1) moving = requestAnimationFrame(step);
      else done();
    };
    moving = requestAnimationFrame(step);
  });

// begin tells what led to the session, and then plays it.
const begin = async (): Promise<void> => {
  const film = load();
  await tell(1, loop.judged);
  if (told) return;
  await tell(2, loop.called);
  if (told) return;
  await tell(where(0), marks.opened);
  if (told) return;
  told = true;
  const p = await film;
  if (p) await p.play();
  else place.value = 4;
};

// A list longer than its room moves with the film; the page stays where it is.
watch(current, async (i) => {
  await nextTick();
  const item = list.value?.children[i] as HTMLElement | undefined;
  if (item && list.value) list.value.scrollTop = item.offsetTop - (list.value.clientHeight - item.offsetHeight) / 2;
});

const load = (): Promise<Player | undefined> =>
  (loading ??= library()
    .then((lib) => {
      if (!screen.value) return undefined;
      const p = lib.create({ data: recording.film }, screen.value, {
        ...(matchMedia('(max-width: 640px)').matches ? recording.phone : recording.size),
        fit: 'width',
        preload: true,
        controls: true,
        theme: 'night',
        poster: 'npt:0:0.1',
        terminalFontFamily: "'Geist Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace",
      });
      p.addEventListener('playing', () => {
        clearInterval(ticking);
        ticking = setInterval(() => void follow(), 100);
      });
      for (const stop of ['pause', 'ended']) {
        p.addEventListener(stop, () => {
          clearInterval(ticking);
          void follow();
        });
      }
      player.value = p;
      return p;
    })
    .catch(() => undefined)); // the page keeps the still picture

const go = async (i: number): Promise<void> => {
  cancelAnimationFrame(moving);
  told = true;
  const p = await load();
  if (!p) {
    place.value = 4;
    return;
  }
  current.value = i;
  await p.play();
  await p.seek(recording.steps[i].at);
};

onMounted(() => {
  mounted.value = true;
  if (!screen.value) return;
  const when = (options: IntersectionObserverInit, then: () => void) => {
    const o = new IntersectionObserver((seen) => {
      if (!seen.some((s) => s.isIntersecting)) return;
      o.disconnect();
      then();
    }, options);
    o.observe(screen.value!);
    watching.push(o);
  };
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  told = false;
  place.value = 0;
  when({ rootMargin: '600px' }, () => void load());
  when({ threshold: 0.7 }, () => void begin());
});

onBeforeUnmount(() => {
  clearInterval(ticking);
  cancelAnimationFrame(moving);
  for (const o of watching) o.disconnect();
  watching = [];
  player.value?.dispose();
});
</script>

<template>
  <div class="centre lifts" :class="{ open: place > 0 && place < 4, relieved }">
    <i class="light" /><i class="light alarm" /><i class="light relief" />
    <figure class="replay">
    <ol class="stages" :style="{ '--widths': widths, '--pace': `${pace}ms` }">
      <li v-for="(s, i) in stages" :key="i" :class="{ reached: s.reached, done: s.done, now: s.now }" :aria-current="s.now ? 'step' : undefined">
        <span class="name"><i v-if="s.state" :class="s.state" />{{ s.name }}</span>
        <span class="took"><i>{{ s.took }}</i><b>{{ s.shown }}</b></span>
        <span class="line"><span><b :style="{ transform: `translateX(${(s.line - 1) * 100}%)` }"><i /></b></span></span>
      </li>
    </ol>
    <div class="screen" :style="room">
      <pre v-if="!player" class="still" role="img" :aria-label="t.terminal">{{ recording.still }}</pre>
      <div ref="screen" class="film" />
    </div>
    <div class="commands">
      <h3>{{ t.commands }}<span>{{ count }}</span></h3>
      <ol ref="list">
        <li v-for="(s, i) in recording.steps" :key="i">
          <button type="button" :disabled="!mounted" :aria-current="i === current ? 'step' : undefined" @click="go(i)">
            <time>{{ s.label }}</time><code v-if="s.command">{{ s.command }}</code>
            <span v-else class="changed">{{ t.changed }} <code>{{ s.file }}</code> +{{ s.added }} −{{ s.removed }}</span>
          </button>
        </li>
      </ol>
    </div>
    <figcaption>{{ t.film(recording) }}</figcaption>
    </figure>
  </div>
</template>

<style scoped>
.centre {
  position: relative;
}

/* the light the frame stands in: its own, the fire's while the loop is open, and once the green of its closing */
.light {
  position: absolute;
  z-index: -1;
  inset: -22% -9% 30%;
  background: radial-gradient(ellipse 50% 50% at 50% 40%, rgb(255 238 222 / 0.13), transparent 70%);
  pointer-events: none;
}

.light.alarm,
.light.relief {
  background: radial-gradient(ellipse 50% 50% at 50% 40%, color-mix(in oklab, var(--ember) 30%, transparent), transparent 70%);
  opacity: 0;
  transition: opacity 1200ms ease-in-out;
}

.light.relief {
  background: radial-gradient(ellipse 50% 50% at 50% 40%, color-mix(in oklab, var(--well) 26%, transparent), transparent 70%);
}

.open .light.alarm {
  opacity: 1;
}

.replay {
  display: grid;
  margin: 0;
  overflow: hidden;
  border: 1px solid transparent;
  border-radius: 16px;
  background:
    linear-gradient(180deg, #17191d, var(--sheet) 120px) padding-box,
    var(--edge) border-box;
  box-shadow:
    inset 0 1px 0 rgb(255 255 255 / 0.05),
    var(--shade);
}

/* The room of the terminal and its controls, kept before the player comes: a character is 0.6 of the type's size
   wide, a line 1.34 of it high, and the player adds its border and its bar. */
.screen {
  --cols: var(--c);
  --rows: var(--r);
  position: relative;
  min-width: 0;
  background: #0a0b0c;
  container-type: inline-size;
}

.film,
.still {
  --type: calc((100cqw - 2px) / (var(--cols) * 0.6 + 1.5));
  height: calc(var(--rows) * var(--type) * 1.3333 + var(--type) * 1.5 + 32px);
}

.still {
  position: absolute;
  inset: 0;
  margin: 0;
  padding: calc(var(--type) * 0.75);
  overflow: hidden;
  color: var(--ink);
  font-family: var(--mono);
  font-size: var(--type);
  line-height: 1.3333;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.film {
  overflow: hidden;
}

.film :deep(.asciinema-player-theme-night) {
  --term-color-foreground: #d6d7da;
  --term-color-background: #0a0b0c;
  --term-color-0: #1b1d21;
  --term-color-1: #f2665f;
  --term-color-2: #5cc98a;
  --term-color-3: #d6b25e;
  --term-color-4: #8aa9d6;
  --term-color-5: #b79ad0;
  --term-color-6: #7fbfc4;
  --term-color-7: #d6d7da;
}

.film :deep(.ap-player) {
  border-radius: 0;
}

/* The loop: a stage is a length of the line, as long as it took, which fills as it passes, and under it its name
   and its seconds */
.stages {
  display: grid;
  margin: 0;
  padding: 24px 24px 18px;
  border-bottom: 1px solid var(--line);
  gap: 0 4px;
  grid-template-columns: var(--widths);
  list-style: none;
}

.stages li {
  position: relative;
  display: flex;
  align-items: baseline;
  padding: 14px 18px 0 0;
  color: var(--ink-2);
  font-size: 15px;
  line-height: 20px;
  gap: 2px 14px;
  white-space: nowrap;
}

.stages .reached .name {
  color: var(--ink);
}

.name {
  font-weight: 500;
}

.name i {
  display: inline-block;
  width: 7px;
  height: 7px;
  margin-right: 8px;
  border-radius: 50%;
  background: var(--night-tick);
  vertical-align: 1px;
}

.reached .down {
  background: var(--ember);
}

.done .up {
  background: var(--well);
}

/* the seconds, counted while the stage passes, in the room of what they come to */
.took {
  display: inline-grid;
  font-variant-numeric: tabular-nums;
}

.took > * {
  font: inherit;
  grid-area: 1 / 1;
}

.took i {
  visibility: hidden;
}

.now .took b {
  color: var(--ink);
}

/* the length of line, and over it a window as wide and a little higher, through which what has passed comes in from
   the left; at its head is the fire while the stage is passing */
.line {
  position: absolute;
  top: 0;
  right: 0;
  left: 0;
  height: 2px;
  border-radius: 1px;
  background: var(--line);
}

.line span {
  position: absolute;
  inset: -9px 0;
  overflow: hidden;
}

.line b {
  position: absolute;
  inset: 9px 0;
  border-radius: 1px;
  background: var(--ink);
  transition: transform var(--pace) linear;
}

.line b i {
  position: absolute;
  top: -9px;
  right: 0;
  width: 64px;
  height: 20px;
  background:
    linear-gradient(90deg, transparent, var(--fire) 70%, #fff) 0 9px / 100% 2px no-repeat,
    radial-gradient(closest-side, color-mix(in oklab, var(--fire) 80%, transparent), transparent) 100% 50% / 36px 16px no-repeat;
  opacity: 0;
  transition: opacity 400ms ease-out;
}

.now .line b i {
  opacity: 1;
}

h3 {
  display: flex;
  justify-content: space-between;
  margin: 0;
  padding: 18px 20px 12px;
  font-size: 15px;
  font-weight: 500;
}

h3 span {
  color: var(--ink-2);
  font-weight: 400;
}

ol {
  position: relative;
  overflow-y: auto;
  margin: 0;
  padding: 0 8px 12px;
  list-style: none;
}

button {
  display: grid;
  width: 100%;
  gap: 0 14px;
  grid-template-columns: 58px minmax(0, 1fr);
  padding: 9px 12px;
  border-radius: 6px;
  color: var(--ink-2);
  font-family: var(--mono);
  font-size: 13px;
  line-height: 20px;
  text-align: left;
}

button:hover:enabled {
  color: var(--ink);
}

button[aria-current] {
  background: var(--ink);
  color: var(--night);
}

button code,
button .changed {
  transition: transform var(--quick) var(--ease);
}

button:active:enabled :is(code, .changed) {
  transform: translateX(2px);
}

code {
  font: inherit;
  overflow-wrap: anywhere;
}

.changed {
  font-family: var(--sans);
}

.changed code {
  font-family: var(--mono);
}

figcaption {
  padding: 14px 20px;
  border-top: 1px solid var(--line);
  color: var(--ink-2);
  font-size: 14px;
}

@media (prefers-reduced-motion: no-preference) {
  .relieved .light.relief {
    animation: relief 3200ms ease-out both;
  }
}

@keyframes relief {
  from {
    opacity: 0;
  }

  16% {
    opacity: 1;
  }

  to {
    opacity: 0;
  }
}

@media (min-width: 900px) {
  .replay {
    grid-template-columns: minmax(0, 1fr) 380px;
  }

  /* as high as the terminal, however many commands there are */
  .commands {
    display: flex;
    min-height: 280px;
    flex-direction: column;
    border-left: 1px solid var(--line);
    contain: size;
  }

  .stages,
  figcaption {
    grid-column: 1 / -1;
  }
}

@media (max-width: 899px) {
  .commands {
    border-top: 1px solid var(--line);
  }

  ol {
    max-height: 300px;
  }
}

@media (max-width: 640px) {
  .stages {
    padding: 16px 16px 12px;
  }

  .stages li {
    flex-direction: column;
    padding: 10px 10px 0 0;
    font-size: 12px;
  }

  .stages li:last-child {
    padding-right: 0;
  }

  .name i {
    margin-right: 6px;
  }

  /* under the name, not under its dot */
  .name:has(i) + .took {
    padding-left: 13px;
  }

  .screen {
    --cols: var(--phone-c);
    --rows: var(--phone-r);
  }
}

@media (max-width: 380px) {
  .stages {
    padding-inline: 12px;
  }

  .stages li {
    padding-right: 6px;
    font-size: 11px;
  }
}
</style>
