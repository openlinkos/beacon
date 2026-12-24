<script setup lang="ts">
// The whole loop, replayed on one clock (recording.data.ts, whole): what Beacon did before the agent, the agent's
// session, and what Beacon did after it.
//
// Before: the probe locations fail, the monitor is degraded and then down, the notification goes to its channel, the
// self-healing rule starts the agent, and its session opens. These are Beacon's own things, drawn from the record in
// the console's words; a wait between two of them is shown as it passes, shortened as the film's pauses are.
// The session: the recording, played by asciinema-player (the site's own copy), loaded when the section comes near.
// After: the locations agree, the monitor is up, the alert is resolved, and how long the loop took.
//
// Over all three is the monitor, as it is at that second, and the loop's four stages, each as wide as it was long and
// each pressable. Beside them is the record of the whole loop, Beacon's lines and the agent's told apart by their
// mark; a line pressed is where the replay goes, and the line it is at is followed. The replay starts at the first
// failed check when the section is first seen, and from there again whenever it is asked to. Before JavaScript, with
// reduced motion and when the film cannot be had, everything is as it is at the end.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue';
import HomeMark from './HomeMark.vue';
import { data as recording } from './recording.data';
import type { Entry } from './recording.data';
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
const { size, phone, loop, whole, facts } = recording;
const room = { '--c': size.cols, '--r': size.rows, '--phone-c': phone.cols, '--phone-r': phone.rows };
const screen = ref<HTMLElement>();
const list = ref<HTMLElement>();
const player = shallowRef<Player>();
const mounted = ref(false);
const now = ref(whole.end); // the second of the replay
const playing = ref(false);
const relieved = ref(false); // the monitor has just come up before the reader's eyes
let watching: IntersectionObserver[] = [];
let loading: Promise<Player | undefined> | undefined;
let frame = 0;
let last = 0;
let filming = false; // the film has the clock

const of = (kind: Entry['kind']): Entry => {
  const found = whole.record.find((e) => e.kind === kind);
  if (!found) throw new Error(`the record has no ${kind}`);
  return found;
};
const [probe, down, told, run, session, up, resolved] = (['probe', 'down', 'told', 'run', 'session', 'up', 'resolved'] as const).map(of);
const total = resolved.at + 0.9; // when the sum is drawn under the last line
const second = (time: string): number => time.split(':').reduce((all, part) => all * 60 + Number(part), 0);
const between = (from: Entry, to: Entry): number => second(to.time) - second(from.time);
const part = (at: number, from: number, to: number): number => Math.min(Math.max((at - from) / (to - from), 0), 1);
// The address the monitor checks, as the agent's own first command has it.
const address = facts.commands.map((c) => c.command.match(/https?:\/\/([^/\s]+)/)?.[1]).find(Boolean) ?? facts.machine;

// The event's second (since the first failed check) at a second of the replay.
const real = (at: number): number => {
  const i = Math.max(whole.clock.findLastIndex(([to]) => to <= at), 0);
  const [from, next] = [whole.clock[i], whole.clock[i + 1]];
  return next ? from[1] + (next[1] - from[1]) * part(at, from[0], next[0]) : from[1];
};
const clock = computed(() => {
  const s = Math.floor(whole.zero + real(now.value) + 86400) % 86400;
  return [Math.floor(s / 3600), Math.floor(s / 60) % 60, s % 60].map((n) => String(n).padStart(2, '0')).join(':');
});

const act = computed(() => (now.value < whole.before ? 0 : now.value < whole.after ? 1 : 2));
const current = computed(() => (now.value >= whole.end ? -1 : whole.record.findLastIndex((e) => e.at <= now.value + 0.05)));
const state = computed(() => (now.value < probe.at || now.value >= up.at ? 'up' : now.value < down.at ? 'degraded' : 'down'));
const stateWord = computed(() => t.value.rows[state.value as 'up' | 'degraded' | 'down']);

