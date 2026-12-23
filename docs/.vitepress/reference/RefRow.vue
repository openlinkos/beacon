<script setup lang="ts">
// A line of a reference that opens: by a click, or by an address that ends in its id.
import { onMounted, ref, watch } from 'vue';
import { followHash, hash } from './page.ts';

const props = defineProps<{ id: string; name: string }>();
const emit = defineEmits<{ open: [] }>();

const open = ref(false);
const box = ref<HTMLDetailsElement>();
const show = () => {
  if (hash.value === props.id) open.value = true;
};
onMounted(() => {
  followHash();
  show();
});
watch(hash, show);

const toggled = () => {
  open.value = box.value!.open;
  if (open.value) emit('open');
};
</script>

<template>
  <details :id="id" ref="box" class="rf-row" :open="open" @toggle="toggled">
    <summary>
      <slot name="line" />
      <a class="rf-link" :href="`#${id}`" :aria-label="`# ${name}`" @click.stop>#</a>
    </summary>
    <div v-if="open" class="rf-body"><slot /></div>
  </details>
</template>
