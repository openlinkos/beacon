<script setup lang="ts">
// A command, or one to a line, with a button that copies them all. Its word goes up and the answer comes from below,
// in the room of the longer of the two.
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
    <button type="button" :class="{ done: copied }" @click="copy">
      <span :aria-hidden="copied">{{ t.copy }}</span><span class="done" :aria-hidden="!copied">{{ t.copied }}</span>
      <span class="said" aria-live="polite">{{ copied ? t.copied : '' }}</span>
    </button>
  </div>
</template>

<style scoped>
.command {
  display: inline-flex;
  max-width: 100%;
  align-items: stretch;
  border: 1px solid transparent;
  border-radius: 10px;
  background:
    linear-gradient(var(--sheet), var(--sheet)) padding-box,
    var(--edge) border-box;
  box-shadow: 0 12px 28px -18px rgb(0 0 0 / 0.35);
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
  position: relative;
  display: grid;
  flex: none;
  min-width: 60px;
  padding: 0 12px;
  border-radius: 7px;
  color: var(--ink-2);
  font-size: 13px;
  place-items: center;
}

button:hover {
  color: var(--ink);
}

button span {
  grid-area: 1 / 1;
  transition:
    opacity var(--quick) var(--ease),
    transform var(--quick) var(--ease);
}

button span.done {
  color: var(--ink);
}

button span.done,
button.done span:not(.done) {
  opacity: 0;
  transform: translateY(6px);
}

button.done span:not(.done) {
  transform: translateY(-6px);
}

button.done span.done {
  opacity: 1;
  transform: none;
}

button .said {
  position: absolute;
  clip-path: inset(50%);
}
</style>