// The loop's stages: how far each is, and its seconds, counted on the event's own clock while it passes.
const stages = computed(() =>
  [loop.judged, loop.called, loop.worked, loop.confirmed].map((seconds, i) => {
    const [from, to] = [whole.stages[i], whole.stages[i + 1]];
    const line = now.value >= to ? 1 : now.value <= from ? 0 : part(real(now.value), real(from), real(to));
    const passing = now.value > from && now.value < to;
    return {
      name: t.value.stages[i],
      from,
      took: t.value.seconds(seconds),
      shown: t.value.seconds(passing ? Math.round(line * seconds) : seconds),
      state: ['down', '', '', 'up'][i],
      reached: now.value > from || now.value >= whole.end,
      done: now.value >= to,
      now: passing,
      line,
    };
  }),
);
const widths = [loop.judged, loop.called, loop.worked, loop.confirmed].map((seconds) => `minmax(max-content, ${seconds}fr)`).join(' ');

// The probe locations: which sees the failure at this second, since when, and when it saw the service again.
const places = computed(() =>
  Object.entries(t.value.towers).map(([key, name]) => {
    const failed = probe.locations?.includes(key) ? probe : down.locations?.includes(key) ? down : undefined;
    const fails = !!failed && now.value >= failed.at && now.value < up.at;
    const back = !!failed && now.value >= up.at;
    return { key, name, fails, word: fails ? t.value.failed : back ? t.value.rows.up : '', time: fails ? failed.time : back ? up.time : '' };
  }),
);

// What Beacon did, a line each: lit when the replay has come to it; the wait before it fills as it passes.
type Card = { label: string; text?: string; who?: boolean; state?: string; word?: string; time: string; lit: boolean; wait: number; after?: number; sum?: boolean };
const card = (at: number, from: number, rest: Omit<Card, 'lit' | 'wait'>): Card => ({ ...rest, lit: now.value >= at, wait: part(now.value, from, at) });
const before = computed<Card[]>(() => {
  const r = t.value.rows;
  const judged = now.value >= down.at;
  return [
    { label: r.monitor, state: state.value, word: stateWord.value, time: judged ? down.time : now.value >= probe.at ? probe.time : '', lit: true, wait: part(now.value, probe.at, down.at), after: judged ? between(probe, down) : undefined },
    card(told.at, down.at, { label: t.value.channel, text: r.channel, time: told.time, after: between(down, told) }),
    card(run.at, told.at, { label: t.value.rule, who: true, time: run.time }),
    card(session.at, run.at, { label: r.session, text: `SSH · ${facts.machine}`, time: session.time, after: between(run, session) }),
  ];
});
const after = computed<Card[]>(() => [
  { label: t.value.rows.monitor, state: 'up', word: t.value.rows.up, time: up.time, lit: true, wait: 1, after: loop.confirmed },
  card(resolved.at, whole.after, { label: t.value.alert, text: t.value.rows.resolved, time: resolved.time, after: between(up, resolved) }),
  card(total, resolved.at, { label: `${t.value.stages[0]} → ${t.value.stages[3]}`, time: t.value.seconds(loop.whole), sum: true }),
]);
// the words around a line's seconds, and the seconds as they are counted while the wait passes
const around = (seconds: number): string[] => t.value.after(seconds).split(String(seconds));
const counted = (c: Card): number => (c.lit ? c.after! : Math.round(c.wait * c.after!));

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

// to moves the replay to a second of it.
const to = (at: number): void => {
  if (at < up.at) relieved.value = false;
  else if (now.value < up.at && playing.value) relieved.value = true;
  now.value = at;
};

const load = (): Promise<Player | undefined> =>
  (loading ??= library()
    .then((lib) => {
      if (!screen.value) return undefined;
      const p = lib.create({ data: recording.film }, screen.value, {
        ...(matchMedia('(max-width: 640px)').matches ? recording.phone : recording.size),
        fit: 'width',
        preload: true,
        controls: false,
        theme: 'night',
        poster: 'npt:0:0.1',
        terminalFontFamily: "'Geist Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace",
      });
      // the film's own end gives the clock back; a press on the film itself stops and starts the whole replay
      p.addEventListener('ended', () => {
        if (!filming) return;
        filming = false;
        to(whole.after);
        playing.value = true;
        go();
      });
      p.addEventListener('pause', () => {
        if (filming && playing.value) playing.value = false;
      });
      p.addEventListener('playing', () => {
        if (!filming || playing.value) return;
        playing.value = true;
        go();
      });
      player.value = p;
      return p;
    })
    .catch(() => undefined)); // the page keeps the still picture, and the clock goes over it

