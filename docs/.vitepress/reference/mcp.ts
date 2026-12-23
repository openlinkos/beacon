// The MCP tools as a client lists them (mcp.json, which TestToolReference in internal/mcpserver writes and keeps in
// step) with the console's line for each, for the page reference/mcp.

import { read, words, type Words } from './repo.ts';
import type { Field } from './api.ts';

export type Tool = { name: string; summary: Words; access: string; rest: string; scopes: string[]; text: string; fields: Field[] };

export type Prompt = { name: string; text: string; fields: Field[] };

type Schema = { type?: string | string[]; description?: string; properties?: Record<string, Schema>; required?: string[]; items?: Schema; additionalProperties?: Schema | boolean; minimum?: number; maximum?: number };

const known = ['type', 'description', 'properties', 'required', 'items', 'additionalProperties', 'minimum', 'maximum'];

const fieldsOf = (s: Schema): Field[] =>
  Object.entries(s.properties ?? {})
    .map(([name, p]) => {
      const strange = Object.keys(p).filter((k) => !known.includes(k));
      if (strange.length) throw new Error(`docs/.vitepress/reference/mcp.ts does not show ${strange.join(', ')} of ${name}`);
      const { type, inner } = typeOf(p);
      return {
        name,
        type,
        ...(s.required?.includes(name) ? { required: true } : {}),
        ...(p.description ? { text: p.description } : {}),
        ...(p.minimum !== undefined || p.maximum !== undefined ? { range: { of: 'number' as const, min: p.minimum, max: p.maximum } } : {}),
        ...(inner ? { fields: inner } : {}),
      };
    })
    .sort((a, b) => Number(Boolean(b.required)) - Number(Boolean(a.required)));

const typeOf = (p: Schema): { type: string; inner?: Field[] } => {
  const type = (Array.isArray(p.type) ? p.type : [p.type ?? 'any']).filter((t) => t !== 'null').join(' | ');
  if (type === 'array' && p.items) {
    const of = typeOf(p.items);
    return { type: `${of.type}[]`, inner: of.inner };
  }
  if (type === 'object' && typeof p.additionalProperties === 'object') return { type: `map of ${typeOf(p.additionalProperties).type}` };
  return { type, ...(p.properties ? { inner: fieldsOf(p) } : {}) };
};

/** The tools by their area, in the console's order, and the prompts. */
export const tools = (): { areas: Record<string, Tool[]>; prompts: Prompt[] } => {
  const listed = JSON.parse(read('docs/.vitepress/reference/mcp.json')) as {
    tools: { name: string; description: string; meta: { access: string; domain: string; rest: string; scopes?: string[] }; input: Schema }[];
    prompts: { name: string; description: string; arguments: { name: string; description: string; required?: boolean }[] }[];
  };
  const console = read('frontend/src/areas/platform/connect.tsx');
  const areas: Record<string, Tool[]> = {};
  const order = [...console.matchAll(/(?:name: |machine\()'(\w+)', (?:rest: )?'[A-Z]+ [^\n]*?msg\((?:'((?:[^'\\]|\\.)*)'|"((?:[^"\\]|\\.)*)")\)/g)];
  for (const [, name, single, double] of order) {
    const tool = listed.tools.find((t) => t.name === name);
    if (!tool) throw new Error(`the console lists ${name}, which docs/.vitepress/reference/mcp.json does not have`);
    (areas[tool.meta.domain] ??= []).push({
      name,
      summary: words((single ?? double).replace(/\\(.)/g, '$1')),
      access: tool.meta.access,
      rest: tool.meta.rest,
      scopes: tool.meta.scopes ?? [],
      text: tool.description,
      fields: fieldsOf(tool.input),
    });
  }
  for (const t of listed.tools) if (!order.some((o) => o[1] === t.name)) throw new Error(`the console has no line for the tool ${t.name}`);
  return {
    areas,
    prompts: listed.prompts.map((p) => ({ name: p.name, text: p.description, fields: p.arguments.map((a) => ({ name: a.name, type: 'string', required: a.required, text: a.description })) })),
  };
};
