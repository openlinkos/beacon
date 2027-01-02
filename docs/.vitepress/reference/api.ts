// The REST API as internal/api/openapi.yaml describes it, for the page reference/api: the routes by the console's
// pages, the details of each, and the error codes with their status and words.

import { goFiles, messages, read, type Words } from './repo.ts';
import { readYAML, type Value } from './yaml.ts';

type Node = { [key: string]: Value };

/** A field of a request or an answer. */
export type Field = {
  name: string;
  type: string;
  required?: boolean;
  text?: string;
  /** what it may be */
  values?: string[];
  default?: string;
  /** the least and the most, of a number, a text's characters or a list's items */
  range?: { of: 'number' | 'text' | 'list'; min?: number; max?: number };
  example?: string;
  fields?: Field[];
  /** the shared type that has its fields */
  ref?: string;
};

export type Body = { type: string; fields?: Field[]; ref?: string; example?: string; text?: string };

export type Route = { id: string; method: string; path: string; summary: string; deprecated?: boolean };

export type Detail = {
  text?: string;
  /** the scopes, one of which it needs, when the description names them first */
  scopes?: string[];
  /** more about who may, after the scopes */
  who?: string;
  /** without a token: none is needed, or only the console's session or the extension's credential will do */
  by?: 'nobody' | 'console' | 'device';
  parameters?: (Field & { in: string })[];
  body?: Body & { required?: boolean };
  answers: (Body & { status: string })[];
  errors: string[];
};

