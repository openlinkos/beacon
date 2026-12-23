// What the reference's components share: the reader's language, the address's hash, the filter of the routes and the
// details of the routes, which are fetched once.

import { useData } from 'vitepress';
import { computed, ref, shallowRef, type ComputedRef } from 'vue';
import { data } from './api.data';
import type { Detail, Field, Route } from './api.ts';

/** t('English', '中文') in the page's language. */
export const useWords = (): { zh: ComputedRef<boolean>; t: (en: string, zh: string) => string } => {
  const { lang } = useData();
  const zh = computed(() => lang.value.startsWith('zh'));
  return { zh, t: (en, cn) => (zh.value ? cn : en) };
};

/** The hash of the address, without its #. */
export const hash = ref('');

let listening = false;
export const followHash = (): void => {
  const read = () => {
    hash.value = decodeURIComponent(location.hash.slice(1));
  };
  read();
  if (listening) return;
  listening = true;
  addEventListener('hashchange', read);
  addEventListener('popstate', read);
};

export const details = shallowRef<{ routes: Record<string, Detail>; types: Record<string, Field[]> }>();
export const failed = ref(false);

export const loadDetails = async (): Promise<void> => {
  if (details.value) return;
  try {
    details.value = (await import('./details.data')).data;
    failed.value = false;
  } catch {
    failed.value = true;
  }
};

export const query = ref('');

export const total = Object.values(data.routes).flat().length;

/** What a route is found by: its method, address and summary, and once they are here its details. */
const text = (r: Route): string => {
  const d = details.value?.routes[r.id];
  const names = (fields: Field[] | undefined): string => (fields ?? []).map((f) => `${f.name} ${names(f.fields)}`).join(' ');
  return [r.method, r.path, r.summary, d?.scopes?.join(' '), d?.text, names(d?.parameters), names(d?.body?.fields ?? details.value?.types[d?.body?.ref ?? ''])]
    .join(' ')
    .toLowerCase();
};

const texts = computed(() => new Map(Object.values(data.routes).flatMap((list) => list.map((r) => [r.id, text(r)] as const))));

/** The routes that hold every word of the filter; nothing when it is empty. */
export const found = computed<Set<string> | undefined>(() => {
  const wanted = query.value.toLowerCase().split(/\s+/).filter(Boolean);
  if (!wanted.length) return undefined;
  return new Set([...texts.value].filter(([, t]) => wanted.every((w) => t.includes(w))).map(([id]) => id));
});
