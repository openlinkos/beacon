// The night of the home page, read when the site is built: the recording (NAME.cast, as Beacon keeps it: asciicast v3,
// with a marker where each command starts) and what else Beacon wrote down of the same event (NAME.json). The first
// screen and the film both tell it from here. docs/shots/film records it and writes both files.
// To show another event, change the name here.
import { readFileSync } from 'node:fs';
import { defineLoader } from 'vitepress';

const name = 'repair-web-1';
const folder = new URL('../../../public/media/', import.meta.url);

/** A pause in the film is at most this long, in seconds; the page then says how long it really took. */
const idle = 10;
/** A wait in Beacon's own acts, before and after the session, is at most this long in the replay. */
const wait = 4;
/** A phone's terminal: longer lines are broken anew. */
const phone = { cols: 46, rows: 24 };

type State = 'up' | 'degraded' | 'down';
type Facts = {
  zone: string;
  machine: string;
  account: string;
  actor: string;
  monitor: { at: string; state: State; locations?: string[] }[];
  told: { at: string };
  called: { at: string };
  session: { at: string; id: string };
  commands: { at: string; command: string; exit?: number }[];
  files: { at: string; path: string; added: number; removed: number }[];
  resolved: { at: string };
};

export type Size = { cols: number; rows: number };

/** Something that was done, at a moment of the film (at, in seconds; label, the same for people). */
export type Step = { at: number; label: string; command?: string; file?: string; added?: number; removed?: number };

/** A line of the loop's record, at a second of the whole replay (at), with the machine's time of day. */
export type Entry = {
  at: number;
  time: string;
  who: 'beacon' | 'agent';
  kind: 'probe' | 'down' | 'told' | 'run' | 'session' | 'command' | 'file' | 'up' | 'resolved';
  locations?: string[];
  command?: string;
  file?: string;
  added?: number;
  removed?: number;
  /** The lines a file change took out and put in, where the session itself shows them. */
  lines?: { old: string[]; new: string[] };
};

/** The whole loop as one replay, in its own seconds: Beacon's act before the session (from 0 to before), the
 * session's film (to after) and Beacon's act after it (to end). */
export type Whole = {
  before: number;
  after: number;
  end: number;
  /** Where the replay turns from the session to Beacon again: when the probes agree, if the session is still open. */
  turn: number;
  /** When the probe locations the record does not name fail, one after another, after the verdict. */
  follow: number[];
  /** Where the replay is at the first failed check, the verdict, the agent's start, its last change and the probes'
   * agreement: the ends of the loop's stages. */
  stages: number[];
  /** Seconds of the replay against the seconds of the event since the first failed check, between which the clock
   * goes evenly; and that check's second of the day. */
  clock: [number, number][];
  zero: number;
  record: Entry[];
};

export type Recording = {
  /** The film, an asciicast as text, with its long pauses shortened. */
  film: string;
  size: Size;
  phone: Size;
  steps: Step[];
  /** What a page without JavaScript shows. */
  still: string;
  /** How long it took, how long the film is, and the longest pause left in it, in seconds. */
  took: number;
  lasts: number;
  idle: number;
  /** The loop, in seconds: from the first failed check to the verdict, from the verdict to the agent's start, from
   * there to the last thing the agent changed, from that to the probes' agreement that the service is up, and from the
   * verdict to that agreement. */
  loop: { judged: number; called: number; worked: number; confirmed: number; whole: number };
  /** Where the film is, in its own seconds, when the agent makes its last change and when the probes agree; how many
   * seconds after its start the agent had its session, where the film begins; and after which second of the film how
   * many seconds of the session have been left out of it in all. */
  marks: { mended: number; confirmed: number; opened: number; cuts: { at: number; lost: number }[] };
  whole: Whole;
  /** The event, with the machine's own times of day (HH:MM:SS) and its date. */
  day: string;
  facts: Facts;
};

declare const data: Recording;
export { data };

