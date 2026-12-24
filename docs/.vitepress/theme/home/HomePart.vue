<script setup lang="ts">
// A section after the first screen: its words, what stands beside them (#side) and what lies under both (#wide).
// ground says whether it is night or morning there; join lets it follow the section above without a gap; last leaves
// the end of it to what is on its edge (#edge). Its words, what is beside them and each thing under them come in as
// they are seen (entrance.ts).
import { ref } from 'vue';
import { useEntrance } from './entrance';

defineProps<{ ground: 'night' | 'morning'; join?: boolean; last?: boolean }>();
const part = ref<HTMLElement>();
useEntrance(() => part.value?.querySelectorAll(':scope > .in > .words, :scope > .in > .side, :scope > .in > .wide > *, :scope > .home-name') ?? []);
</script>

<template>
  <section ref="part" class="part" :class="{ 'on-night': ground === 'night', join, last }">
    <div class="in" :class="{ beside: $slots.side }">
      <div class="words"><slot /></div>
      <div v-if="$slots.side" class="side"><slot name="side" /></div>
      <div v-if="$slots.wide" class="wide"><slot name="wide" /></div>
    </div>
    <slot name="edge" />
  </section>
</template>

<style scoped>
/* A ground of its own, with a hard edge where night and morning meet. */
.part {
  position: relative;
  z-index: 2;
  padding: clamp(88px, 12vw, 168px) 0;
  background: var(--ground);
  overflow-x: clip; /* the light a thing stands in ends at the page's edge */
}

.part.join {
  padding-top: 0;
}

/* Where the night ends: the fire's light lies along the edge of the morning, and a little of it reaches back */
.part.on-night + .part:not(.on-night)::before,
.part.on-night + .part:not(.on-night)::after {
  position: absolute;
  right: 0;
  left: 0;
  margin: 0 auto;
  content: '';
  pointer-events: none;
}

.part.on-night + .part:not(.on-night)::before {
  top: -1px;
  width: var(--page);
  height: 1px;
  background: linear-gradient(90deg, transparent, color-mix(in oklab, var(--fire) 80%, transparent) 30%, var(--fire) 50%, color-mix(in oklab, var(--fire) 80%, transparent) 70%, transparent);
}

.part.on-night + .part:not(.on-night)::after {
  top: -120px;
  height: 120px;
  background: radial-gradient(ellipse 40% 100% at 50% 100%, color-mix(in oklab, var(--fire) 17%, transparent), transparent 72%);
}

.part.last {
  padding-bottom: 0;
}

.in {
  display: grid;
  width: var(--page);
  margin: 0 auto;
  gap: clamp(40px, 5vw, 64px) clamp(40px, 6vw, 88px);
}

.words {
  max-width: 720px;
}

.part.last > :deep(p) {
  width: var(--page);
}

.words :deep(h2 + p) {
  max-width: 36em;
  margin-top: 20px;
}

.words :deep(p + p) {
  margin-top: 14px;
}

.words :deep(p + .command),
.words :deep(p + .start),
.words :deep(h2 + .start) {
  margin-top: 28px;
}

/* The page ends where it began: the command is a terminal of the night, standing in the morning */
.part.last .words :deep(.command) {
  --sheet: var(--night-sheet);
  --ink: var(--night-ink);
  --ink-2: var(--night-ink-2);
  --edge: linear-gradient(180deg, rgb(255 255 255 / 0.22), rgb(255 255 255 / 0.06) 40%);

  display: flex;
  justify-content: space-between;
  border-radius: 12px;
  background:
    linear-gradient(180deg, #1a1c20, var(--night) 70%) padding-box,
    var(--edge) border-box;
  box-shadow: var(--shade);
}

.part.last .words :deep(.command code) {
  padding: 16px 0 16px 20px;
}

/* the way to the documentation: the last thing a section says, on a line of its own */
.words :deep(p > a:last-child) {
  display: table;
  margin-top: 16px;
  font-size: 16px;
}

.side,
.wide {
  display: grid;
  min-width: 0;
  align-content: start;
  gap: 24px;
  grid-template-columns: minmax(0, 1fr);
}

@media (max-width: 640px) {
  .part {
    padding: 72px 0;
  }

  .in {
    gap: 28px;
  }

  .words :deep(h2 + p) {
    margin-top: 14px;
  }

  .words :deep(p > a:last-child) {
    margin-top: 10px;
  }

  .side,
  .wide {
    gap: 16px;
  }
}

@media (min-width: 900px) {
  .beside {
    grid-template-columns: minmax(0, 5fr) minmax(0, 7fr);
  }

  .beside .wide {
    grid-column: 1 / -1;
  }

  .last .beside {
    grid-template-columns: minmax(0, 6fr) minmax(0, 5fr);
  }
}
</style>
