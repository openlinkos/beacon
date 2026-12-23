// The console's pictures (docs/public/media/console, made by docs/shots.mjs) and their sizes, read from the files, so
// that a page keeps the room for each before it is loaded, whatever size it has when it is taken again.
import { readdirSync, readFileSync } from 'node:fs';
import { defineLoader } from 'vitepress';

export type Size = { width: number; height: number };

const folder = new URL('../../../public/media/console/', import.meta.url);

/** The size of a WebP file, in its own pixels, from its first bytes. */
const sizeOf = (b: Buffer): Size => {
  const kind = b.toString('latin1', 12, 16);
  if (kind === 'VP8 ') return { width: b.readUInt16LE(26) & 0x3fff, height: b.readUInt16LE(28) & 0x3fff };
  if (kind === 'VP8X') return { width: b.readUIntLE(24, 3) + 1, height: b.readUIntLE(27, 3) + 1 };
  if (kind === 'VP8L') {
    const bits = b.readUInt32LE(21);
    return { width: (bits & 0x3fff) + 1, height: ((bits >> 14) & 0x3fff) + 1 };
  }
  throw new Error(`not a WebP picture: ${kind}`);
};

declare const data: Record<string, Size>;
export { data };

export default defineLoader({
  watch: ['../../../public/media/console/*.webp'],
  load: (): Record<string, Size> =>
    Object.fromEntries(
      readdirSync(folder)
        .filter((f) => f.endsWith('.webp'))
        .map((f) => [f.slice(0, -'.webp'.length), sizeOf(readFileSync(new URL(f, folder)))]),
    ),
});
