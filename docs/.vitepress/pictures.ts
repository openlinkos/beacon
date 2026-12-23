import { existsSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

type Markdown = { renderer: { rules: Record<string, ((...args: any[]) => string) | undefined> } };

/** The width and height of a WebP file, from its first bytes. */
const size = (file: string): [number, number] | null => {
  const b = readFileSync(file);
  const kind = b.toString('latin1', 12, 16);
  if (kind === 'VP8X') return [1 + b.readUIntLE(24, 3), 1 + b.readUIntLE(27, 3)];
  if (kind === 'VP8 ') return [b.readUInt16LE(26) & 0x3fff, b.readUInt16LE(28) & 0x3fff];
  if (kind === 'VP8L') return [1 + (b.readUInt32LE(21) & 0x3fff), 1 + ((b.readUInt32LE(21) >> 14) & 0x3fff)];
  return null;
};

/**
 * The guide's pictures of the console are taken at twice their size (docs/shots/guide.mjs), so each is shown at half
 * its pixels: a small dialog stays small, and the page does not move while they load.
 */
export const sizePictures = (md: Markdown): void => {
  const image = md.renderer.rules.image!;
  md.renderer.rules.image = (tokens, i, ...rest) => {
    const src: string = tokens[i].attrGet('src') ?? '';
    const file = fileURLToPath(new URL(`../public${src}`, import.meta.url));
    if (src.startsWith('/media/guide/') && existsSync(file)) {
      const px = size(file);
      if (px) {
        tokens[i].attrSet('width', String(Math.round(px[0] / 2)));
        tokens[i].attrSet('height', String(Math.round(px[1] / 2)));
      }
    }
    return image(tokens, i, ...rest);
  };
};
