// The console's pictures (docs/public/media/console, made by docs/shots.mjs) and their sizes, read from the files, so
// that a page keeps the room for each before it is loaded, whatever size it has when it is taken again.
import { readdirSync } from 'node:fs';
import { defineLoader } from 'vitepress';
import { type Size, webpSize } from '../../pictures';

const folder = new URL('../../../public/media/console/', import.meta.url);

declare const data: Record<string, Size>;
export { data };

export default defineLoader({
  watch: ['../../../public/media/console/*.webp'],
  load: (): Record<string, Size> =>
    Object.fromEntries(
      readdirSync(folder)
        .filter((f) => f.endsWith('.webp'))
        .map((f) => [f.slice(0, -'.webp'.length), webpSize(new URL(f, folder))]),
    ),
});
