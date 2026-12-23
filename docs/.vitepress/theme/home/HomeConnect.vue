<script setup lang="ts">
// The command that connects an agent to Beacon.
import HomeCommand from './HomeCommand.vue';
import { connect } from './install';
</script>

<template>
  <HomeCommand :text="connect" />
</template>
