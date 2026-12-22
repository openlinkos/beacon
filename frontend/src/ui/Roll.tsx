// Roll is a number whose digits roll to their next value, one by one.
export function Roll({ text }: { text: string }) {
  const n = text.length
  return (
    <span className="roll" role="text" aria-label={text}>
      {[...text].map((c, i) => {
        const key = n - i
        return /\d/.test(c)
          ? <span key={key} className="roll-digit" aria-hidden="true"><span style={{ transform: `translateY(${-10 * Number(c)}%)` }}>{'0123456789'.split('').map(d => <i key={d}>{d}</i>)}</span></span>
          : <span key={key + c} aria-hidden="true">{c}</span>
      })}
    </span>
  )
}
