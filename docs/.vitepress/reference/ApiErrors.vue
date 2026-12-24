<script setup lang="ts">
import { data } from './api.data';
import { useWords } from './page.ts';

const { zh, t } = useWords();
</script>

<template>
  <div class="rf-table">
    <table>
      <thead><tr><th>{{ t('Code', '错误码') }}</th><th>HTTP</th><th>{{ t('Meaning', '含义') }}</th></tr></thead>
      <tbody>
        <tr v-for="e in data.errors" :key="e.code">
          <td><code>{{ e.code }}</code></td><td>{{ e.status }}</td><td>{{ zh ? e.words.zh : e.words.en }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
