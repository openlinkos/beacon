// How a callback that failed was answered, read from what the API says of it: "400 Bad Request: what the receiver
// said", or "no answer: why".
export function answer(error = ''): { code: number; said: string } {
  const m = /^(\d{3})\b[^:]*:?\s*([^]*)$/.exec(error)
  return m ? { code: Number(m[1]), said: m[2] } : { code: 0, said: error.replace(/^no answer: /, '') }
}
