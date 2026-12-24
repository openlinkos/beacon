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
}

.part.join {
  padding-top: 0;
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
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