/** The pages of the console, and the routes that belong to each: the first that fits. */
const pages: [string, RegExp][] = [
  ['overview', /^\/(overview|setup)$/],
  ['status-pages', /^\/(status\/|config\/status_pages)/],
  ['maintenance', /^\/maintenance/],
  ['monitors', /^\/(monitors|tags|probe-now)/],
  ['self-healing', /^\/(healing-rules|agent-hooks|alerts\/\{id\}\/agent-runs)/],
  ['alert-rules', /^\/alert-rules/],
  ['metric-queries', /^\/metrics\//],
  ['silences', /^\/silences/],
  ['inhibit-rules', /^\/inhibit-rules/],
  ['alerts', /^\/alerts/],
  ['notification-rules', /^\/(notification-rules|settings\/(alerting\/test|rules-token))/],
  ['notification-channels', /^\/notification-channels/],
  ['probe-locations', /^\/(config\/locations|enrolments)/],
  ['docker-hosts', /^\/config\/docker_hosts/],
  ['security-events', /^\/security-events/],
  ['clusters', /^\/kubernetes/],
  ['databases', /^\/databases/],
  ['connection-tokens', /^\/connection-tokens/],
  ['collectors', /^\/(collection|machines\/collectors|machines\/\{name\}\/(collector|collection)|machine-groups\/\{id\}\/collection)/],
  ['machines', /^\/(machines|machine-groups)/],
  ['jobs', /^\/(jobs|job-schedules)/],
  ['sessions', /^\/(sessions|shared-sessions|share-links)/],
  ['command-records', /^\/commands/],
  ['file-transfers', /^\/file-transfers/],
  ['access-requests', /^\/access-requests/],
  ['access-rules', /^\/(access-rules|access)/],
  ['ssh-access', /^\/ssh(\/|$)/],
  ['collections', /^\/vault\/(collections|grants)/],
  ['send', /^\/vault\/sends/],
  ['generator', /^\/vault\/generate/],
  ['reports', /^\/vault\/reports/],
  ['emergency-access', /^\/vault\/emergency-access/],
  ['import', /^\/vault\/(import|export)/],
  ['items', /^\/vault/],
  ['people', /^\/(users|invitations|links)/],
  ['groups', /^\/groups/],
  ['agents', /^\/agents/],
  ['input-requests', /^\/inputs/],
  ['tokens', /^\/tokens?(\/|$)/],
  ['audit-log', /^\/audit/],
  ['sign-ins', /^\/sign-ins/],
  ['changes', /^\/(changes|config)/],
  ['settings', /^\/settings/],
  ['sign-in', /^\/sign-(in|out)/],
  ['account', /^\/(me|ssh-keys|i18n)/],
  ['browser-extensions', /^\/devices/],
  ['description', /^\/openapi\.yaml/],
];

/** The page a route belongs to. */
const pageOf = (path: string): string | undefined => pages.find(([, re]) => re.test(path))?.[0];

const methods = ['get', 'post', 'put', 'patch', 'delete'];

let parsed: { doc: Node; base: string } | undefined;
const spec = () => {
  if (!parsed) {
    const doc = readYAML(read('internal/api/openapi.yaml')) as Node;
    parsed = { doc, base: ((doc.servers as Node[])[0].url as string) ?? '' };
  }
  return parsed;
};

const at = (ref: string): Node =>
  ref
    .replace(/^#\//, '')
    .split('/')
    .reduce((node, key) => {
      const next = node[key.replace(/~1/g, '/')];
      if (!next) throw new Error(`openapi.yaml has no ${ref}`);
      return next as Node;
    }, spec().doc);

/** A node, or what it refers to. */
const resolve = (node: Node): Node => (typeof node.$ref === 'string' ? { ...at(node.$ref), ...without(node, '$ref') } : node);

const without = (node: Node, ...keys: string[]): Node => Object.fromEntries(Object.entries(node).filter(([k]) => !keys.includes(k)));

/** A description. One written without quotes ends at its first comma, and YAML reads the rest as keys: they are put back. */
const textOf = (node: Node): string | undefined => {
  if (typeof node.description !== 'string') return undefined;
  const keys = Object.keys(node);
  const rest = keys.slice(keys.indexOf('description') + 1).filter((k) => node[k] === null);
  return [node.description, ...rest].join(', ').trim();
};

const nameOf = (ref: string): string => ref.slice(ref.lastIndexOf('/') + 1);

const isObject = (s: Node): boolean => Boolean(s.properties || s.allOf || s.oneOf);

/** The properties of a schema and those it is made of. */
const propertiesOf = (s: Node): { properties: Node; required: string[] } => {
  const properties: Node = { ...((s.properties as Node) ?? {}) };
  const required = [...((s.required as string[]) ?? [])];
  for (const part of [...((s.allOf as Node[]) ?? []), ...((s.oneOf as Node[]) ?? [])]) {
    const more = propertiesOf(resolve(part));
    Object.assign(properties, more.properties);
    if (s.allOf) required.push(...more.required);
  }
  return { properties, required };
};

/** The shared types used so far, which the page needs the fields of. */
const used = new Set<string>();

const typeOf = (node: Node): { type: string; ref?: string; fields?: Field[]; values?: string[] } => {
  const s = resolve(node);
  if (isObject(s)) {
    if (typeof node.$ref === 'string') {
      used.add(nameOf(node.$ref));
      return { type: 'object', ref: nameOf(node.$ref) };
    }
    return { type: 'object', fields: fieldsOf(s) };
  }
  const names = (Array.isArray(s.type) ? s.type : [s.type ?? (s.enum ? 'string' : 'any')]).filter((t) => t !== null).map(String);
  const type = names.filter((t) => t !== 'null').join(' | ') || 'any';
  if (type === 'array') {
    const of = s.items ? typeOf(s.items as Node) : { type: 'any' };
    return { ...of, type: `${of.type}[]` };
  }
  if (type === 'object' && s.additionalProperties && typeof s.additionalProperties === 'object') {
    const of = typeOf(s.additionalProperties as Node);
    return { ...of, type: `map of ${of.type}` };
  }
  return { type: s.format && type === 'string' ? `${s.format}` : type, values: (s.enum as Value[] | undefined)?.map((v) => (v === '' ? '""' : String(v))) };
};

const plain = (v: Value | undefined): string | undefined => (v === undefined || v === null ? undefined : typeof v === 'string' ? v : JSON.stringify(v));

const rangeOf = (s: Node): Field['range'] => {
  const range = (of: 'number' | 'text' | 'list', min: Value | undefined, max: Value | undefined) =>
    typeof min === 'number' || typeof max === 'number' ? { of, ...(typeof min === 'number' ? { min } : {}), ...(typeof max === 'number' ? { max } : {}) } : undefined;
  return range('number', s.minimum, s.maximum) ?? range('text', s.minLength, s.maxLength) ?? range('list', s.minItems, s.maxItems);
};

const clean = <T extends object>(o: T): T => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== '' && v !== false)) as T;

