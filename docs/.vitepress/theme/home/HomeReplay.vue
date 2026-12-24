<script setup lang="ts">
// The whole loop, replayed on one clock (recording.data.ts, whole): what Beacon did before the agent, the agent's
// session, and what Beacon did after it.
//
// Before: the probe locations fail, the monitor is degraded and, at the third of them, down (the verdict: the light
// goes from the locations to the monitor; the other two fail after it), the notification goes to its channel, the
// self-healing rule starts the agent, and its session opens. These are Beacon's own things, drawn from the record in
// the console's words; a wait between two of them is shown as it passes, shortened as the film's pauses are.
// The session: the recording, played by asciinema-player (docs/public/landing links to the files Beacon serves, in
// internal/web/static), loaded when the section comes near, at twice its speed unless another is chosen; the clock
// and the stages' seconds are the event's own at any speed.
// What the agent changed in a file is shown over the terminal as it happens.
// After: the locations see the service again one after another, the monitor is up, the alert is resolved, and how
// long the loop took stands over it all at the end.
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
const speeds = [1, 2, 4];
const speed = ref(2); // of the session's film
const loaded = ref(false);
const playing = ref(false);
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
const judged = down.at + 0.34; // the verdict is the monitor's once the light of the third failure has come over to it
const cleared = up.at + 0.25 + 4 * 0.12; // every location has seen the service again, one after another
const healed = cleared + 0.34; // and the monitor is up once their light has come over to it
const total = resolved.at + 0.7; // when the loop's seconds come over it all
const changes = whole.record.filter((e) => e.kind === 'file' && e.lines);
const show = 7; // seconds of the film a file's change stays over the terminal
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

const act = computed(() => (now.value < whole.before ? 0 : now.value < whole.turn ? 1 : 2));
const current = computed(() => (now.value >= whole.end ? -1 : whole.record.findLastIndex((e) => e.at <= now.value + 0.05)));
const state = computed(() => (now.value < probe.at || now.value >= healed ? 'up' : now.value < judged ? 'degraded' : 'down'));
const relieved = computed(() => mounted.value && now.value >= healed);
const changing = computed(() => changes.find((e) => act.value === 1 && now.value >= e.at && now.value < e.at + show));
// how far the line the replay is at has come towards the next
const going = computed(() => {
  const [e, next] = [whole.record[current.value], whole.record[current.value + 1]];
  return e ? part(now.value, e.at, next?.at ?? whole.end) : 0;
});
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

// The probe locations: which sees the failure at this second, since when, and whether it has seen the service again.
// The record names one at the first failed check and three at the verdict: the last of these fails as the verdict is
// given, the ones before it a moment earlier each; the others, which it does not name, after it and without a time
// (whole.follow). They see the service again one after another, from the top.
const named = [...new Set([...(probe.locations ?? []), ...(down.locations ?? [])])];
const quorum = down.locations?.length ?? 0;
const places = computed(() =>
  Object.entries(t.value.towers).map(([key, name], i) => {
    const n = named.indexOf(key);
    const first = probe.locations?.includes(key);
    const from = first ? probe.at : n >= 0 ? down.at - (named.length - 1 - n) * 0.55 : (whole.follow[Object.keys(t.value.towers).filter((k) => !named.includes(k)).indexOf(key)] ?? down.at);
    const back = now.value >= up.at + 0.25 + i * 0.12;
    const fails = now.value >= from && !back;
    const timed = first || (n >= 0 && now.value >= down.at);
    return { key, name, fails, back, quiet: n < 0, word: fails ? t.value.failed : back ? t.value.rows.up : '', time: fails && timed ? (first ? probe : down).time : '' };
  }),
);
const failing = computed(() => places.value.filter((p) => p.fails).length);

