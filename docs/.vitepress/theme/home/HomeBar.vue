<script setup lang="ts">
import { useData, withBase } from 'vitepress';
import HomeMark from './HomeMark.vue';
import { repository } from './install';
import { useDocs, useWords } from './words';

const { isDark } = useData();
const t = useWords();
const docs = useDocs();
</script>

<template>
  <header class="bar on-night">
    <a class="name" :href="withBase(t.home)"><HomeMark /><span>Beacon</span></a>
    <nav aria-label="Beacon">
      <a :href="docs">{{ t.docs }}</a>
      <a class="wide" :href="`${t.home}changelog`">{{ t.changelog }}</a>
      <a :href="repository">GitHub</a>
      <a :href="t.language.link" :lang="t.language.lang" :hreflang="t.language.lang">{{ t.language.text }}</a>
      <ClientOnly>
        <button type="button" role="switch" :aria-checked="isDark" :aria-label="t.dark" :title="t.dark" @click="isDark = !isDark">
          <!-- half a disc: the dark half is the one that is on -->
          <svg viewBox="0 0 20 20" aria-hidden="true">
            <circle cx="10" cy="10" r="7" fill="none" stroke="currentColor" stroke-width="1.5" />
            <path :d="isDark ? 'M10 3a7 7 0 0 0 0 14z' : 'M10 3a7 7 0 0 1 0 14z'" fill="currentColor" />
          </svg>
        </button>
        <template #fallback><span class="hold" /></template>
      </ClientOnly>
    </nav>
  </header>
</template>

<style scoped>
/* It lies on the first screen and stays with it when the morning comes over both. */
.bar {
  position: sticky;
  z-index: 1;
  top: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 64px;
  margin-bottom: -64px;
  padding: 0 calc((100vw - var(--page)) / 2);
  font-size: 15px;
}

/* reached with the keyboard from further down, it is not left under the morning */
.bar:has(:focus-visible) {
  z-index: 3;
}

.name {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  color: var(--ink);
  font-size: 17px;
  font-weight: 500;
  letter-spacing: -0.01em;
}

.name svg {
  width: 26px;
  height: 26px;
}

nav {
  display: flex;
  align-items: center;
  gap: clamp(16px, 2.4vw, 30px);
}

nav a {
  color: var(--ink-2);
}

nav a:hover {
  color: var(--ink);
}

button,
.hold {
  display: grid;
  width: 32px;
  height: 32px;
  margin-right: -6px;
  place-items: center;
  color: var(--ink-2);
}

button:hover {
  color: var(--ink);
}

button svg {
  width: 20px;
  height: 20px;
}

@media (max-width: 640px) {
  .bar {
    height: 56px;
    margin-bottom: -56px;
    font-size: 14px;
  }

  .wide {
    display: none;
  }
}

/* a finger needs more room than the words take: the area that answers a touch is larger than what is drawn */
@media (pointer: coarse) {
  nav a {
    position: relative;
  }

  nav a::after {
    position: absolute;
    content: '';
    inset: -12px -6px;
  }
}
</style>