const field = (name: string, node: Node, required: boolean): Field => {
  const s = resolve(node);
  return clean({
    name,
    ...typeOf(node),
    required,
    text: textOf(node) ?? textOf(s),
    default: plain(s.default),
    range: rangeOf(s),
    example: plain((s.examples as Value[] | undefined)?.[0]),
  });
};

const fieldsOf = (s: Node): Field[] => {
  const { properties, required } = propertiesOf(s);
  return Object.entries(properties).map(([name, node]) => field(name, node as Node, required.includes(name)));
};

const bodyOf = (content: Node | undefined): Body | undefined => {
  const first = Object.entries(content ?? {})[0];
  if (!first) return undefined;
  const [type, node] = first as [string, Node];
  const schema = node.schema as Node | undefined;
  if (type !== 'application/json' || !schema) return { type };
  const of = typeOf(schema);
  return clean({ type: of.type === 'object' ? type : `${type}, ${of.type}`, fields: of.fields, ref: of.ref });
};

let codes: string[] | undefined;
/** The codes openapi.yaml lists. */
const specCodes = (): string[] => {
  codes ??= (((at('#/components/schemas/Error').properties as Node).code as Node).enum as string[]) ?? [];
  if (!codes.length) throw new Error('openapi.yaml lists no error codes');
  return codes;
};

const detail = (o: Node): Detail => {
  let text = (textOf(o) ?? '').trim();
  const d: Detail = { answers: [], errors: specCodes().filter((c) => new RegExp(`(?<![\\w.])${c.replace('.', '\\.')}(?![\\w])`).test(text)) };
  const scope = /^Scopes?:? ([a-z]+:[a-z]+(?:(?:,? or |,? and |, )[a-z]+:[a-z]+)*)/.exec(text);
  if (scope && !/ and /.test(scope[1])) {
    d.scopes = scope[1].split(/,? or |, /);
    const rest = text.slice(scope[0].length);
    if (/^\s*(\.|$)/.test(rest)) text = rest.replace(/^\s*\.?\s*/, '');
    else {
      const end = /[.](\s|$)/.exec(rest);
      d.who = rest.slice(0, end?.index ?? rest.length).replace(/^[\s,;:]+/, '');
      text = end ? rest.slice(end.index + 1).trim() : '';
    }
  }
  if (text) d.text = text;
  const security = o.security as Node[] | undefined;
  if (security) d.by = !security.length ? 'nobody' : security[0].console ? 'console' : 'device';
  const parameters = ((o.parameters as Node[]) ?? []).map(resolve).map((p) => {
    const f = field(p.name as string, p.schema as Node, p.required === true);
    return clean({ ...f, text: textOf(p) ?? f.text, in: p.in as string });
  });
  if (parameters.length) d.parameters = parameters;
  if (o.requestBody) {
    const b = resolve(o.requestBody as Node);
    const body = bodyOf(b.content as Node);
    if (body) d.body = clean({ ...body, required: b.required === true, text: textOf(b) });
  }
  for (const [status, r] of Object.entries(o.responses as Node)) {
    if (status === 'default') continue;
    const answer = resolve(r as Node);
    d.answers.push(clean({ status, ...(bodyOf(answer.content as Node) ?? { type: '' }), text: textOf(answer) }));
  }
  return d;
};

/** The address of a route on the page. */
const idOf = (method: string, path: string): string => `${method}${path.replace(/[{}]/g, '').replace(/[^a-z0-9]+/gi, '-')}`.replace(/-$/, '').toLowerCase();

