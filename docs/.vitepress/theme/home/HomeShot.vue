<script setup lang="ts">
// A picture of the console, in the page's language and theme, with a line around it; phones get one taken as narrow as
// they are. Only the one on screen is loaded. inset leaves the console's own ground around what was cut from it; own
// keeps it at the size it has in the console, where it would be drawn larger than that; over lays it on the corner of
// the picture before it.
import { useData } from 'vitepress';
import { computed } from 'vue';
import { data as sizes } from './shots.data';

const props = defineProps<{ name: string; alt: string; inset?: boolean; own?: boolean; over?: boolean; night?: boolean }>();
const { lang } = useData();
const taken = computed(() => {
  const l = lang.value.startsWith('zh') ? 'zh' : 'en';
  return (props.night ? ['dark'] : ['light', 'dark']).map((theme) => {
    const file = (phone: string) => {
      const name = `${props.name}${phone}-${l}-${theme}`;
      if (!sizes[name]) throw new Error(`docs/public/media/console has no ${name}.webp: run docs/shots.mjs ${props.name}`);
      return { src: `/media/console/${name}.webp`, ...sizes[name] };
    };
    return { theme, whole: file(''), phone: file('-phone') };
  });
});
</script>

<template>
  <figure class="shot" :class="{ inset, own: own || over, over, night }" :style="{ '--wide': `${taken[0].whole.width / 2}px` }">
    <picture v-for="p in taken" :key="p.theme" :class="p.theme">
      <source media="(max-width: 640px)" :srcset="p.phone.src" :width="p.phone.width" :height="p.phone.height" />
      <img :src="p.whole.src" :width="p.whole.width" :height="p.whole.height" :alt="alt" loading="lazy" decoding="async" />
    </picture>
  </figure>
</template>

<style scoped>
/* A sheet lifted off the ground: a line that is lighter above, and its shadow under it */
.shot {
  margin: 0;
  overflow: hidden;
  border: 1px solid transparent;
  border-radius: 14px;
  background:
    linear-gradient(var(--sheet), var(--sheet)) padding-box,
    var(--edge) border-box;
  box-shadow: var(--shade);
}

.shot.night {
  background:
    linear-gradient(oklch(0.178 0.005 264), oklch(0.178 0.005 264)) padding-box,
    var(--edge) border-box;
}

.shot.inset {
  --pad: clamp(14px, 2vw, 24px);
  padding: var(--pad);
}

@media (min-width: 641px) {
  .shot.own {
    width: fit-content;
    max-width: 100%;
  }

  .shot.own img {
    width: var(--wide);
  }
}

@media (min-width: 900px) {
  .shot.over {
    position: relative;
    margin: -174px 40px 0 auto;
    box-shadow:
      0 0 0 1px color-mix(in oklab, var(--ink) 16%, transparent),
      var(--shade);
  }
}

img {
  display: block;
  width: 100%;
  height: auto;
}

.dark .shot .light,
html:not(.dark) .shot:not(.night) .dark {
  display: none;
}
</style>
