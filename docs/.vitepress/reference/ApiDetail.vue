<script setup lang="ts">
import { computed } from 'vue';
import { data } from './api.data';
import type { Body, Field, Route } from './api.ts';
import { details, failed, loadDetails, useWords } from './page.ts';
import RefFields from './RefFields.vue';

const props = defineProps<{ route: Route }>();
const { zh, t } = useWords();

const d = computed(() => details.value?.routes[props.route.id]);
const fieldsOf = (b: Body | undefined): Field[] => b?.fields ?? details.value?.types[b?.ref ?? ''] ?? [];
const words = (code: string) => {
  const e = data.errors.find((x) => x.code === code)!;
  return { status: e.status, text: zh.value ? e.words.zh : e.words.en };
};

/** A value a required field might have. */
const sample = (f: Field): unknown => {
  if (f.example) return f.example;
  if (f.values) return f.values.find((v) => v !== '""');
  if (f.type.endsWith('[]')) return [];
  if (f.type === 'integer' || f.type === 'number') return f.range?.min ?? 1;
  if (f.type === 'boolean') return true;
  if (f.type === 'object' || f.type.startsWith('map')) return {};
  return '…';
};

const curl = computed(() => {
  const x = d.value;
  const r = props.route;
  if (!x || x.by === 'console' || x.by === 'device' || x.answers.some((a) => a.status === '101')) return '';
  const path = r.path.replace(/\{([^}]*)\}/g, (_, name: string) => name.toUpperCase());
  const must = (x.parameters ?? []).filter((p) => p.required && p.in === 'query').map((p) => `${p.name}=${p.name.toUpperCase()}`);
  const lines = [`curl${r.method === 'GET' ? '' : ` -X ${r.method}`} "https://beacon.example.com${path}${must.length ? `?${must.join('&')}` : ''}"`];
  if (x.by !== 'nobody') lines.push('-H "Authorization: Bearer $BEACON_TOKEN"');
  if (x.body?.type.startsWith('application/json')) {
    lines.push('-H "Content-Type: application/json"');
    lines.push(`-d '${JSON.stringify(Object.fromEntries(fieldsOf(x.body).filter((f) => f.required).map((f) => [f.name, sample(f)])))}'`);
  } else if (x.body) lines.push(`-H "Content-Type: ${x.body.type}"`, '--data-binary @FILE');
  return lines.join(' \\\n  ');
});
</script>

<template>
  <p v-if="failed">{{ t('This could not be loaded.', '加载失败。') }} <button type="button" class="rf-again" @click="loadDetails">{{ t('Try again', '重试') }}</button></p>
  <p v-else-if="!d" class="rf-wait">{{ t('Loading…', '正在加载…') }}</p>
  <template v-else>
    <p v-if="d.scopes || d.by" class="rf-who">
      <template v-if="d.scopes">{{ t('Scope', '作用域') }} <template v-for="(s, i) in d.scopes" :key="s">{{ i ? t(' or ', ' 或 ') : '' }}<code>{{ s }}</code></template></template>
      <template v-if="d.by === 'nobody'">{{ t('No token needed', '不需要令牌') }}</template>
      <template v-if="d.by === 'console'">{{ t('Only from a sign-in to the console', '只能在登录控制台后使用') }}</template>
      <template v-if="d.by === 'device'">{{ t('Only with the browser extension’s credential', '只能用浏览器扩展的凭据') }}</template>
      <span v-if="d.who" lang="en">{{ d.who }}</span>
    </p>
    <p v-if="d.text" lang="en">{{ d.text }}</p>

    <template v-if="d.parameters">
      <h4>{{ t('Parameters', '参数') }}</h4>
      <RefFields :fields="d.parameters" />
    </template>

    <template v-if="d.body">
      <h4>{{ t('Body', '请求体') }} <span>{{ d.body.type }}</span></h4>
      <p v-if="d.body.text" lang="en">{{ d.body.text }}</p>
      <RefFields v-if="fieldsOf(d.body).length" :fields="fieldsOf(d.body)" />
    </template>

    <h4>{{ t('Answer', '响应') }}</h4>
    <ul class="rf-fields">
      <li v-for="a in d.answers" :key="a.status">
        <div class="rf-field"><code>{{ a.status }}</code><span v-if="a.type">{{ a.type }}</span></div>
        <p v-if="a.text" lang="en">{{ a.text }}</p>
        <details v-if="fieldsOf(a).length" class="rf-more">
          <summary>{{ t(`${fieldsOf(a).length} fields`, `${fieldsOf(a).length} 个字段`) }}</summary>
          <RefFields :fields="fieldsOf(a)" />
        </details>
      </li>
    </ul>

    <template v-if="d.errors.length">
      <h4>{{ t('Errors', '错误码') }}</h4>
      <ul class="rf-fields">
        <li v-for="c in d.errors" :key="c">
          <div class="rf-field"><code>{{ c }}</code><span>{{ words(c).status }}</span></div>
          <p>{{ words(c).text }}</p>
        </li>
      </ul>
    </template>

    <template v-if="curl">
      <h4>curl</h4>
      <div class="language-bash rf-code"><button class="copy" :title="t('Copy code', '复制代码')" /><pre><code>{{ curl }}</code></pre></div>
    </template>
  </template>
</template>
