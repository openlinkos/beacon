<script setup lang="ts">
// The sheet: the timeline of that night, as the console's page of an alert shows it (the time, what it was, who, and
// under it what was done), in the console's words. It is the event of the film (recording.data.ts), with some of its
// commands. It writes itself, a row at a time, each when the page's clock says (story.ts); where one thing led to the
// next (the verdict, the notification, the probes' agreement), the row says how many seconds lay between.
import { computed } from 'vue';
import { data as recording } from './recording.data';
import { story } from './story';
import { useWords } from './words';

defineProps<{ turned?: boolean }>();
defineEmits<{ again: [] }>();

const t = useWords();
const { facts, loop } = recording;
const { at, down, up, answers, runs, start, file } = story;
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
  <figure class="sheet" :aria-label="t.timeline">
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
          <span v-if="row.after" class="after">{{ t.after(row.after) }}</span>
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
</template>

<style scoped>
.sheet {
  margin: 0;
  border: 1px solid var(--night-line);
  border-radius: 12px 12px 0 0;
  background: var(--night-sheet);
  color: var(--ink);
  font-size: 13.5px;
  line-height: 22px;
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
}

.state.down i {
  background: var(--ember);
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

@media (prefers-reduced-motion: no-preference) {
  li,
  .play {
    animation: come var(--arrive) var(--ease) var(--at) backwards;
  }

  /* asked for again, the arrow goes round once */
  button.turned svg {
    animation: turn 500ms var(--ease);
  }
}

@keyframes come {
  from {
    opacity: 0;
    transform: translateY(8px);
  }
}

@keyframes turn {
  from {
    transform: rotate(360deg);
  }
}

@media (max-width: 999px) {
  .sheet {
    border-radius: 12px;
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