const operations = (): { page: string; route: Route; node: Node }[] => {
  const { doc, base } = spec();
  const seen = new Set<string>();
  return Object.entries(doc.paths as Node).flatMap(([path, item]) => {
    const page = pageOf(path);
    if (!page) throw new Error(`docs/.vitepress/reference/api.ts puts ${path} on no page`);
    return Object.entries(item as Node).map(([method, node]) => {
      if (!methods.includes(method)) throw new Error(`openapi.yaml: ${path} has ${method}, which the reference does not read`);
      const o = node as Node;
      const id = idOf(method, path);
      if (seen.has(id)) throw new Error(`two routes have the id ${id}`);
      seen.add(id);
      return {
        page,
        node: o,
        route: clean({ id, method: method.toUpperCase(), path: base + path, summary: String(o.summary), deprecated: o.deprecated === true }),
      };
    });
  });
};

/** The routes of each page of the console, in the console's order of pages. */
export const routes = (): Record<string, Route[]> => {
  const out: Record<string, Route[]> = {};
  for (const { page, route } of operations()) (out[page] ??= []).push(route);
  for (const [page] of pages) if (!out[page]) throw new Error(`docs/.vitepress/reference/api.ts: no route is left for ${page}`);
  return out;
};

/** The details of every route, and the shared types their fields are of. */
export const details = (): { routes: Record<string, Detail>; types: Record<string, Field[]> } => {
  used.clear();
  const out = Object.fromEntries(operations().map(({ route, node }) => [route.id, detail(node)]));
  const types: Record<string, Field[]> = {};
  for (;;) {
    const next = [...used].find((name) => !types[name]);
    if (!next) break;
    types[next] = fieldsOf(at(`#/components/schemas/${next}`));
  }
  return { routes: out, types };
};