// film gives the clock to the film, at the second the replay is at.
const film = async (): Promise<void> => {
  const p = await load();
  if (!p || !playing.value || act.value !== 1) return;
  filming = true;
  await p.seek(Math.max(now.value - whole.before, 0));
  if (playing.value && act.value === 1) await p.play();
};

const step = (time: number): void => {
  frame = 0;
  if (!playing.value) return;
  const passed = Math.min((time - last) / 1000, 0.1);
  last = time;
  if (filming && player.value) {
    void Promise.resolve(player.value.getCurrentTime()).then((at) => {
      if (filming && playing.value) to(Math.min(whole.before + Number(at), whole.after));
    });
  } else if (now.value + passed >= whole.end) {
    to(whole.end);
    playing.value = false;
    return;
  } else {
    const was = act.value;
    to(now.value + passed);
    if (!was && act.value === 1) void film();
  }
  frame = requestAnimationFrame(step);
};
const go = (): void => {
  cancelAnimationFrame(frame);
  last = performance.now();
  frame = requestAnimationFrame(step);
};

// seek plays from a second of the replay: a line of the record, a stage, or the very beginning.
const seek = (at: number): void => {
  filming = false;
  relieved.value = false;
  now.value = at;
  playing.value = true;
  if (act.value === 1) void film();
  else void player.value?.pause();
  go();
};
const toggle = (): void => {
  if (playing.value) {
    playing.value = false;
    cancelAnimationFrame(frame);
    void player.value?.pause();
  } else if (now.value >= whole.end) {
    seek(0);
  } else {
    playing.value = true;
    if (act.value === 1) void film();
    go();
  }
};

// A list longer than its room moves with the replay; the page stays where it is.
watch(current, async (i) => {
  await nextTick();
  const item = list.value?.children[i] as HTMLElement | undefined;
  if (item && list.value) list.value.scrollTop = item.offsetTop - (list.value.clientHeight - item.offsetHeight) / 2;
});