// What Beacon did, a line each: lit when the replay has come to it; the wait before it fills as it passes.
type Card = { label: string; text?: string; who?: boolean; state?: string; word?: string; time: string; lit: boolean; wait: number; after?: number; sum?: boolean };
const card = (at: number, from: number, rest: Omit<Card, 'lit' | 'wait'>): Card => ({ ...rest, lit: now.value >= at, wait: part(now.value, from, at) });
const before = computed<Card[]>(() => {
  const r = t.value.rows;
  const given = now.value >= judged;
  return [
    { label: r.monitor, state: state.value, word: stateWord.value, time: given ? down.time : now.value >= probe.at ? probe.time : '', lit: true, wait: part(now.value, probe.at, down.at), after: given ? between(probe, down) : undefined },
    card(told.at, down.at, { label: t.value.channel, text: r.channel, time: told.time, after: between(down, told) }),
    card(run.at, told.at, { label: t.value.rule, who: true, time: run.time }),
    card(session.at, run.at, { label: r.session, text: `SSH · ${facts.machine}`, time: session.time, after: between(run, session) }),
  ];
});
const after = computed<Card[]>(() => [
  { label: t.value.rows.monitor, state: state.value, word: stateWord.value, time: now.value >= healed ? up.time : '', lit: true, wait: 1, after: now.value >= healed ? loop.confirmed : undefined },
  card(resolved.at, healed, { label: t.value.alert, state: 'up', word: t.value.rows.resolved, time: resolved.time, after: between(up, resolved) }),
]);
// The loop's seconds, counted up as they arrive, and the words around them.
const sum = computed(() => Math.round(loop.whole * (1 - (1 - part(now.value, total + 0.25, total + 1.4)) ** 3)));
const unit = t.value.seconds(loop.whole).split(String(loop.whole));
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
        speed: speed.value,
        terminalFontFamily: "'Geist Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace",
      });
      // the film's own end gives the clock back; a press on the film itself stops and starts the whole replay
      p.addEventListener('ended', () => {
        if (!filming || player.value !== p) return;
        filming = false;
        to(whole.after);
        playing.value = true;
        go();
      });
      p.addEventListener('pause', () => {
        if (filming && playing.value && player.value === p) playing.value = false;
      });
      p.addEventListener('playing', () => {
        if (!filming || playing.value || player.value !== p) return;
        playing.value = true;
        go();
      });
      player.value = p;
      loaded.value = true;
      return p;
    })
    .catch(() => undefined)); // the page keeps the still picture, and the clock goes over it

// film gives the clock to the film, at the second the replay is at.
const film = async (): Promise<void> => {
  const p = await load();
  if (!p || p !== player.value || !playing.value || act.value !== 1) return;
  filming = true;
  await p.seek(Math.max(now.value - whole.before, 0));
  if (playing.value && act.value === 1 && p === player.value) await p.play();
};

// pace sets the speed of the session's film. The player has its speed from the start, so it is made anew and goes
// on from where the replay is.
const pace = (times: number): void => {
  if (times === speed.value) return;
  speed.value = times;
  if (!loading) return;
  filming = false;
  player.value?.dispose();
  player.value = undefined;
  loading = undefined;
  if (playing.value && act.value === 1) void film();
  else void load();
};

