<script setup lang="ts">
// The tools of one area, or the prompts: a line each, and what a client is told of it on opening.
import { useRoute, withBase } from 'vitepress';
import { data } from './mcp.data';
import { useWords } from './page.ts';
import RefFields from './RefFields.vue';
import RefRow from './RefRow.vue';
import './ref.css';

const props = defineProps<{ area?: string }>();
const { zh, t } = useWords();
const tools = props.area ? data.areas[props.area] : [];
if (!tools) throw new Error(`no MCP tools are of the area ${props.area}`);
const route = useRoute();

/** The route that does the same, on the page of the REST API. */
const rest = (r: string): string => {
  const [method, path] = r.split(' ');
  const id = `${method}${path.replace('/api/v1', '').replace(/[{}]/g, '').replace(/[^a-z0-9]+/gi, '-')}`.replace(/-$/, '').toLowerCase();
  return `${withBase(route.path.replace(/mcp(\.html)?$/, 'api'))}#${id}`;
};
</script>

<template>
  <div class="rf-list">
    <RefRow v-for="x in tools" :id="x.name" :key="x.name" :name="x.name">
      <template #line>
        <code class="rf-path rf-name">{{ x.name }}</code>
        <span class="rf-what">{{ zh ? x.summary.zh : x.summary.en }}</span>
      </template>
      <p class="rf-who">
        <template v-if="x.scopes.length">{{ t('Scope', '作用域') }} <template v-for="(s, i) in x.scopes" :key="s">{{ i ? t(' or ', ' 或 ') : '' }}<code>{{ s }}</code></template></template>
        <template v-else>{{ t('Any scope', '任何作用域') }}</template>
        <span>REST <a :href="rest(x.rest)">{{ x.rest }}</a></span>
      </p>
      <p lang="en">{{ x.text }}</p>
      <template v-if="x.fields.length">
        <h4>{{ t('Arguments', '参数') }}</h4>
        <RefFields :fields="x.fields" />
      </template>
    </RefRow>
    <template v-if="!area">
      <RefRow v-for="x in data.prompts" :id="x.name" :key="x.name" :name="x.name">
        <template #line>
          <code class="rf-path rf-name">{{ x.name }}</code>
          <span class="rf-what"><slot :name="x.name">{{ x.text }}</slot></span>
        </template>
        <p lang="en">{{ x.text }}</p>
        <h4>{{ t('Arguments', '参数') }}</h4>
        <RefFields :fields="x.fields" />
      </RefRow>
    </template>
  </div>
</template>
