<script setup lang="ts">
// The towers: five probe locations on the horizon, and the ticks of the heartbeat between them. One after another
// they see the failure; when the third does, it is one, and the signal goes along the horizon to the sheet, which
// then begins to write. They come back one after another too, before the sheet says the service is up. The signal is
// light: each fire has its glow, the horizon is lit while the service is down, a spark runs along it to the sheet, and
// when a location sees the service again its green opens once and is gone. Which saw it
// first, and which three were enough, is as it was in the event of the film (recording.data.ts); when, on the page,
// is in story.ts. calm draws them as they stand when nothing is wrong, from edge to edge of the page: its end.
import { onBeforeUnmount, onMounted, ref } from 'vue';
import { data as recording } from './recording.data';
import { story } from './story';
import { useWords } from './words';

const props = defineProps<{ calm?: boolean }>();
// the morning's towers are seen once: their green opens, one after another
const chain = ref<HTMLElement>();
const seen = ref(false);
let watching: IntersectionObserver | undefined;
onMounted(() => {
  if (!props.calm || !chain.value || !('IntersectionObserver' in window)) return;
  watching = new IntersectionObserver(
    (entries) => {
      if (!entries.some((e) => e.isIntersecting)) return;
      watching?.disconnect();
      seen.value = true;
    },
    { rootMargin: '0px 0px -12% 0px' },
  );
  watching.observe(chain.value);
});
onBeforeUnmount(() => watching?.disconnect());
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
const sees = (location: string) => spell(fails[order.indexOf(location)], at.recover + pace * Object.keys(t.value.towers).indexOf(location));
// the words beside the last tower: the first three come and go, the fourth stays
const captions = [spell(0, fails[0]), spell(fails[0], at.verdict), spell(at.verdict, at.up)];
</script>

<template>
  <div v-if="calm" ref="chain" class="chain calm" :class="{ seen }" aria-hidden="true">
    <div class="ticks"><i v-for="n in 144" :key="n" /></div>
    <div v-for="n in 5" :key="n" class="tower" :style="{ '--n': n - 1 }"><i class="bloom" /><b /></div>
  </div>
  <div v-else class="chain" role="img" :aria-label="t.chain(again)">
    <div class="ticks"><i v-for="n in ticks" :key="n" /></div>
    <div class="fire" :style="spell(at.verdict, at.up)" />
    <div class="signal" :style="{ ...spell(at.verdict, at.up), '--for': `${signal}s` }">
      <div>
        <div class="lit"><i v-for="n in ticks" :key="n" /></div>
      </div>
    </div>
    <div class="spark" :style="{ ...spell(at.verdict, at.down), '--for': `${signal}s` }"><i /></div>
    <div v-for="(tower, location, i) in t.towers" :key="location" class="tower" :style="{ '--n': i, ...sees(location) }">
      <i class="halo" /><i class="bloom" /><b /><b class="burns" />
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

/* the light of the fires on the horizon, while the service is down */
.fire {
  position: absolute;
  z-index: -1;
  right: -30%;
  bottom: -120px;
  left: -12%;
  height: 240px;
  background: radial-gradient(ellipse 50% 50% at 50% 50%, color-mix(in oklab, var(--ember) 36%, transparent), transparent 72%);
  opacity: 0;
  pointer-events: none;
}

/* the spark: a line of light with a bright head, which runs along the horizon and goes into the sheet */
.spark {
  position: absolute;
  right: 8px;
  bottom: -11px;
  left: 0;
  height: 21px;
  overflow: hidden;
  pointer-events: none;
}

.spark i {
  position: absolute;
  inset: 0;
  transform: translateX(-100%);
}

.spark i::before,
.spark i::after {
  position: absolute;
  right: 0;
  content: '';
}

.spark i::before {
  top: 10px;
  width: min(260px, 60%);
  height: 1px;
  background: linear-gradient(90deg, transparent, var(--ember) 55%, var(--fire) 88%, #fff);
}

.spark i::after {
  top: 0;
  width: 72px;
  height: 21px;
  background: radial-gradient(closest-side, color-mix(in oklab, var(--fire) 85%, transparent), transparent);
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
  box-shadow: 0 0 14px 1px color-mix(in oklab, var(--well) 55%, transparent);
}

/* the glow of the fire, and the green that opens when the location sees the service again */
.halo,
.bloom {
  position: absolute;
  top: -36px;
  left: -20px;
  width: 48px;
  height: 48px;
  background: radial-gradient(closest-side, color-mix(in oklab, var(--ember) 60%, transparent), transparent);
  opacity: 0;
  pointer-events: none;
}

.bloom {
  background: radial-gradient(closest-side, color-mix(in oklab, var(--well) 55%, transparent), transparent);
}

/* the fire over it, while the location sees the failure */
.tower .burns {
  background: var(--ember);
  box-shadow: none;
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

.calm .tower b {
  box-shadow: 0 0 12px color-mix(in oklab, var(--well) 60%, transparent);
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

  .halo {
    animation:
      flare 700ms var(--ease) var(--at) both,
      go 300ms ease-in var(--until) forwards;
  }

  .bloom {
    animation: bloom 1400ms ease-out var(--until) both;
  }

  .calm .bloom {
    animation: none;
  }

  .calm.seen .bloom {
    animation: bloom 1600ms ease-out calc(var(--n) * 2 * var(--beat)) both;
  }

  .fire {
    animation:
      show 900ms ease-out var(--at) both,
      go 700ms ease-out var(--until) forwards;
  }

  .signal {
    animation:
      show 1ms var(--at) both,
      go 600ms ease-out var(--until) forwards;
  }

  .signal > div,
  .lit,
  .spark i {
    animation: cross var(--for) cubic-bezier(0.5, 0, 0.3, 1) var(--at) forwards;
  }

  .spark {
    animation: go 260ms ease-out var(--until) forwards;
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

@keyframes flare {
  from {
    opacity: 0;
    transform: scale(0.3);
  }

  45% {
    opacity: 1;
  }

  to {
    opacity: 0.6;
    transform: none;
  }
}

@keyframes bloom {
  from {
    opacity: 0;
    transform: scale(0.5);
  }

  22% {
    opacity: 0.9;
  }

  to {
    opacity: 0;
    transform: scale(1.7);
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
    filter: blur(4px);
    opacity: 0;
    transform: translateY(4px);
  }

  to {
    filter: none;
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

  .chain:not(.calm) :is(.ticks, .signal, .spark) {
    right: 0;
  }

  .fire {
    right: -12%;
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
