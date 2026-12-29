// QRCode draws text as a QR code, here, so that what is in it goes nowhere for a picture.
import { useMemo } from 'react'
import { encode, svgPath } from '../lib/qr'

export function QRCode({ text, label }: { text: string; label: string }) {
  const qr = useMemo(() => svgPath(encode(text)), [text])
  return (
    <svg className="qr-code" viewBox={`0 0 ${qr.size} ${qr.size}`} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect width={qr.size} height={qr.size} fill="#fff" />
      <path d={qr.path} fill="#000" />
    </svg>
  )
}
