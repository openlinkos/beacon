<script setup lang="ts">
// The sheet: the timeline of that night, as the console's page of an alert shows it (the time, what it was, who, and
// under it what was done), in the console's words. It is the event of the film (recording.data.ts), with some of its
// commands. It writes itself, a row at a time, each when the page's clock says (story.ts); where one thing led to the
// next (the verdict, the notification, the probes' agreement), the row says how many seconds lay between, counted as
// it comes. The sheet stands in a little light of its own; while the service is down that light is the fire's, which
// comes in at the corner where the horizon meets it, and when the service is up again it is green once.
import { computed } from 'vue';
import { data as recording } from './recording.data';
import { story } from './story';
import { useWords } from './words';

defineProps<{ turned?: boolean }>();
defineEmits<{ again: [] }>();

const t = useWords();
const { facts, loop } = recording;
const { at, down, up, answers, runs, start, file } = story;
const times = { '--down': `${at.down.toFixed(2)}s`, '--up': `${at.up.toFixed(2)}s` };
// the words around a row's seconds
const around = (seconds: number): string[] => t.value.after(seconds).split(String(seconds));
const command = (c: { at: string; command: string; exit?: number }) => ({ time: c.at, kind: t.value.rows.command, who: true, code: c.command, exit: c.exit });
const rows = computed(() => {
  const r = t.value.rows;
  const from = (down.locations ?? []).map((l) => t.value.towers[l]).join(r.comma);
  return [
    { at: at.down, time: down.at, kind: r.monitor, text: r.why(from), state: 'down', after: loop.judged },
    { at: at.told, time: facts.told.at, kind: r.told, facts: r.channel, less: true, after: loop.called },
    { at: at.session, time: facts.session.at, kind: r.session, who: true, facts: `SSH · ${facts.machine}` },
    { at: at.answers, ...command(answers), less: true },
    { at: at.runs, ...command(runs) },
    { at: at.file, time: file.at, kind: r.file, who: true, code: file.path, change: [file.added, file.removed] },
    { at: at.start, ...command(start) },
    { at: at.up, time: up.at, kind: r.monitor, state: 'up', after: loop.confirmed },
    { at: at.resolved, time: facts.resolved.at, kind: r.resolved },
  ];
});
</script>

<template>
  <div class="stand" :class="{ turned }" :style="times">
    <div class="hold">
      <i class="light" /><i class="light alarm" /><i class="light relief" />
      <figure class="panel" :aria-label="t.timeline">
        <i class="lit" />
    <header>
      <span>{{ t.timeline }}</span>
      <button type="button" :class="{ turned }" :aria-label="t.again" :title="t.again" @click="$emit('again')">
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M4 10a6 6 0 1 0 1.8-4.3L4 7.5M4 4v3.5h3.5" />
        </svg>
      </button>
    </header>
    <ol>
      <li v-for="(row, i) in rows" :key="i" :class="{ less: row.less }" :style="{ '--at': `${row.at.toFixed(2)}s` }">
        <time>{{ row.time }}</time>
        <div>
          <span class="kind">{{ row.kind }}</span>
          <span v-if="row.who" class="who">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <rect x="4" y="8" width="16" height="12" rx="3" />
              <path d="M12 8V4H9M9 14h.01M15 14h.01M2 14h2M20 14h2" />
            </svg>
            {{ facts.actor }}
          </span>
          <span v-if="row.state" class="state" :class="row.state"><i />{{ row.state === 'down' ? t.rows.down : t.rows.up }}</span>
          <span v-if="row.facts" class="facts">{{ row.facts }}</span>
          <span v-if="row.after" class="after">{{ around(row.after)[0] }}<span class="count" :style="{ '--to': row.after }"><i>{{ row.after }}</i></span>{{ around(row.after)[1] }}</span>
          <p v-if="row.text || row.code">
            <code v-if="row.code">{{ row.code }}</code><template v-else>{{ row.text }}</template>
            <span v-if="row.exit !== undefined" class="exit" :class="{ bad: row.exit }">{{ row.exit }}</span>
            <span v-if="row.change" class="exit">+{{ row.change[0] }} −{{ row.change[1] }}</span>
          </p>
        </div>
      </li>
    </ol>
    <a href="#replay" class="play" :style="{ '--at': `${at.play.toFixed(2)}s` }"><svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M3 1.8v12.4L14 8z" /></svg>{{ t.replay }}</a>
      </figure>
    </div>
  </div>
