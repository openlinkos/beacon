// The reference pages and the code. The routes, tools and commands on them are read from the code when the site is
// built (./reference), so what is checked here is what people write: that every page and list has its place on both
// languages' pages, and that the tables name every setting, monitor field, metric and alert the code has.
// `vitepress build` fails otherwise, naming what is missing. searchText gives the search the generated parts too.

import { readdirSync } from 'node:fs';
import { details, gatewayRoutes, routes, type Field } from './reference/api.ts';
import { commands, flagNames } from './reference/cli.ts';
import { tools } from './reference/mcp.ts';
import { chinese, goFiles, read } from './reference/repo.ts';
import { checkYAML } from './reference/yaml.ts';

type Node = { key: string; type?: string; fields?: Node[] };

/** internal/config's structs by name, with the keys of their fields; an inline struct holds its own. */
const configStructs = (): Map<string, Node[]> => {
  const structs = new Map<string, Node[]>();
  for (const src of goFiles('internal/config')) {
    for (const m of src.matchAll(/^type (\w+) struct\s*\{\s*\}$/gm)) structs.set(m[1], []);
    for (const m of src.matchAll(/^type (\w+) struct \{([\s\S]*?)\n\}/gm)) {
      const fields: Node[] = [];
      const stack = [fields];
      for (const line of m[2].split('\n')) {
        const l = line.replace(/\/\/.*$/, '').trim();
        const close = /^\} `(?:json|yaml):"([^",]+)[^"]*"`$/.exec(l);
        const field = /^\w+\s+(\S+)\s+`(?:json|yaml):"([^",]+)[^"]*"`/.exec(l);
        const top = stack[stack.length - 1];
        if (/^\w+ struct \{$/.test(l)) {
          const inner: Node = { key: '', fields: [] };
          top.push(inner);
          stack.push(inner.fields!);
        } else if (close) {
          stack.pop();
          stack[stack.length - 1].at(-1)!.key = close[1];
        } else if (field) top.push({ key: field[2], type: field[1] });
      }
      structs.set(m[1], fields);
    }
  }
  return structs;
};

/** What Beacon keeps with the settings and shows in no answer (Manager.viewLocked). */
const kept = ['agents.saved_cred'];

/** Every setting as a dotted path. A list's settings are its entry's, and a severity's stand under each severity. */
const configKeys = (): string[] => {
  const structs = configStructs();
  const severities = [...(/var Severities = \[\]string\{([^}]*)\}/.exec(read('internal/config/config.go'))?.[1] ?? '').matchAll(/"([a-z]+)"/g)].map((m) => m[1]);
  const walk = (fields: Node[], prefix: string): string[] =>
    fields.flatMap((f) => {
      if (f.key === '-') return [];
      if (f.fields) return walk(f.fields, `${prefix}${f.key}.`);
      const inner = structs.get((f.type ?? '').replace(/^(?:\*|\[\]|map\[\w+\])+/, ''));
      if (inner && !inner.length) return []; // a setting that is gone
      if (!inner) return [prefix + f.key];
      return f.type!.startsWith('map[') ? severities.flatMap((s) => walk(inner, `${prefix}${f.key}.${s}.`)) : walk(inner, `${prefix}${f.key}.`);
    });
  return walk(structs.get('Config') ?? [], '').filter((k) => !kept.includes(k));
};

/** The secrets the settings' sections take. */
const secretKeys = (): string[] =>
  [...read('internal/api/settings_sections.go').matchAll(/secrets:\s*\[\]string\{([^}]*)\}/g)].flatMap((m) => [...m[1].matchAll(/"([a-z0-9_]+)"/g)].map((k) => k[1]));

