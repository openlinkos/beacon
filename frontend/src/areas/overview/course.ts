// What the overview opens on. Its numbers are of different kinds, and the chart under them shows one of them.
type Numbers = { value: number | null; series: (number | null)[] }

// busiest is the kind whose course says most: with something in the most stretches of time, then the one with the
// most of it, then the first.
export function busiest<K extends { figure: Numbers }>(kinds: K[]): K {
  const bars = (k: K) => k.figure.series.filter(n => n).length
  return [...kinds].sort((a, b) => bars(b) - bars(a) || (b.figure.value ?? 0) - (a.figure.value ?? 0))[0]
}
