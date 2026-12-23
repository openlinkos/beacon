<script setup lang="ts">
// A function's heading and its pages: gone while the filter finds nothing in it.
import { computed } from 'vue';
import { data } from './api.data';
import { found } from './page.ts';

const props = defineProps<{ of: string }>();
const shown = computed(() => !found.value || props.of.split(' ').some((name) => data.routes[name].some((r) => found.value!.has(r.id))));
</script>

<template>
  <div v-show="shown"><slot /></div>
</template>
