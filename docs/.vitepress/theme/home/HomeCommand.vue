<script setup lang="ts">
// A command, or one to a line, with a button that copies them all.
import { computed, ref } from 'vue';
import { useWords } from './words';

const props = defineProps<{ text: string }>();
// An address too long for a phone breaks after a slash.
const lines = computed(() => props.text.split('\n').map((line) => line.split(/(?<=\w\/)(?=\w)/)));
const t = useWords();
const copied = ref(false);

const copy = async (): Promise<void> => {
  try {
    await navigator.clipboard.writeText(props.text);
    copied.value = true;
    setTimeout(() => {
      copied.value = false;
    }, 2000);
  } catch {
    /* no clipboard here (an insecure page): the command can still be selected */
  }
};
</script>

<template>
  <div class="command">
    <code><span v-for="(line, i) in lines" :key="i"><template v-for="(part, j) in line" :key="j"><wbr v-if="j" />{{ part }}</template></span></code>
    <button type="button" @click="copy"><span aria-live="polite">{{ copied ? t.copied : t.copy }}</span></button>
  </div>
</template>

<style scoped>
.command {
  display: inline-flex;
  max-width: 100%;
  align-items: stretch;
  border: 1px solid var(--line);
  border-radius: 8px;
  background: var(--sheet);
  font-size: 14px;
}

code {
  padding: 10px 0 10px 16px;
  color: var(--ink);
  font-family: var(--mono);
  line-height: 22px;
  overflow-wrap: anywhere;
}

code span {
  display: block;
  padding-left: 2ch;
  text-indent: -2ch;
}

code span::before {
  color: var(--ink-2);
  content: '$ ';
  user-select: none;
}

button {
  flex: none;
  min-width: 60px;
  padding: 0 12px;
  border-radius: 7px;
  color: var(--ink-2);
  font-size: 13px;
}

button:hover {
  color: var(--ink);
}
</style>