/** What the codes mean that the console has no words for, or says to a person at the screen and not to a program. */
const more: Record<string, Words> = {
  'access_request.held': { en: 'You have what you ask for already.', zh: '已经有申请的权限。' },
  'access_request.own': { en: 'You asked for it, or your owner did, so somebody else answers it.', zh: '申请由你或你的所有者提出，需要由其他人处理。' },
  'access_request.person_lacks': { en: "The agent's owner has not got it either. The owner asks for it first.", zh: 'Agent 的所有者也没有这项权限，需要所有者先申请。' },
  'access_request.refused': { en: 'The same was refused within 24 hours. The message has the note.', zh: '同样的申请 24 小时内被拒绝过，error 里有备注。' },
  'access_request.role': { en: 'Your role does not use this. Ask for a role that does first.', zh: '当前角色用不到这项权限，请先申请合适的角色。' },
  'access_request.sign_in': { en: 'The sign-in you ask with would not cover it. The message says how to sign in instead.', zh: '当前的登录方式用不上这项权限，error 会说明该怎样登录。' },
  'auth.required': { en: 'The request has no token.', zh: '没有提供令牌。' },
  'auth.invalid': { en: 'The token is unknown, expired or revoked.', zh: '令牌不存在、已过期或已撤销。' },
  'auth.scope': { en: 'The token lacks the scope of the route, or its owner’s role does not allow it. The message says how to ask for it.', zh: '令牌缺少接口需要的作用域，或所属成员的角色不允许。error 会说明怎样申请。' },
  bad_input: { en: 'The request is not what the route takes. The message says which part.', zh: '请求不符合接口要求，error 会说明是哪一处。' },
  upstream: { en: 'Something Beacon needs did not answer, such as VictoriaMetrics.', zh: 'Beacon 依赖的服务没有响应，例如 VictoriaMetrics。' },
  'config.invalid': { en: 'The configuration would not pass. The message says why.', zh: '配置未通过检查，error 会说明原因。' },
  'settings.invalid': { en: 'The settings would not pass. The message says why.', zh: '设置未通过检查，error 会说明原因。' },
  'settings.no_section': { en: 'No such section of the settings.', zh: '没有这一组设置。' },
  'settings.not_in_section': { en: 'The key belongs to another section.', zh: '这个键属于另一组设置。' },
  'agent_run.conflict': { en: 'Another outcome was reported for this run already.', zh: '这次运行已经上报过不同的结果。' },
  'agent_run.not_found': { en: 'No such call of a healing rule for this alert.', zh: '这个告警没有对应的一次回调。' },
  'alert.takeover_denied': { en: 'A person or an agent takes an alert over, not a token of its own. Leave takeover out.', zh: '独立的令牌不能接手告警，成员和 Agent 可以。请去掉 takeover。' },
  'alert.not_raised': { en: 'You raised no alert under this name, on this machine and with these labels, that still stands. Only an owner ends another\'s.', zh: '你没有以这个名称、机器和标签发出过仍在触发的告警。别人发出的告警只有所有者能结束。' },
  'alert.sender_full': { en: 'You have too many alerts firing. End some first.', zh: '你发出的告警仍在触发的已达上限，请先结束一些。' },
  'alerts.rate_limited': { en: 'You raised 30 alerts within an hour. Raise one alert for what belongs together.', zh: '你一小时内已发出 30 条告警。相关的问题请合并成一条告警。' },
  'auth.device_scope': { en: "The browser extension's credential reaches only the vault's logins.", zh: '浏览器扩展的凭据只能访问密码库的登录条目。' },
  'auth.forbidden': { en: 'A WebSocket must come from Beacon’s own pages.', zh: 'WebSocket 只能由 Beacon 自己的页面发起。' },
  'device.code_invalid': { en: 'The code expired, was used or does not match. Connect the extension again.', zh: '授权码已过期、已使用或不匹配，请重新连接扩展。' },
  'edit.ambiguous': { en: 'old_string occurs more than once. Give more of the text around it, or replace_all.', zh: 'old_string 出现了多次，请多给一些上下文，或使用 replace_all。' },
  'edit.no_match': { en: 'old_string is not in the file.', zh: '文件里没有 old_string。' },
  'input.not_secret_field': { en: 'The field can be read later, so it takes no secret. The message names the fields that do, or set "secret": false.', zh: '这个字段的内容以后可以读取，不能填写保密的值。error 会列出可用的字段，也可以设置 "secret": false。' },
  'input.ambiguous_key': { en: 'The body has a key twice, or written otherwise than the operation has it. Keep one, as in the reference.', zh: '请求内容里有重复的键，或键的写法与参考文档不一致。请只保留一个，并按参考文档书写。' },
  'input.destination_blank': { en: 'A person is asked for a secret and for where it goes. Write the address, the collection or the folder in the body yourself.', zh: '保密的值要发到哪里、存到哪里，不能也让成员填写。请在请求内容里直接写明地址、集合或文件夹。' },
  'input.failed': { en: 'Read with an input request: its call failed without a code of its own, or was a test that failed.', zh: '读取填写请求时返回：调用失败但没有错误码，或测试未通过。' },
  'input.interrupted': { en: 'Read with an input request: Beacon stopped during its call, which may have taken effect.', zh: '读取填写请求时返回：调用期间 Beacon 停止运行，调用可能已经生效。' },
  'input.too_many': { en: 'Your agent or token has 20 open input requests. Wait until some are answered.', zh: '这个 Agent 或令牌已有 20 个等待处理的填写请求，请等其中一些处理后再试。' },
  'kube.spdy': { en: 'exec and attach need kubectl 1.30 or later.', zh: 'exec 和 attach 需要 kubectl 1.30 或更新的版本。' },
  'secret.reflected': { en: 'A service gave this secret back, so whoever may not read it cannot use it in a request. Someone who manages the item can resume its use.', zh: '服务在响应里返回了这个密钥，无权查看的人已不能用在请求里。有条目管理权限的人可以恢复使用。' },
  'secret.too_short': { en: 'The secret has fewer than 8 characters. An agent, a token or anyone who may not see it cannot use it in a request.', zh: '密钥少于 8 个字符，Agent、令牌和其他无权查看的人不能用在请求里。' },
  'secret.too_weak': { en: 'The secret is easily guessed. Whoever may not read it cannot use it in a request until the item has a stronger one.', zh: '密钥太容易猜到，无权查看的人不能用在请求里，请换成更强的密钥。' },
  'secret.unsupported': { en: 'Secrets go into commands and files over SSH only, not to a Telnet device or a database.', zh: '密钥只能用在通过 SSH 执行的命令和写入的文件里，Telnet 设备和数据库不支持。' },
  'token.not_renewable': { en: 'This token is not renewed: enrol the machine again, or refresh the sign-in.', zh: '这个令牌不能续期：重新登记机器，或刷新登录。' },
  'token.not_yours': { en: 'A token renews only itself.', zh: '令牌只能为自己续期。' },
  'token.too_soon': { en: 'Renewed less than 24 hours ago.', zh: '24 小时内已经续期过。' },
  'vault.directory_off': { en: "The agent's owner does not show it the names of what they have. The message says how to ask for that.", zh: 'Agent 的所有者没有开放可见的名称，error 里有申请方法。' },
  // the gateway's, which machines meet
  'location.inactive': { en: 'The location is not in the configuration, or its server has expired.', zh: '配置里没有这个拨测节点，或它的服务器已到期。' },
  'import.too_large': { en: 'More than 200,000 samples or 64 MiB at once; 16 MiB for remote write; 100 samples from a job.', zh: '一次超过 20 万个样本或 64 MiB；remote write 超过 16 MiB；定时任务超过 100 个样本。' },
  'write.encoding': { en: 'Compress remote write with snappy.', zh: 'remote write 请用 snappy 压缩。' },
  'write.protocol': { en: 'Only version 1 of remote write is taken.', zh: '只支持 remote write 第 1 版。' },
  'heartbeat.unnamed': { en: 'The token names no push monitor.', zh: '这个令牌没有对应的推送监控项。' },
  'heartbeat.metric': { en: 'The token writes only its own heartbeat.', zh: '这个令牌只能上报自己的心跳。' },
  'alerts.too_many': { en: 'More than 120 posts in a minute.', zh: '一分钟内超过 120 次。' },
  'events.unnamed': { en: 'The token names no machine. Send with the machine\'s own token.', zh: '这个令牌没有对应的机器，请使用机器自己的令牌。' },
  'events.encoding': { en: 'Send events plain or compressed with gzip.', zh: '安全事件请直接发送，或用 gzip 压缩。' },
  'events.too_large': { en: 'More than 4 MiB once decompressed. Send less at once.', zh: '解压后超过 4 MiB，请分批发送。' },
  'events.too_many': { en: 'More than 5,000 events in one post. Send less at once.', zh: '一次超过 5000 个事件，请分批发送。' },
  'events.not_kept': { en: 'The events were not stored. Send them again.', zh: '安全事件没有保存，请重新发送。' },
  'alerts.not_kept': { en: 'The alerts were not stored. Send them again.', zh: '告警没有保存，请重新发送。' },
  'changes.too_many': { en: 'More than 60 events in a minute.', zh: '一分钟内超过 60 个事件。' },
  'request.not_found': { en: 'Nobody waits for this check any more.', zh: '这次立即检测已经结束。' },
  'screenshot.type': { en: 'A screenshot is a JPEG.', zh: '截图必须是 JPEG。' },
  'screenshot.too_large': { en: 'More than 1 MiB.', zh: '超过 1 MiB。' },
  'screenshot.too_many': { en: 'More than 30 in a minute.', zh: '一分钟内超过 30 张。' },
  'screenshot.not_checked': { en: 'This location does not check the monitor in a browser.', zh: '这个拨测节点没有用浏览器检测该监控项。' },
  'exercise.invalid_receipt': { en: 'The proof of the drill does not hold.', zh: '演练的凭证无效。' },
  'exercise.not_current': { en: 'The drill has ended.', zh: '演练已经结束。' },
  standby: { en: 'This instance is the standby. Send to the primary one.', zh: '这是备用实例，请发给主实例。' },
  not_found: { en: 'No such address.', zh: '没有这个地址。' },
};

