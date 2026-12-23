<script setup lang="ts">
// The fields of a request or an answer, each with what it may be; an object's own open under it.
import type { Field } from './api.ts';
import { details, useWords } from './page.ts';

defineProps<{ fields: (Field & { in?: string })[] }>();

const { t } = useWords();

const inner = (f: Field): Field[] => f.fields ?? details.value?.types[f.ref ?? ''] ?? [];

const bounds = (r: NonNullable<Field['range']>): string => {
  const span = r.min === undefined ? `≤ ${r.max}` : r.max === undefined ? `≥ ${r.min}` : `${r.min}–${r.max}`;
  if (r.of === 'text') return t(`${span} characters`, `${span} 个字符`);
  if (r.of === 'list') return t(`${span} items`, `${span} 项`);
  return span;
};

const place = (where: string): string => ({ path: t('in the path', '路径'), query: t('query', '查询参数'), header: t('header', '请求头') })[where] ?? where;
</script>

<template>
  <ul class="rf-fields">
    <li v-for="f in fields" :key="f.name">
      <div class="rf-field">
        <code>{{ f.name }}</code>
        <span>{{ f.type }}</span>
        <span v-if="f.in && f.in !== 'path'">{{ place(f.in) }}</span>
        <span v-if="f.required && f.in !== 'path'" class="rf-must">{{ t('required', '必填') }}</span>
        <span v-if="f.range">{{ bounds(f.range) }}</span>
        <span v-if="f.default !== undefined">{{ t('default', '默认') }} <code>{{ f.default }}</code></span>
      </div>
      <p v-if="f.text" lang="en">{{ f.text }}</p>
      <p v-if="f.values" class="rf-values"><code v-for="v in f.values" :key="v">{{ v }}</code></p>
      <p v-if="f.example" class="rf-values">{{ t('Example', '示例') }} <code>{{ f.example }}</code></p>
      <details v-if="inner(f).length" class="rf-more">
        <summary>{{ t(`${inner(f).length} fields`, `${inner(f).length} 个字段`) }}</summary>
        <RefFields :fields="inner(f)" />
      </details>
    </li>
  </ul>
</template>
