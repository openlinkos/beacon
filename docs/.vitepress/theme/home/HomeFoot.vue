<script setup lang="ts">
import { repository } from './install';
import { useDocs, useWords } from './words';

const t = useWords();
const docs = useDocs();
const year = new Date().getFullYear();
</script>

<template>
  <footer class="foot">
    <span>© {{ year }} OpenLinkOS</span>
    <nav :aria-label="t.docs">
      <a :href="docs">{{ t.docs }}</a>
      <a :href="`${t.home}changelog`">{{ t.changelog }}</a>
      <a :href="repository">GitHub</a>
      <a :href="`${repository}/blob/main/LICENSE`">{{ t.licence }}</a>
      <a :href="t.privacy.link">{{ t.privacy.text }}</a>
    </nav>
  </footer>
</template>

<style scoped>
.foot {
  position: relative;
  z-index: 2;
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 12px 32px;
  padding: 28px calc((100vw - var(--page)) / 2) 40px;
  background: var(--ground);
  color: var(--ink-2);
  font-size: 14px;
}

nav {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 24px;
}

a:hover {
  color: var(--ink);
}

/* a finger needs more room than the words take: the area that answers a touch is larger than what is drawn */
@media (pointer: coarse) {
  a {
    position: relative;
  }

  a::after {
    position: absolute;
    content: '';
    inset: -12px -6px;
  }
}
</style>
