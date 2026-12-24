// The first screen's clock: what of the event (recording.data.ts) it shows, and the second of the page at which each
// thing happens. The towers fail slowly enough to be read; from the verdict on, a second of the event is a beat of
// the page (--beat in home.css), no step quicker than a row can arrive and none so slow that the page seems stopped.
import { data as recording } from './recording.data';

/** Seconds of the page for a second of the event. */
export const beat = 0.08;

const { facts } = recording;
const down = facts.monitor.find((e) => e.state === 'down')!;
const up = facts.monitor.findLast((e) => e.state === 'up')!;
// The commands the sheet has room for: whether it answers, whether it runs, and its start.
const [answers, runs, start] = [/^curl /, /^systemctl --failed/, /systemctl start/].map((which) => {
  const found = facts.commands.find((c) => which.test(c.command));
  if (!found) throw new Error(`the film has no command like ${which}`);
  return found;
});
const file = facts.files[0];

const second = (time: string): number => time.split(':').reduce((all, part) => all * 60 + Number(part), 0);
const after = (from: { at: string }, to: { at: string }): number => Math.min(Math.max((second(to.at) - second(from.at)) * beat, 0.28), 1.1);

/** When each probe location sees the failure, in the order they saw it. The third makes the verdict. */
const fails = [1, 1.5, 1.9, 2.5, 2.8];
/** How long the signal takes along the horizon, from the verdict to the sheet, and a tower after the one before it. */
const signal = 0.6;
const pace = 0.09;

const at: Record<string, number> = { verdict: fails[2] };
let last = (at.down = at.verdict + signal);
let from: { at: string } = down;
for (const [name, moment] of Object.entries({ told: facts.told, session: facts.session, answers, runs, file, start })) {
  last = at[name] = last + after(from, moment);
  from = moment;
}
// the probes look again, one after another, and only then is it up
at.recover = last + 0.3;
at.up = at.recover + 4 * pace + 0.14;
at.resolved = at.up + after(up, facts.resolved);
at.play = at.resolved + 0.45;
at.end = at.play + 0.5;

export const story = { at, fails, signal, pace, down, up, answers, runs, start, file };
