<script setup lang="ts">
import { data } from './api.data';
import { useWords } from './page.ts';

const { zh, t } = useWords();
</script>

<template>
  <div class="rf-table">
    <table>
      <thead><tr><th>{{ t('Action', '操作') }}</th><th>{{ t('In the console', '控制台显示') }}</th></tr></thead>
      <tbody>
        <tr v-for="a in data.actions" :key="a.action"><td><code>{{ a.action }}</code></td><td>{{ zh ? a.words.zh : a.words.en }}</td></tr>
      </tbody>
    </table>
  </div>
</template>
