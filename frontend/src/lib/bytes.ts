// Sizes as the console shows them: bytes, then binary units with one decimal, as Beacon gives its limits
// (1 MiB, 64 MiB).

const units = ['KiB', 'MiB', 'GiB', 'TiB']

// bytesText says how many bytes n is: 512 B, 1.5 KiB, 1.0 GiB.
export function bytesText(n: number): string {
  if (n < 1024) return n + ' B'
  let v = n / 1024
  let i = 0
  while (v >= 1023.95 && i < units.length - 1) { // what would show as 1024.0 is one of the next unit
    v /= 1024
    i++
  }
  return v.toFixed(1) + ' ' + units[i]
}