const clock = (s: number): string => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}`;

export default defineLoader({
  watch: ['../../../public/media/*.cast', '../../../public/media/*.json'],
  load(): Recording {
    const read = (kind: string) => readFileSync(new URL(`${name}.${kind}`, folder), 'utf8');
    const [head, ...events] = read('cast').split('\n').filter(Boolean).map((l) => JSON.parse(l)) as [{ version: number; term: Size & { type: string } }, ...[number, string, string][]];
    if (head.version !== 3) throw new Error(`${name}.cast is not an asciicast v3`);
    const facts: Facts = JSON.parse(read('json'));

    // The seconds of the session, and those of the film.
    let session = 0;
    let film = 0;
    const cut = events.map(([gap, kind, said]) => {
      session += gap;
      film += Math.min(gap, idle);
      return { gap: Math.min(gap, idle), kind, said, session, film };
    });
    const toFilm = (s: number): number => {
      const before = cut.findLast((e) => e.session <= s);
      return before ? before.film + Math.min(s - before.session, idle) : 0;
    };
    const commands = cut.filter((e) => e.kind === 'm' && !e.said.startsWith('beacon: '));
    // The record of a command says when it started, its marker where that is in the recording: so the clocks are matched.
    const start = Date.parse(facts.commands[0].at) / 1000 - commands[0].session;
    const step = (at: number, what: Omit<Step, 'at' | 'label'>): Step => ({ at: Number(at.toFixed(3)), label: clock(at), ...what });
    const steps = [
      ...commands.map((e) => step(e.film, { command: e.said })),
      ...facts.files.map((f) => step(toFilm(Date.parse(f.at) / 1000 - start), { file: f.path, added: f.added, removed: f.removed })),
    ].sort((a, b) => a.at - b.at);

    const at = (e: { at: string }) => Date.parse(e.at) / 1000;
    const down = facts.monitor.find((m) => m.state === 'down');
    const up = facts.monitor.find((m) => m.state === 'up');
    const mended = facts.commands.findLast((c) => c.command.startsWith('sudo ') && at(c) <= at(up));
    if (!down || !up || !mended) throw new Error(`${name}.json has no verdict, no recovery or no command that mended it`);
    const loop = {
      judged: Math.round(at(down) - at(facts.monitor[0])),
      called: Math.round(at(facts.called) - at(down)),
      worked: Math.round(at(mended) - at(facts.called)),
      confirmed: Math.round(at(up) - at(mended)),
      whole: Math.round(at(up) - at(down)),
    };
    const marks = {
      mended: Number(toFilm(at(mended) - start).toFixed(3)),
      confirmed: Number(toFilm(at(up) - start).toFixed(3)),
      opened: Number((start - at(facts.called)).toFixed(3)),
      cuts: cut.filter((e) => e.session - e.film > 0.001 && e.gap === idle).map((e) => ({ at: Number(e.film.toFixed(3)), lost: Number((e.session - e.film).toFixed(3)) })),
    };

    // The whole loop on one clock. Before the film and after it, an event comes after the one before it as it did,
    // but no later than wait; in between, the film's own seconds count.
    const time = new Intl.DateTimeFormat('en-GB', { timeZone: facts.zone, timeStyle: 'medium' });
    const first = facts.monitor[0];
    const told = [first, down, facts.told, facts.called, facts.session].map(at).filter((t) => t <= start);
    const ended = start + session;
    const lead = 0.8; // a moment of calm before the first check fails, and before each act gives way
    const moments: [number, number][] = []; // the event's second against the replay's
    let on = lead;
    told.forEach((t, i) => {
      if (i) on += Math.min(t - told[i - 1], wait);
      moments.push([t, on]);
    });
    const before = on + Math.min(start - told[told.length - 1], wait) + lead;
    const after = before + film;
    const late = [...new Set([at(up), at(facts.resolved)].filter((t) => t > ended))].sort((a, b) => a - b);
    on = after + lead;
    late.forEach((t, i) => {
      on += Math.min(t - (i ? late[i - 1] : ended), wait);
      moments.push([t, on]);
    });
    const end = on + 3.6;
    const toWhole = (t: number): number => {
      if (t > start && t <= ended) return before + toFilm(t - start);
      const known = moments.find(([real]) => Math.abs(real - t) < 0.0005);
      if (!known) throw new Error(`${name}.json has an event at ${t} that the replay has no place for`);
      return known[1];
    };
    const entry = (e: { at: string }, what: Omit<Entry, 'at' | 'time'>): Entry => ({ at: Number(toWhole(at(e)).toFixed(3)), time: time.format(new Date(e.at)), ...what });
    // What a file change took out and put in is not in the record, but the session shows it: the lines of the file
    // that the agent searched out before the change, and the same lines as it read them after it.
    const plain = (text: string): string => text.replace(/\u001b\][^\u0007]*\u0007|\u001b\[[0-9;?]*[A-Za-z]/g, '');
    const said = commands.map((c, i) => ({
      command: c.said,
      session: c.session,
      lines: plain(
        cut
          .filter((e) => e.kind === 'o' && e.session > c.session && (!commands[i + 1] || e.session <= commands[i + 1].session))
          .map((e) => e.said)
          .join(''),
      ).split(/\r?\n/),
    }));
    const tidy = (line: string): string => line.trim().replace(/\s+/g, ' ');
    const changed = (f: Facts['files'][number]): Entry['lines'] => {
      const when = at(f) - start;
      const old = said
        .filter((c) => c.session < when)
        .map((c) => c.lines.filter((l) => l.startsWith(`${f.path}:`)).map((l) => tidy(l.slice(f.path.length).replace(/^:\d+:/, ''))))
        .findLast((lines) => lines.length);
      const now = said
        .filter((c) => c.session > when && c.command.includes(f.path))
        .map((c) => c.lines.filter((l) => /^\d+:/.test(l)).map((l) => tidy(l.replace(/^\d+:/, ''))))
        .find((lines) => lines.length);
      return old?.length === f.removed && now?.length === f.added ? { old, new: now } : undefined;
    };
    const record: Entry[] = [
      entry(first, { who: 'beacon', kind: 'probe', locations: first.locations }),
      entry(down, { who: 'beacon', kind: 'down', locations: down.locations }),
      entry(facts.told, { who: 'beacon', kind: 'told' }),
      entry(facts.called, { who: 'beacon', kind: 'run' }),
      entry(facts.session, { who: 'agent', kind: 'session' }),
      ...commands.map((e) => ({ at: Number((before + e.film).toFixed(3)), time: time.format(new Date((start + e.session) * 1000)), who: 'agent' as const, kind: 'command' as const, command: e.said })),
      ...facts.files.map((f) => entry(f, { who: 'agent', kind: 'file', file: f.path, added: f.added, removed: f.removed, lines: changed(f) })),
      entry(up, { who: 'beacon', kind: 'up' }),
      entry(facts.resolved, { who: 'beacon', kind: 'resolved' }),
    ].sort((a, b) => a.at - b.at);
    const pairs: [number, number][] = [
      [0, -lead],
      ...moments.map(([real, to]): [number, number] => [to, real - at(first)]),
      [before, start - at(first)],
      // where the film leaves a long pause out, the clock goes faster
      ...cut.flatMap((e, i): [number, number][] =>
        i && e.session - e.film > cut[i - 1].session - cut[i - 1].film + 0.0005
          ? [
              [before + cut[i - 1].film, start + cut[i - 1].session - at(first)],
              [before + e.film, start + e.session - at(first)],
            ]
          : [],
      ),
      [after, ended - at(first)],
    ];
    const zone = new Intl.DateTimeFormat('en-GB', { timeZone: facts.zone, hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }).format(new Date(first.at));
    const whole: Whole = {
      before: Number(before.toFixed(3)),
      after: Number(after.toFixed(3)),
      end: Number(end.toFixed(3)),
      turn: Number(Math.min(toWhole(at(up)), after).toFixed(3)),
      // The record names the locations only at each change of the monitor's state: one at the first failed check,
      // three at the verdict, which three failures are enough for. The service was down for every location, so the
      // others failed too, after the verdict: the replay shows them failing then, in the order the first screen has,
      // and without a time, because the record has none for them.
      follow: [0.9, 1.5].map((later) => Number((toWhole(at(down)) + later).toFixed(3))),
      stages: [first, down, facts.called, mended, up].map((e) => Number(toWhole(at(e)).toFixed(3))),
      clock: pairs.sort((a, b) => a[0] - b[0]).map(([to, real]) => [Number(to.toFixed(3)), Number(real.toFixed(3))]),
      zero: zone.split(':').reduce((all, part) => all * 60 + Number(part), 0) + (Date.parse(first.at) % 1000) / 1000,
      record,
    };

    const day = new Intl.DateTimeFormat('sv-SE', { timeZone: facts.zone, dateStyle: 'short' }).format(new Date(facts.session.at));
    const local = (e: { at: string }) => {
      e.at = time.format(new Date(e.at));
    };
    for (const e of [...facts.monitor, facts.told, facts.session, ...facts.commands, ...facts.files, facts.resolved]) local(e);

    return {
      film: [{ version: 3, term: head.term }, ...cut.map((e) => [Number(e.gap.toFixed(6)), e.kind, e.said])].map((l) => JSON.stringify(l)).join('\n'),
      size: { cols: head.term.cols, rows: head.term.rows },
      phone,
      steps,
      still: steps.map((s) => (s.command ? `${facts.account}@${facts.machine}:~$ ${s.command}` : '')).filter(Boolean).join('\n'),
      took: Math.round(session),
      lasts: Math.round(film),
      idle,
      loop,
      marks,
      whole,
      day,
      facts,
    };
  },
});