/** The metrics that Beacon and its probes write. */
const metricNames = (): string[] => {
  const others = /^beacon_probe_observed_|^probe_now$/; // a query's own names, and a tool
  const dirs = ['internal/bridge', 'internal/gateway', 'internal/router', 'internal/metrics', 'internal/probe', 'internal/agent', 'internal/hostmetrics', 'internal/monitors', 'internal/monitor', 'internal/server', 'internal/inventory', 'cmd/beacon'];
  const names = dirs.flatMap(goFiles).flatMap((src) => [...src.matchAll(/["`]((?:beacon|probe)_[a-z0-9_]*[a-z0-9])(?=["`{ ])/g)].map((m) => m[1]));
  return [...new Set(names)].filter((n) => !others.test(n)).sort();
};

/** The alerts that Beacon judges itself, and those of the rules that it ships. */
const alertNames = (): string[] => [
  ...['internal/monitor/eval.go', 'internal/watch/watch.go', 'internal/watch/machines.go', 'internal/secevents/detect.go'].flatMap((f) => [...read(f).matchAll(/^(?:\t|const )Alert\w+ *= "(\w+)"$/gm)].map((m) => m[1])),
  ...readdirSync(new URL('../../deploy/rules', import.meta.url))
    .filter((f) => f.endsWith('.yml'))
    .flatMap((f) => [...read(`deploy/rules/${f}`).matchAll(/- alert: (\w+)/g)].map((m) => m[1])),
];

/** A page's part under the heading of an id, down to the next heading of the same level or above. */
const part = (text: string, id: string): string => {
  const m = new RegExp(`^(#+) .*\\{#${id}\\}$`, 'm').exec(text);
  if (!m) return '';
  const rest = text.slice(m.index + m[0].length);
  const end = new RegExp(`^#{1,${m[1].length}} `, 'm').exec(rest.replace(/^```[\s\S]*?^```/gm, (code) => ' '.repeat(code.length)));
  return end ? rest.slice(0, end.index) : rest;
};

/** What the reference pages lack, one line each; empty when they are complete. */
export const checkReference = (): string[] => {
  const problems = checkYAML();
  const types = details().types;
  const texts = new Map<string, string>();
  const page = (file: string): string => {
    if (!texts.has(file)) texts.set(file, read(file).replace(/<!--[\s\S]*?-->/g, ''));
    return texts.get(file)!;
  };
  for (const lang of ['', 'zh/']) {
    const lacks = (name: string, what: string, items: string[], has: (text: string, item: string) => boolean): void => {
      const file = `docs/${lang}reference/${name}.md`;
      if (!items.length) problems.push(`docs/.vitepress/reference.ts found no ${what} in the code`);
      const missing = [...new Set(items)].filter((i) => !has(page(file), i));
      if (missing.length) problems.push(`${file} lacks ${what}: ${missing.join(', ')}`);
    };
    const code = (text: string, item: string): boolean => text.includes(`\`${item}\``);
    const once = (text: string, item: string): boolean => text.split(item).length === 2;

    lacks('api', 'pages of routes', Object.keys(routes()), (t, i) => once(t, `<ApiRoutes name="${i}">`) && [...t.matchAll(/<ApiPart of="([^"]*)">/g)].filter((m) => m[1].split(' ').includes(i)).length === 1);
    lacks('api', 'lists', ['<ApiFilter />', '<ApiErrors />', '<AuditActions />'], once);
    lacks('api', "the gateway's routes", gatewayRoutes(), code);

    const { areas, prompts } = tools();
    lacks('mcp', 'areas', Object.keys(areas), (t, i) => once(t, `<McpTools area="${i}" />`));
    lacks('mcp', 'prompts', prompts.map((p) => p.name), (t, i) => once(t, `<template #${i}>`));

    const groups = commands();
    lacks('cli', 'the help of', Object.keys(groups), (t, i) => [...t.matchAll(/<CliHelp of="([^"]*)" \/>/g)].filter((m) => m[1].split(' ').includes(i)).length === 1 || i === 'serve');
    lacks('cli', 'commands', Object.values(groups).flat().map((c) => c.name), (t, i) => t.includes(`\`beacon ${i}`) || part(t, i) !== '');
    lacks('cli', 'flags', flagNames('internal/config', 'cmd/beacon-probe').map((f) => `-${f}`), code);
    lacks('webhooks', 'flags of beacon-oncall', flagNames('cmd/beacon-oncall').map((f) => `-${f}`), (t, i) => code(t + page(`docs/${lang}reference/cli.md`), i));

    lacks('config', 'settings', configKeys(), code);
    lacks('config', 'secrets', secretKeys(), (t, i) => (i === 'agent_secrets' ? t.includes('`secrets.agent_secrets.') : i === 'rules_token' || code(t, `secrets.${i}`)));

    const monitor = types.Monitor;
    const list = monitor.find((f) => f.name === 'type')?.values ?? [];
    lacks('monitors', 'types', list, (t, i) => part(t, i) !== '');
    const row = (text: string, name: string): string => text.split('\n').find((l) => l.startsWith(`| \`${name}\` |`)) ?? '';
    const leaves = (fields: Field[], prefix: string): (Field & { path: string })[] =>
      fields.flatMap((f) => {
        const inner = f.fields ?? (f.ref ? types[f.ref] : undefined);
        return inner && f.name !== 'machine' && f.name !== 'tags' ? leaves(inner, `${prefix}${f.name}.`) : [{ ...f, path: prefix + f.name }];
      });
    const text = page(`docs/${lang}reference/monitors.md`);
    for (const f of monitor) {
      const own = list.includes(f.name);
      const inner = f.fields ?? (f.ref ? types[f.ref] : undefined);
      const where = part(text, own ? f.name : 'common');
      for (const leaf of own && inner ? leaves(inner, '') : leaves([f], '')) {
        const line = row(where, leaf.path);
        const at = `docs/${lang}reference/monitors.md, ${own ? f.name : 'common'}`;
        if (!line) problems.push(`${at} lacks the field ${leaf.path}`);
        else {
          const values = leaf.name === 'type' ? [] : (leaf.values ?? []).filter((v) => !/^(?:"")?$/.test(String(v)) && !code(line, String(v)));
          const limits = leaf.range?.of === 'number' ? [leaf.range.min, leaf.range.max].filter((n) => n !== undefined && n !== 0 && !line.includes(String(n))) : [];
          if (values.length || limits.length) problems.push(`${at}: ${leaf.path} lacks ${[...values, ...limits].join(', ')}`);
        }
      }
    }

    lacks('metrics', 'metrics', metricNames(), (t, i) => new RegExp(`\`${i}[\`{]`).test(t));
    lacks('metrics', 'alerts', alertNames(), code);
  }

  // the names on the Chinese page are the console's for those on the English one
  const labels = (file: string): Map<string, string> => new Map([...page(file).matchAll(/^\| \*\*(.+?)\*\*<br>`([^`]+)`/gm)].map((m) => [m[2], m[1]]));
  const zh = labels('docs/zh/reference/config.md');
  for (const [key, label] of labels('docs/reference/config.md')) {
    if (zh.get(key) !== chinese(label)) problems.push(`docs/zh/reference/config.md calls ${key} ${zh.get(key)}, and the console ${chinese(label)}`);
  }
  return problems;
};

const escape = (s: string): string => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const entry = (id: string, title: string, text: string): string => `<h4 id="${id}">${escape(title)} <a class="header-anchor" href="#${id}">#</a></h4><p>${escape(text)}</p>\n`;

/**
 * The text of a page for the local search: its Markdown as it is shown, with a heading for each route, tool and
 * group of commands that the components draw, so that a result leads to its line. It takes the place of
 * themeConfig.search.options._render.
 */
export const searchText = (
  src: string,
  env: { relativePath?: string; frontmatter?: Record<string, unknown> },
  md: { render: (src: string, env: unknown) => string },
): string => {
  const html = md.render(src, env);
  if (env.frontmatter?.search === false) return '';
  const zh = env.relativePath?.startsWith('zh/') ?? false;
  if (!/^(?:zh\/)?reference\/(?:api|mcp|cli)\.md$/.test(env.relativePath ?? '')) return html;
  const all = routes();
  const { areas } = tools();
  const groups = commands();
  return html
    .replace(/<ApiRoutes name="([^"]+)">([\s\S]*?)<\/ApiRoutes>/g, (_, name: string, inner: string) => inner + all[name].map((r) => entry(r.id, `${r.method} ${r.path}`, r.summary)).join(''))
    .replace(/<McpTools area="([^"]+)"\s*\/>/g, (_, area: string) => areas[area].map((t) => entry(t.name, t.name, zh ? t.summary.zh : t.summary.en)).join(''))
    .replace(/<CliHelp of="([^"]+)"\s*\/>/g, (_, of: string) =>
      `<p>${escape(of.split(' ').flatMap((g) => groups[g] ?? []).flatMap((c) => [...c.forms, ...(c.flags ?? []).map((f) => `-${f.name} ${f.text}`)]).join(' '))}</p>`);
};
