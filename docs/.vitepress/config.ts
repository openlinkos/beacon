import { copyFileSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { DefaultTheme } from 'vitepress';
import { defineOpenLinkOSConfig, type OpenLinkOSConfig } from '@openlinkos/vitepress-theme/config';
import { sizePictures } from './pictures';
import { checkReference, searchText } from './reference';

const repo = 'https://github.com/openlinkos/beacon';

/**
 * The version these docs describe: the newest version in CHANGELOG.md, with its latest release
 * candidate while it has only candidates ("## 0.3.0", then "### rc.6 (…)" gives v0.3.0-rc.6).
 */
const version = ((): string | null => {
  const log = readFileSync(new URL('../../CHANGELOG.md', import.meta.url), 'utf8');
  const lines = log.split(/\r?\n/);
  const start = lines.findIndex((l) => /^## \[?\d+\.\d+\.\d+\]?(\s|$)/.test(l));
  if (start < 0) return null;
  const release = /^## \[?(\d+\.\d+\.\d+)/.exec(lines[start])?.[1];
  const next = lines.slice(start + 1).find((l) => /^##{1,2} /.test(l));
  const rc = next && /^### rc\.(\d+)\b/.exec(next)?.[1];
  return `v${release}${rc ? `-rc.${rc}` : ''}`;
})();

/** GitHub's heading ids, so that a link to a heading works the same on GitHub and on the site. */
const githubSlug = (title: string): string =>
  title
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{M}\p{N}\p{Pc} -]/gu, '')
    .replace(/ /g, '-');

type Page = { text: string; link: string };
type Group = { text: string; items: Page[] };

/**
 * One part of the site: a link in the top nav to its first page, and the sidebar that every page
 * under its directories shows. The sidebar holds that part alone, its landing page and its groups, so
 * that a reader sees where they are and what is next to it, not the whole site at once.
 */
type Part = { text: string; dirs: string[]; sidebar: (Page | Group)[] };

/** The site's parts, in reading order. The top nav and the sidebars are both made from them (below). */
const parts = (zh: boolean): Part[] => {
  const t = (en: string, cn: string) => (zh ? cn : en);
  const p = (link: string, en: string, cn: string): Page => ({ text: t(en, cn), link: `${zh ? '/zh' : ''}${link}` });
  const g = (en: string, cn: string, ...items: Page[]): Group => ({ text: t(en, cn), items });
  return [
    {
      text: t('Docs', '文档'),
      dirs: ['/guide/'],
      sidebar: [
        g(
          'Start',
          '开始',
          p('/guide/install', 'Install', '安装'),
          p('/guide/start', 'Quick start', '十分钟上手'),
        ),
        g(
          'Monitoring',
          '监控',
          p('/guide/monitors', 'Monitors', '监控项'),
          p('/guide/notifications', 'Notifications', '告警通知'),
          p('/guide/status-pages', 'Status pages', '状态页'),
          p('/guide/maintenance', 'Maintenance', '计划维护'),
          p('/guide/healing', 'Self-healing', '故障自愈'),
          p('/guide/probes', 'Probe locations', '拨测节点'),
        ),
        g(
          'Bastion',
          '堡垒机',
          p('/guide/machines', 'Machines', '机器'),
          p('/guide/login', 'Log in to a machine', '登录机器'),
          p('/guide/access', 'Access rules', '授权规则'),
          p('/guide/sessions', 'Session audit', '会话审计'),
          p('/guide/jobs', 'Job centre', '作业中心'),
          p('/guide/kubernetes', 'Kubernetes', 'Kubernetes'),
          p('/guide/databases', 'Databases', '数据库'),
        ),
        g(
          'Vault',
          '密码库',
          p('/guide/vault', 'Items', '条目'),
          p('/guide/sharing', 'Share passwords', '共享密码'),
          p('/guide/import', 'Import passwords', '导入密码'),
          p('/guide/extension', 'Browser extension', '浏览器扩展'),
        ),
        g(
          'Agent',
          'Agent',
          p('/guide/agents', 'Authorise an agent', '授权 Agent'),
          p('/guide/agent-alerts', 'Let an agent handle alerts', '让 Agent 处理告警'),
        ),
        g(
          'Administration',
          '管理',
          p('/guide/people', 'People', '成员'),
          p('/guide/https', 'Set up HTTPS', '配置 HTTPS'),
          p('/guide/upgrade', 'Upgrade', '升级'),
          p('/guide/backup', 'Back up', '备份'),
          p('/guide/troubleshooting', 'Troubleshooting', '常见问题'),
        ),
      ],
    },
    {
      text: t('Reference', '参考'),
      dirs: ['/reference/'],
      sidebar: [
        g(
          'Functions',
          '功能',
          p('/reference/monitors', 'Monitor types', '监控项类型'),
          p('/reference/channels', 'Notification channel types', '通知渠道类型'),
          p('/reference/ssh', 'SSH', 'SSH'),
          p('/reference/vault', 'Vault', '密码库'),
          p('/reference/permissions', 'Permissions', '权限'),
        ),
        g(
          'Interfaces',
          '接口',
          p('/reference/api', 'REST API', 'REST API'),
          p('/reference/mcp', 'MCP tools', 'MCP 工具'),
          p('/reference/webhooks', 'Webhooks', 'Webhook'),
          p('/reference/cli', 'Command line', '命令行'),
        ),
        g(
          'Running Beacon',
          '运行',
          p('/reference/deployment', 'Deployment', '部署'),
          p('/reference/config', 'System settings', '系统设置'),
          p('/reference/catalogue', 'Configuration files', '配置文件'),
          p('/reference/metrics', 'Metrics', '指标'),
        ),
      ],
    },
  ];
};

/** Each part's sidebar, under each of its directories. */
const sidebar = (zh: boolean): DefaultTheme.SidebarMulti =>
  Object.fromEntries(
    parts(zh).flatMap((part) => part.dirs.map((dir) => [`${zh ? '/zh' : ''}${dir}`, part.sidebar])),
  );

/** The top nav: a link to each part, lit on every page of that part, and the changelog, which bears the version. */
const nav = (zh: boolean): DefaultTheme.NavItem[] => {
  const prefix = zh ? '/zh' : '';
  const first = (item: Page | Group): string => ('items' in item ? item.items[0].link : item.link);
  return [
    ...parts(zh).map((part) => ({
      text: part.text,
      link: first(part.sidebar[0]),
      activeMatch: `^${prefix}(${part.dirs.join('|')})`,
    })),
    { text: zh ? '更新日志' : 'Changelog', link: `${prefix}/changelog`, activeMatch: `^${prefix}/changelog` },
  ];
};

const hostname = 'https://beacon.openlinkos.com';

/** The home pages have a social picture of their own (docs/social.mjs) in place of the theme's. */
const social: Record<string, string> = { 'index.md': 'social-en.png', 'zh/index.md': 'social-zh.png' };

const site: Omit<OpenLinkOSConfig, 'brand'> = {
  hostname,
  title: 'Beacon',
  lastUpdated: false,
  markdown: { anchor: { slugify: githubSlug }, image: { lazyLoading: true }, config: sizePictures },
  themeConfig: {
    socialLinks: [{ icon: 'github', link: repo }],
    // The theme's search, with the routes, tools and commands that the reference pages draw.
    search: { provider: 'local', options: { _render: searchText } },
  },
  legal: [
    {
      text: { en: 'Apache License 2.0', zh: 'Apache 许可证 2.0' },
      link: `${repo}/blob/main/LICENSE`,
    },
  ],
  transformHtml: (html, _id, { page }) =>
    social[page] &&
    html.replace(/(<meta property="og:image" content=")[^"]*/, `$1${hostname}/media/${social[page]}`),
  // The reference pages list every route, error code, scope and MCP tool the code has. The file that installs
  // Beacon is served beside them: the newest release's, which the site workflow names in COMPOSE_FILE, or else
  // the repository's.
  buildEnd: ({ outDir }) => {
    copyFileSync(process.env.COMPOSE_FILE ?? new URL('../../deploy/compose.yaml', import.meta.url), join(outDir, 'compose.yaml'));
    const problems = checkReference();
    if (problems.length) {
      throw new Error(
        `The reference is out of step with the code:\n${problems.map((p) => `  - ${p}`).join('\n')}`,
      );
    }
  },
  locales: {
    root: {
      description: 'Open-source, agent-native SRE infrastructure: each person and each agent on your team gets access to the machines and credentials they need, and every action can be replayed.',
      themeConfig: { nav: nav(false), sidebar: sidebar(false) },
    },
    zh: {
      description: 'Agent 原生的开源运维基础设施：为团队的每个成员、每个 Agent 单独授权可访问的机器和凭据，每一次操作都可以回放。',
      themeConfig: { nav: nav(true), sidebar: sidebar(true) },
    },
  },
};

/**
 * The theme knows the brands of its own release. Until that release has Beacon's, the site wears
 * the OpenLinkOS brand; it takes Beacon's by itself once the theme is updated.
 */
const define = (config: Omit<OpenLinkOSConfig, 'brand'>) => {
  try {
    return defineOpenLinkOSConfig({ ...config, brand: 'beacon' });
  } catch (error) {
    if (!String(error).includes('unknown brand "beacon"')) throw error;
    return defineOpenLinkOSConfig({ ...config, brand: 'openlinkos' });
  }
};

export default define(site);
