<script setup lang="ts">
// The towers: five probe locations on the horizon, and the ticks of the heartbeat between them. One after another
// they see the failure; when the third does, it is one, and the signal goes along the horizon to the sheet, which
// then begins to write. They come back one after another too, before the sheet says the service is up. Which saw it
// first, and which three were enough, is as it was in the event of the film (recording.data.ts); when, on the page,
// is in story.ts. calm draws them as they stand when nothing is wrong, from edge to edge of the page: its end.
import { data as recording } from './recording.data';
import { story } from './story';
import { useWords } from './words';

defineProps<{ calm?: boolean }>();
const t = useWords();
const ticks = 75;
const { monitor } = recording.facts;
const first = monitor.find((e) => e.state !== 'up')!;
const { at, fails, signal, pace, down, up } = story;
const order = [...new Set([...(first.locations ?? []), ...(down.locations ?? []), ...Object.keys(t.value.towers)])];
// the minute of a time of day, or the one before it
const minute = (time: string, before = 0) => {
  const [h, m] = time.split(':').map(Number);
  const all = (h * 60 + m - before + 1440) % 1440;
  return [Math.floor(all / 60), all % 60].map((n) => String(n).padStart(2, '0')).join(':');
};
const [well, again] = [minute(first.at, 1), minute(up.at)];
const spell = (from: number, to: number) => ({ '--at': `${from.toFixed(2)}s`, '--until': `${to.toFixed(2)}s` });
const seen = (location: string) => spell(fails[order.indexOf(location)], at.recover + pace * Object.keys(t.value.towers).indexOf(location));
// the words beside the last tower: the first three come and go, the fourth stays
const captions = [spell(0, fails[0]), spell(fails[0], at.verdict), spell(at.verdict, at.up)];
</script>

<template>
  <div v-if="calm" class="chain calm" aria-hidden="true">
    <div class="ticks"><i v-for="n in 144" :key="n" /></div>
    <div v-for="n in 5" :key="n" class="tower" :style="{ '--n': n - 1 }"><b /></div>
  </div>
  <div v-else class="chain" role="img" :aria-label="t.chain(again)">
    <div class="ticks"><i v-for="n in ticks" :key="n" /></div>
    <div class="signal" :style="{ ...spell(at.verdict, at.up), '--for': `${signal}s` }">
      <div>
        <div class="lit"><i v-for="n in ticks" :key="n" /></div>
      </div>
    </div>
    <div v-for="(tower, location, i) in t.towers" :key="location" class="tower" :style="{ '--n': i, ...seen(location) }">
      <b /><b class="burns" />
      <span class="name">{{ tower }}</span>
      <span class="why">{{ t.failed }}</span>
    </div>
    <p class="caption" :style="{ '--last': `${at.up.toFixed(2)}s` }">
      <span v-for="(c, i) in captions" :key="i" class="passing" :class="{ first: !i }" :style="c">{{ t.captions(well)[i] }}</span>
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

.ticks,
.signal {
  position: absolute;
  right: 8px;
  bottom: 0;
  left: 0;
}

.ticks,
.lit {
  display: flex;
  justify-content: space-between;
}

.ticks i,
.lit i {
  width: 2px;
  height: 9px;
  background: var(--night-tick);
}

/* the same ticks, burning: uncovered from the left as the signal goes. The window comes in from the left and what
   is seen through it moves as far the other way, so the ticks stand still */
.signal {
  overflow: hidden;
  opacity: 0;
}

.signal > div {
  overflow: hidden;
  transform: translateX(-100%);
}

.lit {
  transform: translateX(100%);
}

.lit i {
  background: var(--ember);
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

/* the fire over it, while the location sees the failure */
.tower .burns {
  background: var(--ember);
  opacity: 0;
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
  opacity: 0;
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
  opacity: 0;
}

.last {
  display: inline-block;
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

/* Each thing comes at --at and goes at --until: the going is a second animation, which takes over from the first. */
@media (prefers-reduced-motion: no-preference) {
  .burns {
    animation:
      light 240ms var(--ease) var(--at) both,
      out 240ms ease-in var(--until) forwards;
  }

  .why,
  .passing {
    animation:
      come 320ms var(--ease) var(--at) both,
      go var(--quick) ease-out var(--until) forwards;
  }

  .passing.first {
    animation: go var(--quick) ease-out var(--until) both;
  }

  .last {
    animation: come 320ms var(--ease) var(--last) backwards;
  }

  .signal {
    animation:
      show 1ms var(--at) both,
      go 400ms ease-out var(--until) forwards;
  }

  .signal > div,
  .lit {
    animation: cross var(--for) linear var(--at) forwards;
  }
}

@keyframes light {
  from {
    opacity: 0;
    transform: scale(0.4);
  }

  to {
    opacity: 1;
    transform: none;
  }
}

@keyframes out {
  to {
    opacity: 0;
    transform: scale(0.4);
  }
}

@keyframes come {
  from {
    opacity: 0;
    transform: translateY(4px);
  }

  to {
    opacity: 1;
    transform: none;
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

@keyframes cross {
  to {
    transform: none;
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

  .chain:not(.calm) :is(.ticks, .signal) {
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

  :is(.ticks, .lit) i:nth-child(even) {
    display: none;
  }
}
</style>