</template>

<style scoped>
.hold {
  position: relative;
}

/* the light the sheet stands in: its own, the fire's while the service is down, and the green of its return */
.light {
  position: absolute;
  z-index: -1;
  inset: -24% -40% -8% -46%;
  background: radial-gradient(ellipse 50% 50% at 50% 50%, rgb(255 238 222 / 0.12), transparent 70%);
  pointer-events: none;
}

.light.alarm {
  background: radial-gradient(ellipse 50% 50% at 42% 62%, color-mix(in oklab, var(--ember) 34%, transparent), transparent 70%);
  opacity: 0;
}

.light.relief {
  background: radial-gradient(ellipse 50% 50% at 50% 55%, color-mix(in oklab, var(--well) 30%, transparent), transparent 70%);
  opacity: 0;
}

.panel {
  position: relative;
  margin: 0;
  border: 1px solid transparent;
  border-bottom: 0;
  border-radius: 14px 14px 0 0;
  background:
    linear-gradient(180deg, #17191d, var(--night-sheet) 38%) padding-box,
    var(--edge) border-box;
  box-shadow:
    inset 0 1px 0 rgb(255 255 255 / 0.05),
    var(--shade);
  color: var(--ink);
  font-size: 13.5px;
  line-height: 22px;
}

/* the fire's light on the sheet itself, in that corner */
.lit {
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background: radial-gradient(70% 46% at 0% 100%, color-mix(in oklab, var(--ember) 22%, transparent), transparent 70%);
  opacity: 0;
  pointer-events: none;
}

/* its edge, lit from the corner where the signal comes in: by the fire, and then once by the green */
.panel::before,
.panel::after {
  position: absolute;
  inset: -1px;
  padding: 1px;
  border-radius: inherit;
  background: radial-gradient(130% 90% at 0% 100%, #fff, var(--fire) 12%, var(--ember) 34%, transparent 68%);
  content: '';
  mask:
    linear-gradient(#000 0 0) content-box exclude,
    linear-gradient(#000 0 0);
  opacity: 0;
  pointer-events: none;
}

.panel::after {
  background: radial-gradient(130% 90% at 0% 100%, #fff, var(--well) 16%, transparent 64%);
}

header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 12px 12px 22px;
  border-bottom: 1px solid var(--night-line);
  font-weight: 500;
}

button {
  display: grid;
  width: 30px;
  height: 30px;
  border-radius: 6px;
  color: var(--ink-2);
  place-items: center;
}

button:hover {
  color: var(--ink);
}

button svg {
  width: 18px;
  height: 18px;
}

ol {
  margin: 0;
  padding: clamp(6px, 1.4svh, 14px) 22px;
  list-style: none;
}

li {
  display: grid;
  gap: 0 16px;
  grid-template-columns: 60px minmax(0, 1fr);
  padding: clamp(3px, 0.75svh, 7px) 0;
}

time {
  color: var(--ink-2);
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.count {
  position: relative;
  display: inline-block;
}

.count i {
  font-style: normal;
}

li div {
  display: flex;
  flex-wrap: wrap;
  gap: 0 12px;
}

.kind {
  font-weight: 500;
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

.facts,
p {
  color: var(--ink-2);
}

p {
  flex-basis: 100%;
}

/* the seconds since what led to this row */
.after {
  margin-left: auto;
  color: var(--ink-2);
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.count {
  position: relative;
  display: inline-block;
}

.count i {
  font-style: normal;
}

code {
  margin-right: 12px;
  color: var(--ink);
  font-family: var(--mono);
  font-size: 12.5px;
}

.exit {
  display: inline-block;
  font-family: var(--mono);
  font-size: 12.5px;
}

.exit.bad,
.state.down {
  color: var(--ember);
}

.state {
  display: inline-flex;
  align-items: center;
  gap: 7px;
}

.state i {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--well);
  box-shadow: 0 0 9px color-mix(in oklab, var(--well) 70%, transparent);
}

.state.down i {
  background: var(--ember);
  box-shadow: 0 0 9px color-mix(in oklab, var(--ember) 80%, transparent);
}

.play {
  position: relative;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 15px 22px;
  border-top: 1px solid var(--night-line);
  color: var(--ink);
  font-size: 16px;
  font-weight: 500;
}

.play svg {
  width: 13px;
  height: 13px;
}

.play svg {
  transition: transform var(--quick) var(--ease);
}

/* under the pointer the row is a shade lighter, and the triangle leans towards the film */
.play::before {
  position: absolute;
  inset: 0;
  background: var(--night-ink);
  content: '';
  opacity: 0;
  transition: opacity var(--quick) var(--ease);
}

.play:hover::before {
  opacity: 0.07;
}

.play:hover svg {
  transform: translateX(3px);
}

button svg {
  transition: transform var(--quick) var(--ease);
}

button:active svg {
  transform: rotate(-30deg);
}

@property --n {
  inherits: false;
  initial-value: 0;
  syntax: '<integer>';
}

@media (prefers-reduced-motion: no-preference) {
  /* the sheet stands up as the page opens, once */
  .stand:not(.turned) .hold {
    animation: stand var(--settle) var(--ease) 0.15s backwards;
  }

  li,
  .play {
    animation: come var(--arrive) var(--ease) var(--at) backwards;
  }

  /* a row's seconds are counted as it comes: the number itself keeps their room */
  .count i {
    visibility: hidden;
  }

  .count::after {
    position: absolute;
    top: 0;
    right: 0;
    animation: count 700ms ease-out var(--at) both;
    content: counter(n);
    counter-reset: n var(--n);
  }

  .light.alarm,
  .lit,
  .panel::before {
    animation:
      show 600ms ease-out var(--down) both,
      go 700ms ease-out var(--up) forwards;
  }

  .light.relief,
  .panel::after {
    animation: relief 2800ms ease-out var(--up) both;
  }

  /* asked for again, the arrow goes round once */
  button.turned svg {
    animation: turn 500ms var(--ease);
  }
}

@keyframes come {
  from {
    filter: blur(5px);
    opacity: 0;
    transform: translateY(8px);
  }
}

@keyframes stand {
  from {
    opacity: 0;
    transform: translateY(24px);
  }
}

@keyframes count {
  from {
    --n: 0;
  }

  to {
    --n: var(--to);
  }
}

@keyframes show {
  from {
    opacity: 0;
  }

  to {
    opacity: 1;
  }
}

@keyframes go {
  from {
    opacity: 1;
  }

  to {
    opacity: 0;
  }
}

@keyframes relief {
  from {
    opacity: 0;
  }

  18% {
    opacity: 1;
  }

  to {
    opacity: 0;
  }
}

@keyframes turn {
  from {
    transform: rotate(360deg);
  }
}

@media (max-width: 999px) {
  .panel {
    border-bottom: 1px solid transparent;
    border-radius: 14px;
  }

  .light {
    inset: -16% -10% -12%;
  }

  /* here the towers are above the sheet, and the light comes in at its upper corner */
  .lit {
    background: radial-gradient(70% 40% at 0% 0%, color-mix(in oklab, var(--ember) 22%, transparent), transparent 70%);
  }

  .panel::before {
    background: radial-gradient(130% 70% at 0% 0%, #fff, var(--fire) 12%, var(--ember) 34%, transparent 68%);
  }

  .panel::after {
    background: radial-gradient(130% 70% at 0% 0%, #fff, var(--well) 16%, transparent 64%);
  }

  .light.alarm {
    background: radial-gradient(ellipse 50% 50% at 40% 30%, color-mix(in oklab, var(--ember) 34%, transparent), transparent 70%);
  }
}

@media (max-width: 640px) {
  header,
  ol,
  .play {
    padding-inline: 16px;
  }

  header {
    padding-right: 8px;
  }

  li {
    gap: 0 12px;
  }

  .less {
    display: none;
  }
}
</style>
