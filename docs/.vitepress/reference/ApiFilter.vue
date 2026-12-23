<script setup lang="ts">
import { onUnmounted } from 'vue';
import { found, loadDetails, query, total, useWords } from './page.ts';
import openapi from '../../../internal/api/openapi.yaml?url';
import './ref.css';

const { t } = useWords();
onUnmounted(() => {
  query.value = '';
});
</script>

<template>
  <div class="rf-filter">
    <input
      v-model="query"
      type="search"
      autocomplete="off"
      spellcheck="false"
      :aria-label="t('Filter the routes', '筛选接口')"
      :placeholder="t('Path, word or field', '路径、关键词或字段')"
      @focus="loadDetails"
      @keydown.esc="query = ''"
    />
    <span role="status">{{ found ? t(`${found.size} of ${total}`, `${found.size} / ${total}`) : t(`${total} routes`, `${total} 个接口`) }}</span>
    <a :href="openapi" download="openapi.yaml">openapi.yaml</a>
  </div>
</template>
