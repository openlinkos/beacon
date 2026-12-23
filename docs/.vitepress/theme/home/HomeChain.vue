<script setup lang="ts">
// The towers: five probe locations on the horizon, and the ticks of the heartbeat between them, along which the
// signal goes from tower to tower and on to the sheet, a step at a time. Which saw the failure first, and which three
// were enough to call it one, is as it was in the event of the film (recording.data.ts). calm draws them as they stand when nothing is
// wrong, from edge to edge of the page: its end.
import { data as recording } from './recording.data';
import { useWords } from './words';

defineProps<{ calm?: boolean }>();
const t = useWords();
const ticks = 75;
const step = 3; // ticks that light together
const { monitor } = recording.facts;
const first = monitor.find((e) => e.state !== 'up')!;
const down = monitor.find((e) => e.state === 'down')!;
const up = monitor.findLast((e) => e.state === 'up')!;
const order = [...new Set([...(first.locations ?? []), ...(down.locations ?? []), ...Object.keys(t.value.towers)])];
const starts = [1.5, 2.5, 2.75, 3.1, 3.3]; // the second each sees the failure, in that order
const seen = (location: string): [number, number] => {
  const i = order.indexOf(location);
  return [starts[i], 8 + 0.15 * i];
};
// the minute of a time of day, or the one before it
const minute = (time: string, before = 0) => {
  const [h, m] = time.split(':').map(Number);
  const all = (h * 60 + m - before + 1440) % 1440;
  return [Math.floor(all / 60), all % 60].map((n) => String(n).padStart(2, '0')).join(':');
};
const [well, again] = [minute(first.at, 1), minute(up.at)];
const spell = (from: number, to: number) => ({ '--at': `${from}s`, '--for': `${(to - from).toFixed(2)}s` });
// the words beside the last tower: the first three come and go, the fourth stays
const captions = [spell(0, 1.5), spell(1.5, 2.5), spell(2.5, 8.9)];
</script>

<template>
  <div v-if="calm" class="chain calm" aria-hidden="true">
    <div class="ticks"><i v-for="n in 144" :key="n" /></div>
    <div v-for="n in 5" :key="n" class="tower" :style="{ '--n': n - 1 }"><b /></div>
  </div>
  <div v-else class="chain" role="img" :aria-label="t.chain(again)">
    <div class="ticks">
      <i v-for="n in ticks" :key="n" :style="{ '--at': `${(2.5 + Math.floor((n - 1) / step) * 0.04).toFixed(2)}s` }" />
    </div>
    <div v-for="(tower, location, i) in t.towers" :key="location" class="tower" :style="{ '--n': i, ...spell(...seen(location)) }">
      <b class="burns" />
      <span class="name">{{ tower }}</span>
      <span class="why">{{ t.failed }}</span>
    </div>
    <p class="caption">
      <span v-for="(c, i) in captions" :key="i" class="passing" :style="c">{{ t.captions(well)[i] }}</span>
      <span class="last">{{ t.captions(again)[0] }}</span>
    </p>
  </div>
</template>

<style scoped>
.chain {
  --first: 0%;
  --pace: 16.6%;
  height: 72px;
  font-family: var(--mono);
  font-size: 12px;
  line-height: 18px;
}

.ticks {
  position: absolute;
  right: 8px;
  bottom: 0;
  left: 0;
  display: flex;
  justify-content: space-between;
}

.ticks i {
  width: 2px;
  height: 9px;
  background: var(--night-tick);
}

.tower {
  position: absolute;
  bottom: 0;
  left: calc(var(--first) + var(--n) * var(--pace));
  width: 8px;
  height: 30px;
  background: var(--night-ink);
}

.tower b {
  position: absolute;
  top: -17px;
  left: -1px;
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: var(--well);
}

.name,
.why {
  position: absolute;
  top: calc(100% + 12px);
  left: 0;
  color: var(--night-ink-2);
  white-space: nowrap;
}

.why {
  top: calc(100% + 31px);
  color: var(--ember);
  visibility: hidden;
}

.caption {
  position: absolute;
  bottom: 27px;
  left: calc(4 * var(--pace) + 11%);
  color: var(--ink);
  font-size: 13px;
  white-space: nowrap;
}

.passing {
  position: absolute;
  bottom: 0;
  left: 0;
  visibility: hidden;
}

/* the morning's towers */
.calm {
  --first: calc((100vw - var(--page)) / 2);
  --pace: calc((var(--page) - 8px) / 4);
  position: relative;
  overflow: hidden;
  border-bottom: 1px solid var(--line);
}

.calm .ticks {
  right: 0;
}

.calm .ticks i {
  background: color-mix(in oklab, var(--ink) 40%, var(--ground));
}

.calm .tower {
  background: var(--ink);
}

@media (prefers-reduced-motion: no-preference) {
  .chain:not(.calm) .ticks i {
    animation: burn 6.4s var(--at) steps(1);
  }

  .burns {
    animation: burn var(--for) var(--at) steps(1);
  }

  .why,
  .passing {
    animation: stay var(--for) var(--at) steps(1);
  }

  .last {
    animation: come 1ms 8.9s backwards steps(1);
  }
}

@keyframes burn {
  0%,
  100% {
    background: var(--ember);
  }
}

@keyframes stay {
  0%,
  100% {
    visibility: visible;
  }
}

@keyframes come {
  from {
    visibility: hidden;
  }
}

@media (min-width: 1000px) and (max-width: 1240px) {
  .chain:not(.calm) {
    --pace: 15.6%;
  }

  .caption {
    left: calc(4 * var(--pace) + 9%);
  }
}

@media (max-width: 999px) {
  .chain:not(.calm) {
    --pace: 20.5%;
  }

  .chain:not(.calm) .ticks {
    right: 0;
  }

  .caption {
    bottom: 66px;
    left: 0;
  }
}

@media (max-width: 640px) {
  .chain {
    font-size: 11px;
  }

  .ticks i:nth-child(even) {
    display: none;
  }
}
</style>