/** The status of the codes whose handlers do not name the two together: those of a list's results, or of a call made
 * for somebody, have none. */
const statuses: Record<string, string> = {
  'access_request.held': '409',
  'access_request.person_lacks': '409',
  'access_request.role': '409',
  'alert.acknowledged': 'results',
  'alert.silenced': 'results',
  'collector.binary': 'results',
  'collector.busy': 'results',
  'collector.failed': 'results',
  'collector.no_root': 'results',
  'collector.probe_location': 'results',
  'collector.unsupported': 'results',
  'input.failed': 'results',
  'input.interrupted': 'results',
  'kube.exec_refused': '4xx, 502',
  'metrics.bad_query': '422',
  'metrics.too_large': '422',
  'metrics.unavailable': '502, 503, 504',
};

const names: Record<string, number> = {
  BadRequest: 400, Unauthorized: 401, Forbidden: 403, NotFound: 404, MethodNotAllowed: 405, Conflict: 409, Gone: 410, PreconditionFailed: 412,
  RequestEntityTooLarge: 413, UnsupportedMediaType: 415, UnprocessableEntity: 422, Locked: 423, TooManyRequests: 429, InternalServerError: 500,
  NotImplemented: 501, BadGateway: 502, ServiceUnavailable: 503, GatewayTimeout: 504, InsufficientStorage: 507,
};

