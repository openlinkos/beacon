// What the reference pages take from the code: files, and the console's words in both languages.

import { readdirSync, readFileSync } from 'node:fs';

const root = new URL('../../../', import.meta.url);

export const read = (path: string): string => readFileSync(new URL(path, root), 'utf8').replace(/\r\n/g, '\n');

export const goFiles = (dir: string): string[] =>
  readdirSync(new URL(dir, root))
    .filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .sort()
    .map((f) => read(`${dir}/${f}`));

/** A text in both languages. */
export type Words = { en: string; zh: string };

let catalogue: Map<string, string> | undefined;

/** The Chinese the console has for an English text (internal/i18n). */
export const chinese = (en: string): string | undefined => {
  catalogue ??= new Map(
    goFiles('internal/i18n').flatMap((src) =>
      [...src.matchAll(/^\s*("(?:[^"\\]|\\.)*"):\s*("(?:[^"\\]|\\.)*"),/gm)].map((m) => [JSON.parse(m[1]), JSON.parse(m[2])] as [string, string]),
    ),
  );
  return catalogue.get(en);
};

/** A text of the console in both languages; it stops the build when the console has no Chinese for it. */
export const words = (en: string): Words => {
  const zh = chinese(en);
  if (zh === undefined) throw new Error(`internal/i18n has no Chinese for ${JSON.stringify(en)}`);
  return { en, zh };
};

/** The entries `key: msg('text')` of an object in one of the console's sources. */
export const messages = (path: string, object: string): [string, Words][] => {
  const src = read(path);
  const start = src.indexOf(`const ${object}`);
  const body = start < 0 ? '' : src.slice(start, src.indexOf('\n}', start));
  const found = [...body.matchAll(/(?:'([\w.]+)'|\b(\w+)): msg\('((?:[^'\\]|\\.)*)'\)/g)].map(
    (m) => [m[1] ?? m[2], words(m[3].replace(/\\(.)/g, '$1'))] as [string, Words],
  );
  if (!found.length) throw new Error(`${path} has no ${object} with msg('…')`);
  return found;
};
