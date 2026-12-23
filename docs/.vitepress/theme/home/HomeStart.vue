<script setup lang="ts">
// The commands that install Beacon.
import HomeCommand from './HomeCommand.vue';
import { install } from './install';
</script>

<template>
  <div class="start">
    <HomeCommand :text="install" />
  </div>
</template>