onMounted(() => {
  mounted.value = true;
  if (!screen.value || !('IntersectionObserver' in window) || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  const when = (options: IntersectionObserverInit, then: () => void) => {
    const o = new IntersectionObserver((seen) => {
      if (!seen.some((s) => s.isIntersecting)) return;
      o.disconnect();
      then();
    }, options);
    o.observe(screen.value!);
    watching.push(o);
  };
  now.value = 0;
  when({ rootMargin: '600px' }, () => void load());
  when({ threshold: 0.6 }, () => {
    if (!playing.value && now.value === 0) seek(0);
  });
});

onBeforeUnmount(() => {
  cancelAnimationFrame(frame);
  for (const o of watching) o.disconnect();
  watching = [];
  player.value?.dispose();
});
</script>

<template>
  <div class="centre lifts" :class="{ open: state !== 'up', relieved }">
    <i class="light" /><i class="light alarm" /><i class="light relief" />
    <figure class="replay">
      <ol class="stages" :style="{ '--widths': widths }">
        <li v-for="(s, i) in stages" :key="i" :class="{ reached: s.reached, done: s.done, now: s.now }">
          <button type="button" :disabled="!mounted" :aria-current="s.now ? 'step' : undefined" @click="seek(s.from)">
            <span class="name"><i v-if="s.state" :class="s.state" />{{ s.name }}</span>
            <span class="took"><i>{{ s.took }}</i><b>{{ s.shown }}</b></span>
          </button>
          <span class="line"><span><b :style="{ transform: `translateX(${(s.line - 1) * 100}%)` }"><i /></b></span></span>
        </li>
      </ol>

      <div class="film" :style="room">
        <header class="monitor">
          <span class="kind">{{ t.rows.monitor }}</span>
          <code>{{ address }}</code>
          <span class="state" :class="state"><i />{{ stateWord }}</span>
          <span class="dots" role="img" :aria-label="t.locations"><i v-for="p in places" :key="p.key" :class="{ fails: p.fails }" /></span>
        </header>

        <div class="acts">
          <div class="room">
            <template v-for="(cards, n) in [before, after]" :key="n">
              <section class="act beacon" :class="{ on: act === n * 2 }" :aria-hidden="act !== n * 2">
                <div class="places">
                  <h4>{{ t.locations }}</h4>
                  <ul>
                    <li v-for="p in places" :key="p.key" :class="{ fails: p.fails }">
                      <i /><span>{{ p.name }}</span><em>{{ p.word }}</em><time>{{ p.time }}</time>
                    </li>
                  </ul>
                </div>
                <ol class="cards">
                  <li v-for="(c, i) in cards" :key="i" :class="{ lit: c.lit, waits: c.wait > 0, sum: c.sum }">
                    <span v-if="i" class="wait"><b :style="{ transform: `scaleY(${c.wait})` }" /></span>
                    <div class="card">
                      <span class="kind">{{ c.label }}</span>
                      <span v-if="c.state" class="state" :class="c.state"><i />{{ c.word }}</span>
                      <span v-if="c.who" class="who">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                          <rect x="4" y="8" width="16" height="12" rx="3" />
                          <path d="M12 8V4H9M9 14h.01M15 14h.01M2 14h2M20 14h2" />
                        </svg>
                        {{ facts.actor }}
                      </span>
                      <span v-if="c.text" class="text">{{ c.text }}</span>
                      <span class="when">
                        <span v-if="c.after !== undefined" class="after">{{ around(c.after)[0] }}<span class="count">{{ counted(c) }}</span>{{ around(c.after)[1] }}</span>
                        <time>{{ c.time }}</time>
                      </span>
                    </div>
                  </li>
                </ol>
              </section>
            </template>
            <section class="act session" :class="{ on: act === 1 }" :aria-hidden="act !== 1">
              <pre v-if="!player" class="still" role="img" :aria-label="t.terminal">{{ recording.still }}</pre>
              <div ref="screen" class="terminal" />
            </section>
          </div>
        </div>

        <footer class="controls">
          <button type="button" class="play" :disabled="!mounted" :aria-label="playing ? t.pause : t.play" :title="playing ? t.pause : t.play" @click="toggle">
            <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path :d="playing ? 'M3 2h3.6v12H3zM9.4 2H13v12H9.4z' : 'M3.5 1.8v12.4L14 8z'" /></svg>
          </button>
          <time>{{ clock }}</time>
          <button type="button" class="restart" :class="{ ended: now >= whole.end }" :disabled="!mounted" @click="seek(0)">
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M4 10a6 6 0 1 0 1.8-4.3L4 7.5M4 4v3.5h3.5" />
            </svg>
            {{ t.restart }}
          </button>
        </footer>
      </div>

      <div class="record">
        <h3>{{ t.timeline }}<span>{{ whole.record.length }}</span></h3>
        <ol ref="list">
          <li v-for="(e, i) in whole.record" :key="i">
            <button type="button" :class="e.who" :disabled="!mounted" :aria-current="i === current ? 'step' : undefined" @click="seek(e.at)">
              <time>{{ e.time }}</time>
              <HomeMark v-if="e.who === 'beacon'" class="by" />
              <svg v-else class="by" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="4" y="8" width="16" height="12" rx="3" />
                <path d="M12 8V4H9M9 14h.01M15 14h.01M2 14h2M20 14h2" />
              </svg>
              <code v-if="e.kind === 'command'">{{ e.command }}</code>
              <span v-else-if="e.kind === 'file'" class="said">{{ t.changed }} <code>{{ e.file }}</code> +{{ e.added }} −{{ e.removed }}</span>
              <span v-else-if="e.kind === 'probe'" class="said">{{ (e.locations ?? []).map((l) => t.towers[l]).join(t.rows.comma) }} <em class="down">{{ t.failed }}</em></span>
              <span v-else-if="e.kind === 'down'" class="said">{{ t.rows.monitor }} <em class="down">{{ t.rows.down }}</em></span>
              <span v-else-if="e.kind === 'told'" class="said">{{ t.rows.told }} <small>{{ t.rows.channel }}</small></span>
              <span v-else-if="e.kind === 'run'" class="said">{{ t.rule }} <small>{{ facts.actor }}</small></span>
              <span v-else-if="e.kind === 'session'" class="said">{{ t.rows.session }} <small>SSH · {{ facts.machine }}</small></span>
              <span v-else-if="e.kind === 'up'" class="said">{{ t.rows.monitor }} <em class="up">{{ t.rows.up }}</em></span>
              <span v-else class="said">{{ t.alert }} <em class="up">{{ t.rows.resolved }}</em></span>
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

/* the light the frame stands in: its own, the fire's while the monitor is not up, and once the green of its return */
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

button {
  color: inherit;
  font: inherit;
  text-align: left;
}

/* The loop: a stage is a length of the line, as long as it took, which fills as it passes, and under it its name
   and its seconds. Pressed, it is where the replay goes */
.stages {
  display: grid;
  margin: 0;
  padding: 24px 24px 12px;
  border-bottom: 1px solid var(--line);
  gap: 0 4px;
  grid-template-columns: var(--widths);
  list-style: none;
}

.stages li {
  position: relative;
  color: var(--ink-2);
  font-size: 15px;
  line-height: 20px;
  white-space: nowrap;
}

.stages button {
  display: flex;
  width: 100%;
  align-items: baseline;
  padding: 14px 18px 6px 0;
  gap: 2px 14px;
}

.stages button:hover:enabled .name {
  color: var(--ink);
}

.stages .reached .name {
  color: var(--ink);
}

.name {
  font-weight: 500;
}

.name i,
.state i,
.dots i,
.places li > i {
  display: inline-block;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--night-tick);
}

