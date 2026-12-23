<script setup lang="ts">
// The home page: a bar, what the Markdown says (docs/index.md, docs/zh/index.md) and a foot. It has none of the
// documentation's menus: the first link of the bar leads there.
import { Content } from 'vitepress';
import HomeBar from './HomeBar.vue';
import HomeFoot from './HomeFoot.vue';
import { useWords } from './words';
import './home.css';

const t = useWords();
</script>

<template>
  <div class="home">
    <a class="home-skip" href="#content">{{ t.skip }}</a>
    <HomeBar />
    <main id="content" tabindex="-1">
      <Content />
    </main>
    <HomeFoot />
  </div>
</template>

<style scoped>
.home {
  position: relative;
  isolation: isolate;
}

main {
  outline: none;
}

.home-skip {
  position: absolute;
  z-index: 9;
  top: 8px;
  left: 8px;
  padding: 8px 14px;
  border-radius: 8px;
  background: var(--night-ink);
  color: var(--night);
  font-size: 15px;
}

.home-skip:not(:focus) {
  clip-path: inset(50%);
}
</style>