const step = (time: number): void => {
  frame = 0;
  if (!playing.value) return;
  const passed = Math.min((time - last) / 1000, 0.1);
  last = time;
  if (filming && player.value) {
    void Promise.resolve(player.value.getCurrentTime()).then((at) => {
      if (!filming || !playing.value) return;
      to(Math.min(whole.before + Number(at), whole.turn));
      // from where the probes agree the clock is the replay's own again, at its own pace
      if (now.value < whole.turn) return;
      filming = false;
      last = performance.now();
      void player.value?.pause();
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
  <div class="centre lifts" :class="[state, { relieved }]">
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
        <header class="monitor" :class="state">
          <span class="kind">{{ t.rows.monitor }}</span>
          <code>{{ address }}</code>
          <span :key="state" class="state" :class="state"><i />{{ stateWord }}</span>
          <span class="with" :class="{ on: act === 1 }">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                          <rect x="4" y="8" width="16" height="12" rx="3" />
                          <path d="M12 8V4H9M9 14h.01M15 14h.01M2 14h2M20 14h2" />
                        </svg>
            {{ facts.actor }}<small>SSH · {{ facts.machine }}</small>
          </span>
          <span class="dots" role="img" :aria-label="t.locations"><i v-for="p in places" :key="p.key" :class="{ fails: p.fails }" /></span>
        </header>

        <div class="acts">
          <div class="room">
            <template v-for="(cards, n) in [before, after]" :key="n">
              <section class="act beacon" :class="[n ? 'last' : 'first', { on: act === n * 2, struck: now >= down.at, judged: now >= judged, cleared: now >= cleared, healed: now >= healed, summed: now >= total }]" :aria-hidden="act !== n * 2">
                <div class="facts">
                  <div class="places">
                    <h4>
                      {{ t.locations }}
                      <span class="tally" :class="{ on: failing > 0, enough: failing >= quorum }" aria-hidden="true"><b>{{ failing }}</b> / {{ places.length }}</span>
                      <i class="beam"><i /></i>
                    </h4>
                    <ul>
                      <li v-for="p in places" :key="p.key" :class="{ fails: p.fails, back: p.back, quiet: p.quiet }">
                        <i /><span>{{ p.name }}</span><em :key="p.word">{{ p.word }}</em><time>{{ p.time }}</time>
                      </li>
                    </ul>
                  </div>
                  <ol class="cards">
                    <li v-for="(c, i) in cards" :key="i" :class="[c.state && !i ? `is-${c.state}` : '', { lit: c.lit, waits: c.wait > 0 }]">
                      <span v-if="i" class="wait"><b :style="{ transform: `scaleY(${c.wait})` }" /></span>
                      <div class="card">
                        <i v-if="!i" class="lit-by" />
                        <span class="kind">{{ c.label }}</span>
                        <span v-if="c.state" :key="c.state" class="state" :class="c.state"><i />{{ c.word }}</span>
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
                </div>
                <div v-if="n" class="sum">
                  <i class="dawn" />
                  <p class="span">{{ t.stages[0] }}<i aria-hidden="true" />{{ t.stages[3] }}</p>
                  <p class="figure"><b>{{ sum }}</b><span>{{ unit.join('').trim() }}</span></p>
                </div>
              </section>
            </template>
            <section class="act session" :class="{ on: act === 1 }" :aria-hidden="act !== 1">
              <pre v-if="!loaded" class="still" role="img" :aria-label="t.terminal">{{ recording.still }}</pre>
              <div ref="screen" class="terminal" />
              <div v-for="(e, i) in changes" :key="i" class="change" :class="{ on: changing === e }" aria-hidden="true">
                <p>
                  <span>{{ t.changed }}</span><code>{{ e.file }}</code><b><i class="new">+{{ e.added }}</i> <i class="old">−{{ e.removed }}</i></b>
                </p>
                <ol>
                  <li v-for="(l, k) in e.lines!.old" :key="`o${k}`" class="old" :style="{ '--k': k }"><i>−</i><code>{{ l }}</code></li>
                  <li v-for="(l, k) in e.lines!.new" :key="`n${k}`" class="new" :style="{ '--k': k }"><i>+</i><code>{{ l }}</code></li>
                </ol>
              </div>
            </section>
          </div>
        </div>

        <footer class="controls">
          <button type="button" class="play" :disabled="!mounted" :aria-label="playing ? t.pause : t.play" :title="playing ? t.pause : t.play" @click="toggle">
            <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path :d="playing ? 'M3 2h3.6v12H3zM9.4 2H13v12H9.4z' : 'M3.5 1.8v12.4L14 8z'" /></svg>
          </button>
          <time>{{ clock }}</time>
          <span class="speed" :class="{ on: act === 1 && mounted }" role="group" :aria-label="t.speed">
            <small>{{ t.speed }}</small>
            <span>
              <button v-for="n in speeds" :key="n" type="button" :aria-pressed="n === speed" :disabled="act !== 1 || !mounted" @click="pace(n)">{{ n }}×</button>
            </span>
          </span>
          <button type="button" class="restart" :class="{ ended: now >= whole.end }" :disabled="!mounted" @click="seek(0)">
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M4 10a6 6 0 1 0 1.8-4.3L4 7.5M4 4v3.5h3.5" />
            </svg>
            <span>{{ t.restart }}</span>
          </button>
        </footer>
      </div>

      <div class="record">
        <h3>{{ t.timeline }}<span>{{ whole.record.length }}</span></h3>
        <ol ref="list">
          <li v-for="(e, i) in whole.record" :key="i" :class="{ ahead: e.at > now + 0.05 }">
            <button type="button" :class="e.who" :disabled="!mounted" :aria-current="i === current ? 'step' : undefined" @click="seek(e.at)">
              <time>{{ e.time }}</time>
              <HomeMark v-if="e.who === 'beacon'" class="by" />
              <svg v-else class="by" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="4" y="8" width="16" height="12" rx="3" />
                <path d="M12 8V4H9M9 14h.01M15 14h.01M2 14h2M20 14h2" />
              </svg>
              <code v-if="e.kind === 'command'">{{ e.command }}</code>
              <span v-else-if="e.kind === 'file'" class="said">
                {{ t.changed }} <code>{{ e.file }}</code> <span class="lines"><i class="new">+{{ e.added }}</i> <i class="old">−{{ e.removed }}</i></span>
              </span>
              <span v-else-if="e.kind === 'probe'" class="said">{{ (e.locations ?? []).map((l) => t.towers[l]).join(t.rows.comma) }} <em class="down">{{ t.failed }}</em></span>
              <span v-else-if="e.kind === 'down'" class="said">{{ t.rows.monitor }} <em class="down">{{ t.rows.down }}</em></span>
              <span v-else-if="e.kind === 'told'" class="said">{{ t.rows.told }} <small>{{ t.rows.channel }}</small></span>
              <span v-else-if="e.kind === 'run'" class="said">{{ t.rule }} <small>{{ facts.actor }}</small></span>
              <span v-else-if="e.kind === 'session'" class="said">{{ t.rows.session }} <small>SSH · {{ facts.machine }}</small></span>
              <span v-else-if="e.kind === 'up'" class="said">{{ t.rows.monitor }} <em class="up">{{ t.rows.up }}</em></span>
              <span v-else class="said">{{ t.alert }} <em class="up">{{ t.rows.resolved }}</em></span>
              <i v-if="i === current" class="going" :style="{ transform: `scaleX(${going})` }" />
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

.degraded .light.alarm {
  opacity: 0.4;
}

.down .light.alarm {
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
  position: relative;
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
  position: relative;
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

/* under the monitor, the fire's line while it is not up, and once the green of its return */
.monitor::before,
.monitor::after {
  position: absolute;
  right: 0;
  bottom: -1px;
  left: 0;
  height: 1px;
  background: linear-gradient(90deg, transparent, var(--ember) 18%, var(--fire) 50%, var(--ember) 82%, transparent);
  content: '';
  opacity: 0;
  transition: opacity 900ms ease-in-out;
}

.monitor::after {
  background: linear-gradient(90deg, transparent, var(--well) 30%, var(--well) 70%, transparent);
}

.monitor.degraded::before {
  opacity: 0.4;
}

.monitor.down::before {
  opacity: 1;
}

/* who is at work on the machine, while the session is on */
.with {
  display: inline-flex;
  align-items: center;
  margin-left: auto;
  color: var(--ink);
  gap: 7px;
  opacity: 0;
  transform: translateX(8px);
  transition:
    opacity var(--arrive) var(--ease),
    transform var(--arrive) var(--ease);
}

.with.on {
  opacity: 1;
  transform: none;
  transition-delay: 240ms;
}

.with svg {
  width: 20px;
  height: 20px;
  padding: 3px;
  border-radius: 5px;
  background: #26282d;
  color: var(--ink-2);
}

.with small {
  margin-left: 3px;
  color: var(--ink-2);
  font-size: inherit;
}

.dots {
  display: inline-flex;
  margin-left: 14px;
  gap: 7px;
}

.dots i {
  background: var(--well);
}

/* The room of the terminal, kept for every act: a character is 0.6 of the type's size wide, a line 1.3333 of it
   high, and the player adds its border. */
.film {
  container-type: inline-size;
}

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

/* One act gives way to the next in place: Beacon's draws back, the terminal opens from where the session's line
   stood, and what Beacon does after it rises as everything on the page does */
.act {
  position: absolute;
  inset: 0;
  opacity: 0;
  transition:
    opacity 300ms ease-out,
    transform var(--arrive) var(--ease),
    visibility 0s var(--arrive);
  visibility: hidden;
}

.first {
  transform: scale(0.972);
}

.session {
  transform: scale(0.86);
  transform-origin: 72% 84%;
}

.last {
  transform: translateY(var(--rise));
}

/* the terminal's edge shows once as it opens */
.session::after {
  position: absolute;
  inset: 0;
  box-shadow:
    inset 0 0 0 1px rgb(255 255 255 / 0.34),
    inset 0 0 60px rgb(255 255 255 / 0.07);
  content: '';
  opacity: 0;
  pointer-events: none;
}

.act.on {
  opacity: 1;
  transform: none;
  transition:
    opacity var(--arrive) var(--ease) 160ms,
    transform var(--settle) var(--ease) 160ms,
    visibility 0s;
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
  overflow: hidden;
}

.facts {
  display: grid;
  height: 100%;
  align-content: center;
  padding: clamp(16px, 3cqw, 32px);
  font-size: clamp(13px, 1.95cqw, 15px);
  line-height: 1.6;
  --gap: clamp(20px, 4cqw, 40px);
  --under: 8px;
  gap: 20px var(--gap);
  grid-template-columns: minmax(0, 5fr) minmax(0, 8fr);
  transition:
    opacity var(--settle) var(--ease),
    transform 1100ms var(--ease);
}

/* the verdict: the fire's light goes once along the line under the locations' count and over to the monitor */
.beam {
  position: absolute;
  top: calc(100% + var(--under) - 10px);
  right: calc(-1 * var(--gap));
  left: 0;
  height: 21px;
  overflow: hidden;
  pointer-events: none;
}

.beam i {
  position: absolute;
  inset: 0;
  background:
    linear-gradient(90deg, transparent, var(--ember) 55%, var(--fire) 90%, #fff) 0 9.5px / 100% 2px no-repeat,
    radial-gradient(closest-side, color-mix(in oklab, var(--fire) 90%, transparent), transparent) 100% 50% / 64px 20px no-repeat;
  opacity: 0;
}

h4 {
  position: relative;
  display: flex;
  justify-content: space-between;
  margin: 0 0 var(--under);
  color: var(--ink-2);
  font-size: inherit;
  font-weight: 400;
}

/* how many of the locations fail: at the third the verdict is given */
.tally {
  font-variant-numeric: tabular-nums;
  opacity: 0;
  transform-origin: right center;
  transition: opacity var(--arrive) var(--ease);
}

.tally.on {
  opacity: 1;
}

.tally b {
  color: var(--amber);
  font-weight: 500;
}

.tally.enough b {
  color: var(--ember);
}

.places ul,
.cards {
  margin: 0;
  padding: 0;
  list-style: none;
}

.places li {
  position: relative;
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

/* a failing location has the fire's light on its line, fainter where the record has no time for it; around its
   dot a ring goes out once as it fails, and once as it sees the service again */
.places li::before {
  position: absolute;
  inset: 0 -10px;
  border-radius: 6px;
  background: linear-gradient(90deg, color-mix(in oklab, var(--ember) 17%, transparent), transparent 88%);
  content: '';
  opacity: 0;
  transition: opacity 500ms ease-out;
}

.places .fails::before {
  opacity: 1;
}

.places .quiet.fails::before {
  opacity: 0.5;
}

.places li > i::after {
  position: absolute;
  inset: -10px;
  border-radius: 50%;
  background: radial-gradient(closest-side, transparent 30%, color-mix(in oklab, var(--well) 70%, transparent) 55%, transparent);
  content: '';
  opacity: 0;
}

.places .fails > i::after {
  background: radial-gradient(closest-side, transparent 30%, color-mix(in oklab, var(--ember) 80%, transparent) 55%, transparent);
}

.places li > * {
  position: relative;
}

.places em {
  margin-left: auto;
  color: var(--ink-2);
  font-style: normal;
}

.places .back em {
  color: var(--well);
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

/* the monitor's own line is the larger, and has the fire's edge and its light while the monitor is down */
.cards > li:first-child .card {
  padding-block: clamp(10px, 2.3cqw, 19px);
}

.cards > li:first-child .state {
  font-size: 1.14em;
  font-weight: 600;
  transform-origin: left center;
}

.card::before {
  position: absolute;
  inset: -1px;
  padding: 1px;
  border-radius: inherit;
  background: linear-gradient(100deg, var(--fire), var(--ember) 45%, color-mix(in oklab, var(--ember) 35%, transparent));
  content: '';
  mask:
    linear-gradient(#000 0 0) content-box exclude,
    linear-gradient(#000 0 0);
  opacity: 0;
  pointer-events: none;
  transition: opacity var(--settle) var(--ease);
}

/* the light as it arrives in the monitor's line, from the side of the locations */
.card > .lit-by {
  position: absolute;
  inset: 0;
  overflow: hidden;
  border-radius: inherit;
  pointer-events: none;
}

.lit-by::before {
  position: absolute;
  inset: 0;
  background: linear-gradient(90deg, transparent, color-mix(in oklab, var(--fire) 30%, transparent) 72%, color-mix(in oklab, #fff 22%, transparent) 97%, transparent);
  content: '';
  opacity: 0;
}

.is-degraded .card::before {
  background: linear-gradient(100deg, var(--amber), transparent 70%);
  opacity: 0.6;
}

.is-down .card {
  background:
    linear-gradient(180deg, color-mix(in oklab, var(--ember) 15%, #17191d), color-mix(in oklab, var(--ember) 5%, #111215)) padding-box,
    var(--edge) border-box;
  box-shadow: 0 0 34px color-mix(in oklab, var(--ember) 16%, transparent);
}

.is-down .card::before {
  opacity: 0.85;
}

/* after the agent the light is the green of the service seen again */
.last .card::after {
  background: linear-gradient(100deg, var(--well), color-mix(in oklab, var(--well) 50%, transparent) 50%, transparent 80%);
}

.last .beam i {
  background:
    linear-gradient(90deg, transparent, color-mix(in oklab, var(--well) 60%, transparent) 55%, var(--well) 90%, #fff) 0 9.5px / 100% 2px no-repeat,
    radial-gradient(closest-side, color-mix(in oklab, var(--well) 80%, transparent), transparent) 100% 50% / 64px 20px no-repeat;
}

.last .lit-by::before {
  background: linear-gradient(90deg, transparent, color-mix(in oklab, var(--well) 26%, transparent) 72%, color-mix(in oklab, #fff 20%, transparent) 97%, transparent);
}

.cards .state.up {
  color: var(--well);
}

/* The loop's seconds, over what Beacon did after the agent, which draws back behind them: the last picture */
.last.summed .facts {
  opacity: 0;
  transform: scale(0.96);
  transition-duration: 380ms, 700ms;
}

.sum {
  position: absolute;
  inset: 0;
  display: grid;
  align-content: center;
  justify-items: center;
  opacity: 0;
  pointer-events: none;
  transition: opacity var(--settle) var(--ease);
}

.summed .sum {
  opacity: 1;
  transition-delay: 240ms;
}

.dawn {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(ellipse 62% 64% at 50% 112%, color-mix(in oklab, var(--well) 36%, transparent), transparent 72%),
    radial-gradient(ellipse 34% 30% at 50% 106%, color-mix(in oklab, var(--well) 30%, transparent), transparent 74%);
  opacity: 0;
  transform: translateY(22%);
  transition:
    opacity 1400ms ease-out,
    transform 1800ms var(--ease);
}

.summed .dawn {
  opacity: 1;
  transform: none;
}

.sum p {
  position: relative;
  margin: 0;
}

.span {
  color: var(--ink-2);
  font-size: clamp(13px, 2.3cqw, 17px);
}

.span i::before {
  margin: 0 0.6em;
  content: '→';
  font-style: normal;
}

.figure {
  display: flex;
  align-items: baseline;
  margin-top: 0.04em;
  background: linear-gradient(180deg, #fff 38%, color-mix(in oklab, var(--well) 46%, #fff));
  background-clip: text;
  color: transparent;
  font-size: min(27cqw, 42cqh, 176px);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  gap: 0.1em;
  letter-spacing: -0.045em;
  line-height: 1.05;
  transform: translateY(0.09em);
  transition: transform 1100ms var(--ease);
}

.summed .figure {
  transform: none;
  transition-delay: 240ms;
}

.figure b {
  font-weight: inherit;
}

.figure span {
  font-size: 0.3em;
  font-weight: 500;
  letter-spacing: 0;
}

/* What the agent changed in a file, over the terminal as it happens: the lines it took out and the lines it put in */
.change {
  position: absolute;
  right: clamp(10px, 2.4cqw, 22px);
  bottom: clamp(10px, 2.4cqw, 22px);
  width: min(100% - 2 * clamp(10px, 2.4cqw, 22px), 500px);
  padding: 12px 12px 10px;
  border: 1px solid transparent;
  border-radius: 12px;
  background:
    linear-gradient(180deg, #1d1f24, #141518) padding-box,
    var(--edge) border-box;
  box-shadow:
    0 0 0 1px rgb(0 0 0 / 0.5),
    0 18px 48px rgb(0 0 0 / 0.7);
  font-size: clamp(11.5px, 1.75cqw, 13px);
  line-height: 1.6;
  opacity: 0;
  transform: translateY(12px);
  transition:
    opacity 320ms ease-out,
    transform var(--arrive) var(--ease),
    visibility 0s var(--arrive);
  visibility: hidden;
}

.change.on {
  opacity: 1;
  transform: none;
  transition-delay: 0s;
  visibility: visible;
}

.change p {
  display: flex;
  margin: 0 4px 8px;
  color: var(--ink-2);
  gap: 9px;
  white-space: nowrap;
}

.change p code {
  overflow: hidden;
  color: var(--ink);
  font-family: var(--mono);
  font-size: 0.95em;
  text-overflow: ellipsis;
}

.change p b {
  margin-left: auto;
  font-weight: 400;
}

.new,
.old {
  font-style: normal;
}

.new {
  color: var(--well);
}

.old {
  color: var(--ember);
}

.change ol {
  display: grid;
  margin: 0;
  padding: 0;
  font-family: var(--mono);
  font-size: 0.93em;
  gap: 2px;
  grid-template-columns: minmax(0, 1fr);
  list-style: none;
}

.change li {
  display: flex;
  padding: 2px 8px;
  border-radius: 5px;
  gap: 9px;
  white-space: nowrap;
}

.change li.old {
  background: color-mix(in oklab, var(--ember) 12%, transparent);
  color: color-mix(in oklab, var(--ember) 55%, var(--ink-2));
  opacity: 0.62;
}

.change li.new {
  background: color-mix(in oklab, var(--well) 13%, transparent);
  color: var(--ink);
}

.change li i {
  flex: none;
  font-style: normal;
}

.change li.new i {
  color: var(--well);
}

.change li code {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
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

/* the session's speed, while the session is on */
.speed {
  display: inline-flex;
  align-items: center;
  margin-left: auto;
  color: var(--ink-2);
  font-size: 13px;
  gap: 9px;
  opacity: 0;
  transition:
    opacity var(--arrive) var(--ease),
    visibility 0s var(--arrive);
  visibility: hidden;
}

.speed.on {
  opacity: 1;
  transition-delay: 0s;
  visibility: visible;
}

.speed small {
  font-size: inherit;
}

.speed span {
  display: inline-flex;
  padding: 2px;
  border-radius: 7px;
  background: rgb(255 255 255 / 0.06);
  gap: 1px;
}

.speed button {
  min-width: 30px;
  height: 24px;
  padding: 0 6px;
  border-radius: 5px;
  font-family: var(--mono);
  font-size: 12px;
  text-align: center;
  transition:
    background-color var(--quick) ease-out,
    color var(--quick) ease-out;
}

.speed button:hover:enabled {
  color: var(--ink);
}

.speed button[aria-pressed='true'] {
  background: rgb(255 255 255 / 0.15);
  color: var(--ink);
}

.restart {
  position: relative;
  display: inline-flex;
  height: 30px;
  align-items: center;
  margin-left: 6px;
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
  position: relative;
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

/* what is still to come is fainter while the replay goes; the line it is at is lit, with the fire at its edge, and
   under it a line that fills until the next */
.record li {
  transition: opacity var(--arrive) var(--ease);
}

.record .ahead {
  opacity: 0.55;
}

.record button[aria-current] {
  background: linear-gradient(90deg, rgb(255 255 255 / 0.11), rgb(255 255 255 / 0.05));
  box-shadow: inset 2px 0 0 var(--fire);
  color: var(--ink);
}

.record button[aria-current].agent .by {
  color: var(--ink);
}

.going {
  position: absolute;
  right: 0;
  bottom: 0;
  left: 2px;
  height: 1px;
  background: linear-gradient(90deg, transparent, color-mix(in oklab, var(--fire) 80%, transparent));
  transform-origin: left;
}

.lines {
  margin-left: 2px;
  white-space: nowrap;
}

figcaption {
  padding: 14px 20px;
  border-top: 1px solid var(--line);
  color: var(--ink-2);
  font-size: 14px;
}

@media (prefers-reduced-motion: no-preference) {
  .relieved .light.relief,
  .relieved .monitor::after {
    animation: relief 3600ms ease-out both;
  }

  .lit .card::after {
    animation: pass 1100ms ease-out both;
  }

  .session.on::after {
    animation: pass 1000ms ease-out 160ms both;
  }

  .last.cleared .beam i {
    animation: beam 400ms ease-in both;
  }

  .last.healed .lit-by::before {
    animation: arrive 900ms var(--ease) both;
  }

  .last.healed .is-up .card {
    animation: ignite-well 1500ms ease-out both;
  }

  .last li:first-child .state.up {
    animation: strike 560ms var(--ease) both;
  }

  /* a state arrives in its place; the verdict with more weight, as its light arrives */
  .state,
  .places em {
    animation: land var(--arrive) var(--ease) both;
  }

  .first .state.down {
    animation: strike 560ms var(--ease) both;
  }

  .first.judged .is-down .card {
    animation: ignite 1300ms ease-out both;
  }

  .first.struck .beam i {
    animation: beam 400ms ease-in both;
  }

  .first.judged .lit-by::before {
    animation: arrive 900ms var(--ease) both;
  }

  .tally.enough {
    animation: enough 700ms var(--ease) both;
  }

  .places .fails > i::after,
  .places .back > i::after {
    animation: ring 900ms ease-out both;
  }

  .places .back > i::after {
    animation-name: ring-well;
  }

  /* the change itself: the old lines are struck, then the new ones are written */
  .change.on li.old {
    animation: struck 500ms ease-out calc(520ms + var(--k) * 110ms) both;
  }

  .change.on li.new {
    animation: written 520ms var(--ease) calc(980ms + var(--k) * 150ms) both;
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

@keyframes ignite-well {
  from {
    box-shadow:
      0 0 0 1px var(--well),
      0 0 70px color-mix(in oklab, var(--well) 60%, transparent);
  }
}

@keyframes land {
  from {
    opacity: 0;
    transform: translateY(0.45em);
  }
}

@keyframes strike {
  from {
    filter: blur(5px);
    opacity: 0;
    transform: scale(1.7);
  }
}

@keyframes ignite {
  from {
    box-shadow:
      0 0 0 1px var(--ember),
      0 0 70px color-mix(in oklab, var(--fire) 70%, transparent);
  }
}

@keyframes beam {
  from {
    opacity: 1;
    transform: translateX(-100%);
  }

  80% {
    opacity: 1;
  }

  to {
    opacity: 0;
    transform: none;
  }
}

@keyframes arrive {
  from {
    opacity: 1;
    transform: translateX(-100%);
  }

  to {
    opacity: 0;
    transform: translateX(100%);
  }
}

@keyframes enough {
  from {
    text-shadow: 0 0 18px var(--fire);
    transform: scale(1.5);
  }
}

@keyframes ring {
  from {
    opacity: 1;
    transform: scale(0.3);
  }

  to {
    opacity: 0;
    transform: scale(1.5);
  }
}

@keyframes ring-well {
  from {
    opacity: 1;
    transform: scale(0.3);
  }

  to {
    opacity: 0;
    transform: scale(1.5);
  }
}

@keyframes struck {
  from {
    opacity: 1;
  }
}

@keyframes written {
  from {
    opacity: 0;
    transform: translateX(-10px);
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

  /* the bar has room for the speed or for the words of the way back */
  .speed small,
  .speed.on + .restart span {
    display: none;
  }

  .speed:not(.on) {
    display: none;
  }

  .speed:not(.on) + .restart {
    margin-left: auto;
  }

  .speed.on + .restart {
    padding-right: 9px;
  }
}

/* A film too narrow for the act as it is drawn: smaller, each thing on one line; narrower still, one under the
   other; and where that is too high, the locations are only the dots over the film */
@container (max-width: 600px) {
  .with {
    display: none;
  }

  .dots {
    margin-left: auto;
  }
}

@container (max-width: 640px) {
  .facts {
    padding: 12px 14px;
    font-size: 12.5px;
    gap: 10px 18px;
  }

  .facts {
    --under: 4px;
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
  .facts {
    grid-template-columns: minmax(0, 1fr);
  }

  .beam {
    display: none;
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

/* a finger needs more room than the words take: the area that answers a touch is larger than what is drawn */
@media (pointer: coarse) {
  .speed button {
    position: relative;
  }

  .speed button::after {
    position: absolute;
    content: '';
    inset: -12px -6px;
  }
}
</style>