.name i {
  margin-right: 8px;
  vertical-align: 1px;
}

.reached .name .down,
.state.down i,
.places .fails > i,
.dots .fails {
  background: var(--ember);
  box-shadow: 0 0 9px color-mix(in oklab, var(--ember) 80%, transparent);
}

.done .name .up,
.state.up i {
  background: var(--well);
  box-shadow: 0 0 9px color-mix(in oklab, var(--well) 70%, transparent);
}

.state.degraded i {
  background: var(--amber);
  box-shadow: 0 0 9px color-mix(in oklab, var(--amber) 70%, transparent);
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

.count {
  font-variant-numeric: tabular-nums;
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
  pointer-events: none;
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

/* The film: the monitor as it is at this second, the act, and the controls */
.film {
  --cols: var(--c);
  --rows: var(--r);
  --amber: oklch(0.8 0.15 80);
  display: flex;
  min-width: 0;
  flex-direction: column;
  background: #0a0b0c;
}

.monitor {
  display: flex;
  height: 46px;
  flex: none;
  align-items: center;
  padding: 0 20px;
  border-bottom: 1px solid var(--line);
  font-size: 13.5px;
  gap: 12px;
  white-space: nowrap;
}

.kind {
  font-weight: 500;
}

.monitor code {
  overflow: hidden;
  color: var(--ink-2);
  font-family: var(--mono);
  font-size: 12.5px;
  text-overflow: ellipsis;
}

.state {
  display: inline-flex;
  align-items: center;
  gap: 7px;
}

.state.down {
  color: var(--ember);
}

.state.degraded {
  color: var(--amber);
}

.dots {
  display: inline-flex;
  margin-left: auto;
  gap: 7px;
}

.dots i {
  background: var(--well);
}

/* The room of the terminal, kept for every act: a character is 0.6 of the type's size wide, a line 1.3333 of it
   high, and the player adds its border. */
.acts {
  container-type: inline-size;
}

.room {
  --type: calc((100cqw - 2px) / (var(--cols) * 0.6 + 1.5));
  position: relative;
  height: calc(var(--rows) * var(--type) * 1.3333 + var(--type) * 1.5 + 2px);
  overflow: hidden;
  container-type: size;
}

/* one act gives way to the next in place */
.act {
  position: absolute;
  inset: 0;
  opacity: 0;
  transform: translateY(var(--rise));
  transition:
    opacity var(--arrive) var(--ease),
    transform var(--arrive) var(--ease),
    visibility 0s var(--arrive);
  visibility: hidden;
}

.act.on {
  opacity: 1;
  transform: none;
  transition-delay: 0s;
  visibility: visible;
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

.terminal :deep(.asciinema-player-theme-night) {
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

.terminal :deep(.ap-player) {
  border-radius: 0;
}

/* Beacon's acts: the probe locations, and beside them what Beacon did, a line each with the wait before it */
.beacon {
  display: grid;
  align-content: center;
  padding: clamp(16px, 3cqw, 32px);
  font-size: clamp(13px, 1.95cqw, 15px);
  line-height: 1.6;
  gap: 20px clamp(20px, 4cqw, 40px);
  grid-template-columns: minmax(0, 5fr) minmax(0, 8fr);
}

h4 {
  margin: 0 0 8px;
  color: var(--ink-2);
  font-size: inherit;
  font-weight: 400;
}

.places ul,
.cards {
  margin: 0;
  padding: 0;
  list-style: none;
}

.places li {
  display: flex;
  align-items: center;
  padding: clamp(4px, 1cqw, 9px) 0;
  border-top: 1px solid var(--line);
  gap: 10px;
  white-space: nowrap;
}

.places li > i {
  flex: none;
  background: var(--well);
  box-shadow: 0 0 9px color-mix(in oklab, var(--well) 60%, transparent);
}

.places em {
  margin-left: auto;
  color: var(--ink-2);
  font-style: normal;
}

.places .fails em {
  color: var(--ember);
}

.places time,
.when time {
  min-width: 4.4em;
  color: var(--ink-2);
  font-size: 0.93em;
  font-variant-numeric: tabular-nums;
  text-align: right;
}

.cards > li {
  position: relative;
}

/* the wait: a short length of line between two things, which fills while it passes */
.wait {
  display: block;
  width: 2px;
  height: clamp(8px, 3cqw, 24px);
  margin-left: 22px;
  background: var(--line);
}

.wait b {
  display: block;
  height: 100%;
  background: var(--ink-2);
  transform-origin: top;
}

.card {
  position: relative;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  padding: clamp(8px, 1.8cqw, 14px) 16px;
  border: 1px solid transparent;
  border-radius: 10px;
  background:
    linear-gradient(180deg, #17191d, #111215) padding-box,
    var(--edge) border-box;
  gap: 0 12px;
  opacity: 0.34;
  transition: opacity var(--arrive) var(--ease);
}

.lit .card {
  opacity: 1;
}

/* as a thing happens, the fire's light goes once along its edge */
.card::after {
  position: absolute;
  inset: -1px;
  padding: 1px;
  border-radius: inherit;
  background: linear-gradient(100deg, var(--fire), var(--ember) 40%, transparent 75%);
  content: '';
  mask:
    linear-gradient(#000 0 0) content-box exclude,
    linear-gradient(#000 0 0);
  opacity: 0;
  pointer-events: none;
}

.who {
  display: inline-flex;
  align-items: center;
  gap: 7px;
}

.who svg {
  width: 20px;
  height: 20px;
  padding: 3px;
  border-radius: 5px;
  background: #26282d;
  color: var(--ink-2);
}

.text {
  color: var(--ink-2);
}

.when {
  display: inline-flex;
  align-items: baseline;
  margin-left: auto;
  gap: 12px;
}

.after {
  color: var(--ink-2);
  font-size: 0.93em;
}

/* what has not happened yet has no time, and its wait no seconds until it begins */
li:not(.lit) > .card .when time,
li:not(.lit, .waits) > .card .after {
  visibility: hidden;
}

.sum .when time {
  color: var(--ink);
  font-size: 15px;
  font-weight: 500;
}

/* The controls: stop and go, the event's own clock, and the way back to the first failed check */
.controls {
  display: flex;
  height: 44px;
  flex: none;
  align-items: center;
  padding: 0 12px 0 8px;
  border-top: 1px solid var(--line);
  gap: 6px;
}

.play {
  display: grid;
  width: 32px;
  height: 32px;
  border-radius: 7px;
  place-items: center;
}

.play svg {
  width: 13px;
  height: 13px;
}

.controls > time {
  color: var(--ink-2);
  font-family: var(--mono);
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.restart {
  position: relative;
  display: inline-flex;
  height: 30px;
  align-items: center;
  margin-left: auto;
  padding: 0 12px 0 9px;
  border-radius: 7px;
  color: var(--ink-2);
  font-size: 13.5px;
  gap: 7px;
  transition: transform var(--quick) var(--ease);
}

.restart svg {
  width: 16px;
  height: 16px;
}

.play:hover:enabled,
.restart:hover:enabled {
  background: rgb(255 255 255 / 0.07);
  color: var(--ink);
}

/* at the end it is what there is to do */
.restart.ended {
  background: linear-gradient(180deg, var(--fill-lit), var(--fill));
  color: var(--fill-ink);
  font-weight: 500;
}

.restart:active:enabled svg {
  transform: rotate(-30deg);
}

/* The record of the whole loop: the time, whose line it is, and what was done */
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

.record ol {
  position: relative;
  overflow-y: auto;
  margin: 0;
  padding: 0 8px 12px;
  list-style: none;
}

.record button {
  display: grid;
  width: 100%;
  align-items: start;
  padding: 8px 12px;
  border-radius: 7px;
  color: var(--ink-2);
  font-size: 13px;
  line-height: 20px;
  gap: 0 10px;
  grid-template-columns: 62px 18px minmax(0, 1fr);
}

.record time {
  font-family: var(--mono);
  font-size: 12px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.by {
  width: 18px;
  height: 18px;
  margin-top: 1px;
}

.agent .by {
  padding: 2px;
  border-radius: 5px;
  background: #26282d;
}

.beacon > .by {
  color: var(--ink);
}

.record code {
  font-family: var(--mono);
  overflow-wrap: anywhere;
}

/* Beacon's lines are said in its own words, and are ink; the agent's are what it typed */
.said {
  color: var(--ink);
}

.said small {
  margin-left: 6px;
  color: var(--ink-2);
  font-size: inherit;
}

.said em {
  margin-left: 6px;
  font-style: normal;
}

.said .down {
  color: var(--ember);
}

.said .up {
  color: var(--well);
}

.record button:hover:enabled {
  color: var(--ink);
}

.record button[aria-current] {
  background: var(--ink);
  color: var(--night);
}

.record button[aria-current] :is(.said, .said small, .said em, .by) {
  color: inherit;
}

.record button[aria-current].agent .by {
  background: none;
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

  .lit .card::after {
    animation: pass 1100ms ease-out both;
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

@keyframes pass {
  from {
    opacity: 0;
  }

  20% {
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

  /* as high as the film, however long the record is */
  .record {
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
  .record {
    border-top: 1px solid var(--line);
  }

  .record ol {
    max-height: 320px;
  }
}

@media (max-width: 640px) {
  .stages {
    padding: 16px 16px 8px;
  }

  .stages li {
    font-size: 12px;
  }

  .stages button {
    flex-direction: column;
    padding: 10px 10px 4px 0;
  }

  .stages li:last-child button {
    padding-right: 0;
  }

  .name i {
    margin-right: 6px;
  }

  /* under the name, not under its dot */
  .name:has(i) + .took {
    padding-left: 13px;
  }

  .film {
    --cols: var(--phone-c);
    --rows: var(--phone-r);
  }

  .monitor {
    padding: 0 14px;
    gap: 9px;
  }

}

/* A film too narrow for the act as it is drawn: smaller, each thing on one line; narrower still, one under the
   other; and where that is too high, the locations are only the dots over the film */
@container (max-width: 640px) {
  .beacon {
    padding: 12px 14px;
    font-size: 12.5px;
    gap: 10px 18px;
  }

  h4 {
    margin-bottom: 4px;
  }

  .places li {
    padding: 3px 0;
  }

  .places time {
    display: none;
  }

  .card {
    flex-wrap: nowrap;
    padding: 6px 12px;
    gap: 0 9px;
    white-space: nowrap;
  }

  .text,
  .who {
    display: block;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .who svg {
    display: none;
  }

  .when {
    gap: 9px;
  }

  .wait {
    height: 8px;
    margin-left: 16px;
  }
}

@container (max-width: 460px) {
  .beacon {
    grid-template-columns: minmax(0, 1fr);
  }

  .places time {
    display: inline;
  }
}

@container (max-width: 460px) and (max-height: 330px) {
  .places {
    display: none;
  }
}

@media (max-width: 380px) {
  .stages {
    padding-inline: 12px;
  }

  .stages li {
    font-size: 11px;
  }

  .stages button {
    padding-right: 6px;
  }
}
</style>
