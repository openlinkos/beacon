// Reading a QR code from a picture in the browser: with the browser's own BarcodeDetector where it has
// one (Chrome on macOS, Android and ChromeOS), and with decodeQR where it has not (Firefox, Chrome on
// Windows and Linux) or finds nothing. It runs in a page and in an extension's service worker, which has
// no document but has createImageBitmap and OffscreenCanvas.

import { decodeQR } from './qrdecode'

// The Shape Detection API's BarcodeDetector, which TypeScript's DOM library does not declare.
type DetectedBarcode = { rawValue: string; format: string }
type BarcodeDetectorClass = {
  new (options?: { formats: string[] }): { detect(source: ImageBitmap): Promise<DetectedBarcode[]> }
  getSupportedFormats(): Promise<string[]>
}

// maxSide bounds the pictures decodeQR reads: a larger one is scaled down first. A 4K screenshot is read
// as it is, so that a small code in it keeps its modules.
const maxSide = 4096

// readQR answers the text of a QR code in the picture, or null when it finds none.
export async function readQR(source: Blob | ImageBitmap): Promise<string | null> {
  const bitmap = source instanceof Blob ? await createImageBitmap(source) : source
  try {
    return (await detectNatively(bitmap)) ?? readPixels(bitmap)
  } finally {
    if (bitmap !== source) bitmap.close()
  }
}

async function detectNatively(bitmap: ImageBitmap): Promise<string | null> {
  const Detector = (globalThis as { BarcodeDetector?: BarcodeDetectorClass }).BarcodeDetector
  if (!Detector) return null
  try {
    if (!(await Detector.getSupportedFormats()).includes('qr_code')) return null
    const found = await new Detector({ formats: ['qr_code'] }).detect(bitmap)
    return found.find(b => b.rawValue)?.rawValue ?? null
  } catch {
    return null
  }
}

function readPixels(bitmap: ImageBitmap): string | null {
  const scale = Math.min(1, maxSide / Math.max(bitmap.width, bitmap.height))
  const width = Math.max(1, Math.round(bitmap.width * scale)), height = Math.max(1, Math.round(bitmap.height * scale))
  let ctx: OffscreenCanvasRenderingContext2D | CanvasRenderingContext2D | null = null
  if (typeof OffscreenCanvas !== 'undefined') {
    ctx = new OffscreenCanvas(width, height).getContext('2d', { willReadFrequently: true })
  } else if (typeof document !== 'undefined') {
    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    ctx = canvas.getContext('2d', { willReadFrequently: true })
  }
  if (!ctx) return null
  // A transparent picture is read as if on a white page.
  ctx.fillStyle = '#fff'
  ctx.fillRect(0, 0, width, height)
  ctx.drawImage(bitmap, 0, 0, width, height)
  return decodeQR(ctx.getImageData(0, 0, width, height))
}