export type ErrorCode = { code: string; status: string; words: Words };

/** Every error code with the statuses it comes with and what it means. */
export const errors = (): ErrorCode[] => {
  const found = new Map<string, Set<number>>();
  const add = (code: string, status: string) => {
    if (!names[status]) return;
    if (!found.has(code)) found.set(code, new Set());
    found.get(code)!.add(names[status]);
  };
  for (const dir of ['api', 'gateway', 'kube', 'bridge', 'sshgate', 'vault', 'monitors', 'configdb']) {
    for (const src of goFiles(`internal/${dir}`)) {
      for (const m of src.matchAll(/http\.Status(\w+),\s*"([a-z_]+(?:\.[a-z_]+)?)"/g)) add(m[2], m[1]);
      for (const m of src.matchAll(/"([a-z_]+\.[a-z_]+)",\s*http\.Status(\w+)/g)) add(m[1], m[2]);
      for (const m of src.matchAll(/http\.Status(\w+),\s*"[A-Z]\w*",\s*"([a-z_]+\.[a-z_]+)"/g)) add(m[2], m[1]);
      for (const m of src.matchAll(/\bforbidden\("([a-z_]+\.[a-z_]+)"/g)) add(m[1], 'Forbidden');
      for (const m of src.matchAll(/\bunauthorised\("([a-z_]+\.[a-z_]+)"/g)) add(m[1], 'Unauthorized');
      for (const m of src.matchAll(/"([a-z_]+\.not_found)"/g)) add(m[1], 'NotFound');
    }
  }
  const said = new Map(messages('frontend/src/lib/refusals.ts', 'codes'));
  const all = [...new Set([...specCodes(), ...[...found.keys()].sort()])];
  return all.map((code) => {
    const text = more[code] ?? said.get(code);
    if (!text) throw new Error(`${code} has no words: neither frontend/src/lib/refusals.ts nor docs/.vitepress/reference/api.ts has them`);
    const status = statuses[code] ?? [...(found.get(code) ?? [])].sort().join(', ');
    if (!status) throw new Error(`${code}: no HTTP status stands beside it in the code, so docs/.vitepress/reference/api.ts must say it`);
    return { code, status, words: text };
  });
};

/** The gateway's routes, as its router registers them. */
export const gatewayRoutes = (): string[] =>
  goFiles('internal/gateway').flatMap((src) => [...src.matchAll(/mux\.Handle(?:Func)?\("((?:GET|PUT|POST|DELETE|PATCH) \/[^"]*)"/g)].map((m) => m[1]));

/** The actions of the audit log, with the console's words. */
export const auditActions = (): { action: string; words: Words }[] => [
  ...messages('frontend/src/areas/platform/audit-words.ts', 'auditWords'),
  ...messages('frontend/src/areas/vault/item.tsx', 'vaultActionWords'),
  ...messages('frontend/src/areas/platform/audit-words.ts', 'vaultWords'),
].map(([action, w]) => ({ action, words: w }));
