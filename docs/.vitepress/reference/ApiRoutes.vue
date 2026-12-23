<script setup lang="ts">
// The routes of one page of the console, under the page's heading.
import { computed } from 'vue';
import { data } from './api.data';
import ApiDetail from './ApiDetail.vue';
import { found, loadDetails, useWords } from './page.ts';
import RefRow from './RefRow.vue';

const props = defineProps<{ name: string }>();
const { t } = useWords();
const all = data.routes[props.name];
if (!all) throw new Error(`no routes are filed under ${props.name}`);
const shown = computed(() => (found.value ? all.filter((r) => found.value!.has(r.id)) : all));
/** The path, cut before each slash, where it may break, and around its parameters. */
const parts = (path: string) => path.split(/(?=\/)|(\{[^}]*\})/).filter(Boolean);
</script>

<template>
  <div v-show="shown.length" class="rf-list">
    <slot />
    <RefRow v-for="r in shown" :id="r.id" :key="r.id" :name="`${r.method} ${r.path}`" @open="loadDetails">
      <template #line>
        <span class="rf-method" :data-method="r.method">{{ r.method }}</span>
        <code class="rf-path"><template v-for="(p, i) in parts(r.path)" :key="i"><wbr v-if="i && p[0] === '/'"><i v-if="p[0] === '{'">{{ p }}</i><template v-else>{{ p }}</template></template></code>
        <span class="rf-what" lang="en">{{ r.summary }}<em v-if="r.deprecated"> {{ t('(deprecated)', '（已弃用）') }}</em></span>
      </template>
      <ApiDetail :route="r" />
    </RefRow>
  </div>
</template>
