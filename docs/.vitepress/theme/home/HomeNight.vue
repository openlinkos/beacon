<script setup lang="ts">
// The first screen: one outage at night, seen from the towers and written down on the sheet.
//
// The whole movement is CSS, on one clock that starts when the page does: every part has the second it comes at
// (--at) and, where it goes again, how long it stays (--for). At rest, which is also what a reader without
// JavaScript or with reduced motion sees, everything is as it is at the end. JavaScript only starts it again.
import { onBeforeUnmount, onMounted, ref } from 'vue';
import HomeChain from './HomeChain.vue';
import HomeSheet from './HomeSheet.vue';

const seconds = 11;
const run = ref(0);
const over = ref(false); // the run on screen has ended
let timer: ReturnType<typeof setTimeout> | undefined;

const wait = (): void => {
  clearTimeout(timer);
  over.value = false;
  timer = setTimeout(() => {
    over.value = true;
  }, seconds * 1000);
};
const again = (): void => {
  run.value += 1;
  wait();
};
const enter = (event: PointerEvent): void => {
  if (over.value && event.pointerType === 'mouse' && !matchMedia('(prefers-reduced-motion: reduce)').matches) again();
};
onMounted(wait);
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <section class="night on-night">
    <div class="in">
      <div class="words"><slot /></div>
      <HomeChain :key="`c${run}`" class="chain" @pointerenter="enter" />
      <HomeSheet :key="`s${run}`" class="sheet" @again="again" />
    </div>
  </section>
</template>

<style scoped>
.night {
  --horizon: 96px;
  --record: 460px;
  position: relative;
  z-index: 0;
  overflow: clip;
}

/* the horizon, from edge to edge */
.night::after {
  position: absolute;
  right: 0;
  bottom: var(--horizon);
  left: 0;
  height: 1px;
  background: var(--night-line);
  content: '';
}

.in {
  position: relative;
  width: var(--page);
  height: 100%;
  margin: 0 auto;
}

.words {
  display: flex;
  max-width: calc(100% - var(--record) - 56px);
  flex-direction: column;
  align-items: flex-start;
}

.words :deep(.home-kind) {
  color: var(--ink-2);
  font-size: 16px;
  text-wrap: balance;
}

.words :deep(h1) {
  margin-top: 20px;
  color: var(--night-ink-2);
  font-size: min(5vw, 10svh, 72px);
  line-height: 1.08;
  white-space: nowrap;
}

.home:lang(zh) .words :deep(h1) {
  font-size: min(6.9vw, 12svh, 100px);
  line-height: 1.14;
}

/* the night is dim, the morning is not */
.words :deep(h1 strong) {
  color: var(--ink);
  font-weight: inherit;
}

.words :deep(h1 + p) {
  max-width: 31em;
  margin-top: 24px;
}

.words :deep(.home-actions) {
  margin-top: 32px;
}

.words :deep(.start) {
  margin-top: 20px;
}

/* wide enough for the towers and the sheet side by side: one screen, over which the morning comes */
@media (min-width: 1000px) {
  .night {
    position: sticky;
    top: min(0px, 100svh - 680px);
    height: clamp(680px, 100svh, 980px);
  }

  /* a link reached with the keyboard is not left under the morning */
  .night:has(:focus-visible) {
    position: relative;
    top: 0;
  }

  .words {
    padding-top: clamp(104px, 19svh, 190px);
  }

  .chain {
    position: absolute;
    right: var(--record);
    bottom: var(--horizon);
    left: 0;
  }

  .sheet {
    position: absolute;
    right: 0;
    bottom: var(--horizon);
    width: var(--record);
  }
}

@media (min-width: 1000px) and (max-width: 1240px) {
  .night {
    --record: 400px;
  }
}

@media (max-width: 999px) {
  .night::after {
    content: none;
  }

  .words {
    max-width: none;
    padding-top: 112px;
  }

  .words :deep(h1),
  .home:lang(zh) .words :deep(h1) {
    font-size: clamp(38px, 10.4vw, 80px);
  }

  .home:lang(zh) .words :deep(h1) {
    font-size: clamp(50px, 15vw, 100px);
  }

  .chain {
    position: relative;
    margin-top: 72px;
  }

  .sheet {
    margin: 72px 0 80px;
  }
}

/* a phone: the console's page is to be seen on its second screen */
@media (max-width: 640px) {
  .words {
    padding-top: 96px;
  }

  .words :deep(h1) {
    margin-top: 14px;
  }

  .words :deep(h1 + p) {
    margin-top: 16px;
  }

  .words :deep(.home-actions) {
    margin-top: 24px;
  }

  .words :deep(.start) {
    margin-top: 16px;
  }

  .words :deep(.start button) {
    display: none;
  }

  .words :deep(.start code) {
    padding-right: 16px;
  }

  .chain {
    margin-top: 40px;
  }

  .sheet {
    margin: 64px 0 56px;
  }
}
</style>
