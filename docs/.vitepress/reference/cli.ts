// The commands of beacon as its help has them, and their flags as cmd/beacon defines them, for the page reference/cli.

import { goFiles, read } from './repo.ts';

export type Flag = { name: string; default?: string; text: string };

/** A command, the forms the help gives it, and its flags. */
export type Command = { name: string; forms: string[]; flags?: Flag[] };

/** The help of a program, as the Go source has it. */
const help = (program: string): string => {
  const src = read(`cmd/${program}/main.go`);
  const start = src.indexOf('`Usage:\n');
  if (start < 0) throw new Error(`cmd/${program}/main.go has no help that begins with Usage:`);
  return src.slice(start + 8, src.indexOf('\n`', start)).replace(/`\s*\+\s*[^`]*\+\s*`/g, '…');
};

/** Where the words of the help begin. They are left out: the page says what a command does in its reader's language. */
const wordsAt = 46;

/** The commands of the help, each with its synopsis. */
const synopses = (): Command[] => {
  const lines: string[] = [];
  for (const line of help('beacon').split('\n')) {
    if (/^\S/.test(line)) break; // the footer
    if (line.startsWith('  beacon ')) lines.push(/^ {2}(beacon .*?)(?: {2,}\S.*)?$/.exec(line)![1]);
    else if (line.slice(0, wordsAt - 1).trim() !== '') lines[lines.length - 1] += ` ${line.trim()}`;
  }
  // "beacon user disable NAME | user enable NAME" is two commands, "machine group list | add NAME" too
  return lines.flatMap((synopsis) => {
    const [first, ...others] = synopsis.replace(/^beacon /, '').split(/ \| (?=[a-z])/);
    const group = first.split(' ')[0];
    const before = nameOf(first).split(' ').slice(0, -1);
    return [first, ...others.map((o) => (o.startsWith(`${group} `) ? o : `${before.join(' ')} ${o}`))].map((s) => ({ name: nameOf(s), forms: [`beacon ${s}`] }));
  });
};

/** The words of a command before its arguments. */
const nameOf = (synopsis: string): string => {
  const words = synopsis.split(' ');
  const end = words.findIndex((w) => !/^[a-z][a-z0-9-]*$/.test(w));
  return (end < 0 ? words : words.slice(0, end)).join(' ');
};

/** A text constant of the store's, such as store.PresetOwner. */
const constant = (name: string): string => {
  for (const src of goFiles('internal/store')) {
    const m = new RegExp(`^(?:const |\\t)${name}\\s*= "([^"]*)"`, 'm').exec(src);
    if (m) return m[1];
  }
  throw new Error(`internal/store has no text ${name}, which a flag's text names`);
};

/** A list of the store's that a text joins, such as store.Roles: of texts and of constants. */
const list = (name: string): string => {
  for (const src of goFiles('internal/store')) {
    const m = new RegExp(`^var ${name} = \\[\\]string\\{([^}]*)\\}`, 'm').exec(src);
    if (m) return [...m[1].matchAll(/"([^"]*)"|(\w+)/g)].map((x) => (x[2] ? constant(x[2]) : x[1])).join(', ');
  }
  throw new Error(`internal/store has no list ${name}, which a flag's text names`);
};

/** What a Go expression of texts says: "one of "+strings.Join(store.Roles, ", ")+", but "+store.PresetOwner. */
const said = (expression: string): string => {
  const left = expression.replace(/"(?:[^"\\]|\\.)*"/g, '""').replace(/strings\.Join\(store\.\w+, ""\)/g, '""').replace(/\bstore\.\w+/g, '""').replace(/""|\s|\+/g, '');
  if (left) throw new Error(`docs/.vitepress/reference/cli.ts cannot read a flag's text: ${expression}`);
  return [...expression.matchAll(/strings\.Join\(store\.(\w+), "[^"]*"\)|store\.(\w+)|"(?:[^"\\]|\\.)*"/g)]
    .map((m) => (m[1] ? list(m[1]) : m[2] ? constant(m[2]) : (JSON.parse(m[0]) as string))).join('');
};

/** The flags of each command, by its name. */
const flags = (): Map<string, Flag[]> => {
  const out = new Map<string, Flag[]>();
  for (const src of goFiles('cmd/beacon')) {
    const sets = [...src.matchAll(/NewFlagSet\("([^"]+)"(\+args\[0\])?/g)];
    sets.forEach((set, i) => {
      const body = src.slice(set.index!, sets[i + 1]?.index ?? src.length).split(/\n}\n/)[0];
      out.set(
        set[1].trim(),
        [...body.matchAll(/\bfs\.\w+\("([^"]+)",\s*("[^"]*"|\w+),\s*([\s\S]*?)\)\n/g)].map((m) => ({
          name: m[1],
          ...(/^(""|0|false)$/.test(m[2]) ? {} : { default: m[2].replace(/"/g, '') }),
          text: said(m[3]),
        })),
      );
    });
  }
  return out;
};

/** Every command by its first word, with the forms it has and its flags. */
export const commands = (): Record<string, Command[]> => {
  const all = flags();
  const out: Record<string, Command[]> = {};
  for (const { name, forms } of synopses()) {
    const group = (out[name.split(' ')[0]] ??= []);
    const same = group.find((c) => c.name === name);
    if (same) same.forms.push(...forms);
    else group.push({ name, forms });
  }
  for (const c of Object.values(out).flat()) {
    const shared = all.get(c.name.split(' ')[0])?.filter((f) => c.forms.some((form) => new RegExp(`[[ ]-${f.name}\\b`).test(form)));
    const own = (all.get(c.name) ?? shared ?? []).filter((f) => !f.text.startsWith('ignored'));
    if (own.length) c.flags = own;
  }
  return out;
};

/** The names of the flags that a program's sources define. */
export const flagNames = (...dirs: string[]): string[] => [
  ...new Set(dirs.flatMap(goFiles).flatMap((src) => [...src.matchAll(/\b(?:fs|flags)\.(?:String|Bool|Int|Int64|Uint64|Duration)(?:Var)?\((?:&[\w.]+,\s*)?"([^"]+)"/g)].map((m) => m[1]))),
];
