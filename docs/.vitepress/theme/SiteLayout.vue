<script setup lang="ts">
// The home page has a layout of its own (home/HomeLayout.vue); every other page has the default theme's.
import { useData } from 'vitepress';
import DefaultTheme from 'vitepress/theme';
import HomeLayout from './home/HomeLayout.vue';

const { frontmatter } = useData();
</script>

<template>
  <HomeLayout v-if="frontmatter.layout === 'home'" />
  <DefaultTheme.Layout v-else />
</template>
