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

    const day = new Intl.DateTimeFormat('sv-SE', { timeZone: facts.zone, dateStyle: 'short' }).format(new Date(facts.session.at));
    const time = new Intl.DateTimeFormat('en-GB', { timeZone: facts.zone, timeStyle: 'medium' });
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
      day,
      facts,
    };
  },
});
