// A recording played with its idle stretches shortened runs on a clock of its own: a command 22 seconds into the
// session may come 5 seconds into the film. filmClock goes from the one to the other as asciinema-player does,
// which cuts every gap between two events to the limit.
// toStart is the second the player is told to start at (startAt), which it counts in the session but without the idle
// stretches before it only: a second in the middle of one is given as the last the film shows of it.
export type FilmClock = { toFilm: (session: number) => number; toSession: (film: number) => number; toStart: (session: number) => number }

export function filmClock(cast: string, limit: number): FilmClock {
  const session = [0]
  const film = [0]
  let version = 0
  for (const line of cast.split('\n')) {
    if (!line || line.startsWith('#')) continue
    let x: unknown
    try { x = JSON.parse(line) } catch { continue } // the last line of a recording cut short
    if (!Array.isArray(x)) { version ||= (x as { version?: number }).version ?? 0; continue }
    const last = session.length - 1
    const at = version === 3 ? session[last] + Number(x[0]) : Number(x[0]) // version 3 has the time since the last event
    session.push(at)
    film.push(film[last] + Math.min(at - session[last], limit))
  }
  // before is the last event at or before t
  const before = (times: number[], t: number) => {
    let low = 0
    let high = times.length - 1
    while (low < high) {
      const mid = Math.ceil((low + high) / 2)
      if (times[mid] <= t) low = mid
      else high = mid - 1
    }
    return low
  }
  return {
    toFilm: t => { const i = before(session, t); return film[i] + Math.min(Math.max(0, t - session[i]), limit) },
    toStart: t => { const i = before(session, t); return i === 0 ? Math.min(Math.max(0, t), limit) : session[i] + Math.min(Math.max(0.001, t - session[i]), limit) },
    toSession: t => { const i = before(film, t); return session[i] + Math.max(0, t - film[i]) },
  }
}

// momentOf is the second of the session an address names (#t=SECONDS), at which its film starts; null when it names none.
export function momentOf(hash: string): number | null {
  const at = /^#t=(\d+(?:\.\d+)?)$/.exec(hash)?.[1]
  return at === undefined ? null : Number(at)
}
