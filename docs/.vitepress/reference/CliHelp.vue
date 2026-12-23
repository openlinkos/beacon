<script setup lang="ts">
// The forms and flags of a group of commands, as the program's help has them.
import { data } from './cli.data';
import { useWords } from './page.ts';
import RefFields from './RefFields.vue';
import './ref.css';

const props = defineProps<{ of: string }>();
const { t } = useWords();
const commands = props.of.split(' ').flatMap((g) => data[g] ?? []);
if (!commands.length) throw new Error(`beacon has no command ${props.of}`);
</script>

<template>
  <details class="rf-help">
    <summary>{{ t('Forms, flags', '用法、参数') }}</summary>
    <div v-for="c in commands" :key="c.name" class="rf-command">
      <pre v-for="f in c.forms" :key="f">{{ f }}</pre>
      <RefFields v-if="c.flags" :fields="c.flags.map((f) => ({ name: `-${f.name}`, type: '', text: f.text, default: f.default }))" />
    </div>
  </details>
</template>
