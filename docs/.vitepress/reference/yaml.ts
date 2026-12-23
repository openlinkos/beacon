// Reads the part of YAML that internal/api/openapi.yaml is written in: block and flow collections, plain and
// quoted scalars, folded (>) and literal (|) text, comments, anchors and aliases. Whatever else it meets stops
// the build, with the line. checkYAML holds it against a sample at each build.

export type Value = string | number | boolean | null | Value[] | { [key: string]: Value };

const KEY = /^("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^\s#&*!|>'"%@`,[\]{}-][^#]*?|-[^\s#][^#]*?):(?:\s+|$)/;

const scalar = (s: string): Value => {
  if (s === '' || s === '~' || s === 'null') return null;
  if (s === 'true' || s === 'false') return s === 'true';
  if (/^-?(0|[1-9]\d*)(\.\d+)?$/.test(s)) return Number(s);
  return s;
};

export const readYAML = (text: string): Value => {
  const lines = text.split(/\r?\n/);
  const anchors = new Map<string, Value>();
  let at = 0; // the line read next

  const fail = (what: string, line = at): never => {
    throw new Error(`YAML line ${line + 1}: ${what}: ${(lines[line] ?? '').trim().slice(0, 80)}`);
  };
  const indentOf = (l: string) => l.length - l.trimStart().length;
  const skip = () => {
    while (at < lines.length && /^\s*(#.*)?$/.test(lines[at])) at++;
  };

  /** A quoted scalar that starts at i of s: its text and where it ends; more lines are read as needed. */
  const quoted = (s: string, i: number): { value: string; s: string; i: number } => {
    const q = s[i++];
    let out = '';
    for (;;) {
      if (i >= s.length) {
        if (at >= lines.length) fail('a quote does not close');
        out = `${out.trimEnd()} `;
        s = lines[at++].trimStart();
        i = 0;
        continue;
      }
      const c = s[i++];
      if (c === q) {
        if (q === "'" && s[i] === "'") {
          out += "'";
          i++;
          continue;
        }
        return { value: out, s, i };
      }
      if (c === '\\' && q === '"') {
        const e = s[i++];
        const plain: Record<string, string> = { n: '\n', t: '\t', r: '\r', '"': '"', '\\': '\\', '/': '/', '0': '\0', ' ': ' ' };
        if (e in plain) out += plain[e];
        else if (e === 'u' || e === 'x') {
          const n = e === 'u' ? 4 : 2;
          out += String.fromCharCode(parseInt(s.slice(i, i + n), 16));
          i += n;
        } else fail(`the escape \\${e}`, at - 1);
      } else out += c;
    }
  };

  /** A flow collection or a scalar inside one; s is the line it is on. */
  const flow = (s: string, i: number): { value: Value; s: string; i: number } => {
    const space = () => {
      for (;;) {
        while (s[i] === ' ') i++;
        if (i < s.length && s[i] !== '#') return;
        if (at >= lines.length) fail('a bracket does not close');
        s = lines[at++];
        i = 0;
      }
    };
    space();
    if (s[i] === '[') {
      const list: Value[] = [];
      i++;
      for (space(); s[i] !== ']'; space()) {
        const item = flow(s, i);
        ({ s, i } = item);
        list.push(item.value);
        space();
        if (s[i] === ',') i++;
        else if (s[i] !== ']') fail('a comma or ] is missing', at - 1);
      }
      return { value: list, s, i: i + 1 };
    }
    if (s[i] === '{') {
      const map: { [key: string]: Value } = {};
      i++;
      for (space(); s[i] !== '}'; space()) {
        let key: string;
        if (s[i] === '"' || s[i] === "'") {
          const k = quoted(s, i);
          ({ s, i } = k);
          key = k.value;
        } else {
          const m = /^[^:,{}[\]]+/.exec(s.slice(i)) ?? fail('a key is missing', at - 1);
          key = m![0].trim();
          i += m![0].length;
        }
        if (key in map) fail(`${key} is there twice`, at - 1);
        if (s[i] !== ':') { // a key alone, as YAML has it: what follows the comma of a text without quotes
          map[key] = null;
          if (s[i] === ',') i++;
          else if (s[i] !== '}') fail('a comma or } is missing', at - 1);
          continue;
        }
        i++;
        const item = flow(s, i);
        ({ s, i } = item);
        map[key] = item.value;
        space();
        if (s[i] === ',') i++;
        else if (s[i] !== '}') fail('a comma or } is missing', at - 1);
      }
      return { value: map, s, i: i + 1 };
    }
    if (s[i] === '"' || s[i] === "'") return quoted(s, i);
    // plain: to the next comma or bracket, or a colon and a space
    let out = '';
    for (;;) {
      const m = /^(?:[^,[\]{}:#]|:(?=\S)|(?<=\S)#)*/.exec(s.slice(i))!;
      out += m[0];
      i += m[0].length;
      if (i < s.length) break;
      if (at >= lines.length) fail('a bracket does not close');
      out = `${out.trimEnd()} `;
      s = lines[at++].trimStart();
      i = 0;
    }
    if (/^[&*!|>%@`]/.test(out)) fail('not read inside brackets', at - 1);
    return { value: scalar(out.trim()), s, i };
  };

  /** Folded or literal text under a key indented by outer. */
  const block = (style: string, outer: number): string => {
    const own: string[] = [];
    let indent = -1;
    while (at < lines.length) {
      const l = lines[at];
      if (l.trim() !== '') {
        if (indentOf(l) <= outer) break;
        if (indent < 0) indent = indentOf(l);
        if (indentOf(l) < indent) fail('text indented less than its first line');
      }
      own.push(l.slice(Math.max(indent, 0)));
      at++;
    }
    while (own.length && own[own.length - 1].trim() === '') own.pop();
    if (own.some((l) => style[0] === '>' && /^\s/.test(l))) fail('folded text with lines of their own');
    const text = style[0] === '|' ? own.join('\n') : own.join('\n').replace(/([^\n])\n(?!\n)/g, '$1 ').replace(/\n\n/g, '\n').replace(/\n +/g, '\n');
    return style.endsWith('-') ? text : `${text}\n`;
  };

  /** What stands after a key or a dash on its line, or below it. */
  const value = (rest: string, outer: number): Value => {
    const anchor = /^&(\w+)(?:\s+|$)/.exec(rest);
    if (anchor) {
      const v = value(rest.slice(anchor[0].length), outer);
      anchors.set(anchor[1], v);
      return v;
    }
    const alias = /^\*(\w+)\s*$/.exec(rest);
    if (alias) return anchors.has(alias[1]) ? anchors.get(alias[1])! : fail(`no anchor ${alias[1]}`, at - 1);
    if (rest === '' || rest.startsWith('#')) {
      skip();
      const next = at < lines.length ? indentOf(lines[at]) : -1;
      if (next > outer || (next === outer && /^\s*- /.test(lines[at]))) return node(next);
      return null;
    }
    if (/^[|>]-?$/.test(rest)) return block(rest, outer);
    if (/^[[{"']/.test(rest)) {
      const item = flow(rest, 0);
      if (!/^\s*(#.*)?$/.test(item.s.slice(item.i))) fail('text after a value', at - 1);
      return item.value;
    }
    if (/^[&*!|>%@`]/.test(rest)) fail('not read', at - 1);
    let out = rest.replace(/\s+#.*$/, '');
    while (at < lines.length && lines[at].trim() !== '' && indentOf(lines[at]) > outer) out += ` ${lines[at++].trim()}`;
    if (/: /.test(out)) fail('a plain text with a colon', at - 1);
    return scalar(out.trim());
  };

  /** The collection whose lines are indented by indent. */
  const node = (indent: number): Value => {
    const here = () => {
      skip();
      if (at >= lines.length || indentOf(lines[at]) < indent) return false;
      if (indentOf(lines[at]) > indent) fail('indented more than its neighbours');
      return true;
    };
    if (/^\s*-(\s|$)/.test(lines[at])) {
      const list: Value[] = [];
      while (here() && /^\s*-(\s|$)/.test(lines[at])) {
        const l = lines[at];
        const rest = l.slice(indent + 1).trimStart();
        if (KEY.test(rest) && !/^[[{]/.test(rest)) {
          const inner = l.length - rest.length;
          lines[at] = ' '.repeat(inner) + rest;
          list.push(node(inner));
        } else {
          at++;
          list.push(value(rest, indent));
        }
      }
      return list;
    }
    const map: { [key: string]: Value } = {};
    while (here()) {
      const l = lines[at].slice(indent);
      const m = KEY.exec(l) ?? fail('neither a key nor an item');
      const raw = m![1];
      const key = raw[0] === '"' ? (JSON.parse(raw) as string) : raw[0] === "'" ? raw.slice(1, -1).replace(/''/g, "'") : raw.trim();
      if (key in map) fail(`${key} is there twice`);
      at++;
      map[key] = value(l.slice(m![0].length).trim(), indent);
    }
    return map;
  };

  skip();
  if (at >= lines.length) return null;
  const out = node(indentOf(lines[at]));
  skip();
  return at < lines.length ? fail('text after the end') : out;
};

const sample = `
# a comment
plain: some text # and a comment
number: 3
quoted: "a: \\"b\\", c \\u2026"
single: 'it''s'
long: a plain text
  over two lines
folded: >-
  one
  two

  three
literal: |
  one
    two
"200": {a: [1, "2", x y], "b": {c: true}, d: it's, e: http://x/y, alone}
over: [a, b,
  c]
list:
  - {name: a}
  - name: b
    of: &of
      - x
  - plain
same: *of
none:
empty: {}
`;

const read = {
  plain: 'some text', number: 3, quoted: 'a: "b", c …', single: "it's", long: 'a plain text over two lines', folded: 'one two\nthree',
  literal: 'one\n  two\n', '200': { a: [1, '2', 'x y'], b: { c: true }, d: "it's", e: 'http://x/y', alone: null }, over: ['a', 'b', 'c'],
  list: [{ name: 'a' }, { name: 'b', of: ['x'] }, 'plain'], same: ['x'], none: null, empty: {},
};

/** What the reader gets wrong of what it must read or refuse; empty when nothing. */
export const checkYAML = (): string[] => {
  const problems: string[] = [];
  try {
    const got = JSON.stringify(sort(readYAML(sample)));
    if (got !== JSON.stringify(sort(read))) problems.push(`the YAML reader reads its sample wrongly: ${got}`);
  } catch (e) {
    problems.push(`the YAML reader cannot read its sample: ${(e as Error).message}`);
  }
  for (const bad of ['a: [1, 2', 'a: {b: 1', 'a: "x', 'a: 1\na: 2', 'a: b: c', 'a: 1\n   b: 2', 'a: *none', 'a: !!set x', 'a: [1 2] 3']) {
    try {
      readYAML(bad);
    } catch {
      continue;
    }
    problems.push(`the YAML reader takes ${JSON.stringify(bad)}`);
  }
  return problems;
};

const sort = (v: Value): Value =>
  Array.isArray(v)
    ? v.map(sort)
    : v && typeof v === 'object'
      ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1)).map(([k, x]) => [k, sort(x)]))
      : v;
