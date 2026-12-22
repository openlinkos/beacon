import { readFileSync } from 'node:fs';
import type { DefaultTheme } from 'vitepress';
import { defineOpenLinkOSConfig, type OpenLinkOSConfig } from '@openlinkos/vitepress-theme/config';
import { checkReference } from './reference';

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
      text: t('Guide', '指南'),
      dirs: ['/guide/'],
      sidebar: [
        g(
          'Getting started',
          '入门',
          p('/guide/', 'What is Beacon', 'Beacon 是什么'),
          p('/guide/quickstart', 'Try it on your laptop', '在本机试一试'),
          p('/guide/concepts', 'How Beacon works', 'Beacon 如何工作'),
          p('/guide/using-beacon', 'Using Beacon', '使用 Beacon'),
        ),
        g(
          'Monitoring',
          '监控',
          p('/guide/monitoring', 'Monitor a service', '监控服务'),
          p('/guide/heartbeats', 'Push monitors', '推送监控'),
          p('/guide/status-pages', 'Publish a status page', '发布状态页'),
          p('/guide/on-call', 'Self-healing', '故障自愈'),
          p('/guide/drills', 'Rehearse an outage', '故障演练'),
        ),
        g(
          'Bastion',
          '堡垒机',
          p('/guide/machines', 'Manage machines', '管理机器'),
          p('/guide/kubernetes', 'Kubernetes clusters', 'Kubernetes 集群'),
          p('/guide/databases', 'Databases', '数据库'),
          p('/guide/stop', 'Pause access', '暂停访问'),
        ),
        g('Vault', '密码库', p('/guide/vault', 'The vault', '密码库')),
        g(
          'Administration',
          '管理',
          p('/guide/console', 'The console', '控制台'),
          p('/guide/people', 'Invite your team', '邀请成员'),
          p('/guide/reconstruct', 'Reconstruct what happened', '还原事件经过'),
        ),
      ],
    },
    {
      text: t('Integrations', '接入'),
      dirs: ['/integrations/'],
      sidebar: [
        p('/integrations/', 'Overview', '概览'),
        g(
          'Agent clients',
          'Agent 客户端',
          p('/integrations/claude-code', 'Claude Code', 'Claude Code'),
          p('/integrations/codex', 'Codex', 'Codex'),
          p('/integrations/cursor', 'Cursor', 'Cursor'),
          p('/integrations/mcp-clients', 'Other MCP clients', '其他 MCP 客户端'),
          p('/integrations/headless', 'Run agents in the background', '后台运行 Agent'),
          p('/integrations/on-call-prompt', 'The alert prompt', '告警处理提示词'),
        ),
        g(
          'Notifications',
          '通知',
          p('/integrations/webhooks', 'Notify agents by webhook', '通过 Webhook 通知 Agent'),
          p('/integrations/github-actions', 'GitHub Actions', 'GitHub Actions'),
          p('/integrations/change-events', 'Deployment events', '部署事件'),
          p('/integrations/feishu', 'Set up the Feishu app', '配置飞书应用'),
          p('/integrations/notification-webhook', 'Receive alerts by webhook', '通过 Webhook 接收告警'),
          p('/integrations/slack', 'Send alerts to Slack', '将告警发送到 Slack'),
        ),
      ],
    },
    {
      text: t('Self-hosting', '自托管'),
      dirs: ['/self-hosting/'],
      sidebar: [
        g(
          'Install',
          '安装',
          p('/self-hosting/', 'Deployment options', '部署方式'),
          p('/self-hosting/install', 'On a server', '装在服务器上'),
          p('/self-hosting/probes', 'Probe locations', '拨测节点'),
          p('/self-hosting/configuration', 'Configuration', '配置'),
          p('/self-hosting/postgres', 'PostgreSQL', 'PostgreSQL'),
        ),
        g(
          'Keep it running',
          '日常运维',
          p('/self-hosting/upgrade', 'Upgrades', '升级'),
          p('/self-hosting/backup', 'Backup and restore', '备份恢复'),
          p('/self-hosting/security', 'Security model', '安全模型'),
          p('/self-hosting/troubleshooting', 'Troubleshooting', '常见问题'),
        ),
      ],
    },
    {
      text: t('Reference', '参考'),
      dirs: ['/reference/'],
      sidebar: [
        p('/reference/', 'Overview', '概览'),
        g(
          'Interfaces',
          '接口',
          p('/reference/api', 'REST API', 'REST API'),
          p('/reference/mcp', 'MCP tools', 'MCP 工具'),
          p('/reference/webhooks', 'Webhooks', 'Webhook'),
          p('/reference/cli', 'Command line', '命令行'),
        ),
        g(
          'Functions',
          '功能',
          p('/reference/monitors', 'Monitor types', '监控项类型'),
          p('/reference/channels', 'Notification channel types', '通知渠道类型'),
          p('/reference/import-formats', 'Import formats', '导入格式'),
          p('/reference/permissions', 'Permissions', '权限'),
        ),
        g(
          'Formats',
          '格式',
          p('/reference/config', 'System settings', '系统设置'),
          p('/reference/catalogue', 'The catalogue', '目录文件'),
          p('/reference/metrics', 'Metrics', '指标'),
          p('/reference/sources', 'Sources', '数据来源'),
        ),
      ],
    },
    {
      text: t('About', '关于'),
      dirs: ['/about/', '/changelog'],
      sidebar: [
        g(
          'About',
          '关于',
          p('/about/', 'Overview', '概览'),
          p('/about/goals', 'Goals', '目标'),
          p('/about/compare', 'How it compares', '与同类产品对比'),
          p('/about/architecture', 'Architecture', '架构'),
          p('/changelog', 'Changelog', '更新日志'),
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

/**
 * The top nav: a link to each part, lit on every page of that part. About is a menu instead, the
 * last item: its pages, then the version these docs describe with the changelog and the project's
 * pages on GitHub. Plain links keep the bar within 1280px beside the language and theme switches.
 */
const nav = (zh: boolean): DefaultTheme.NavItem[] => {
  const prefix = zh ? '/zh' : '';
  const first = (item: Page | Group): string => ('items' in item ? item.items[0].link : item.link);
  const lit = (part: Part) => `^${prefix}(${part.dirs.join('|')})`;
  const all = parts(zh);
  const about = all.pop()!;
  const pages = about.sidebar.flatMap((item) => ('items' in item ? item.items : [item]));
  return [
    ...all.map((part) => ({ text: part.text, link: first(part.sidebar[0]), activeMatch: lit(part) })),
    {
      text: about.text,
      activeMatch: lit(about),
      items: [
        { items: pages.filter((page) => !page.link.endsWith('/changelog')) },
        {
          text: version ?? (zh ? '发布页' : 'Releases'),
          items: [
            ...pages.filter((page) => page.link.endsWith('/changelog')),
            { text: zh ? '发布页' : 'Releases', link: `${repo}/releases` },
            { text: zh ? '参与贡献' : 'Contributing', link: `${repo}/blob/main/CONTRIBUTING.md` },
            { text: zh ? '安全政策' : 'Security policy', link: `${repo}/blob/main/SECURITY.md` },
          ],
        },
      ],
    },
  ];
};

const site: Omit<OpenLinkOSConfig, 'brand'> = {
  hostname: 'https://beacon.openlinkos.com',
  title: 'Beacon',
  lastUpdated: false,
  markdown: { anchor: { slugify: githubSlug } },
  themeConfig: {
    socialLinks: [{ icon: 'github', link: repo }],
  },
  legal: [
    {
      text: { en: 'Apache License 2.0', zh: 'Apache 许可证 2.0' },
      link: `${repo}/blob/main/LICENSE`,
    },
  ],
  // The reference pages list every route, error code, scope and MCP tool the code has.
  buildEnd: () => {
    const problems = checkReference();
    if (problems.length) {
      throw new Error(
        `The reference is out of step with the code:\n${problems.map((p) => `  - ${p}`).join('\n')}`,
      );
    }
  },
  locales: {
    root: {
      description: 'Self-hosted monitoring, bastion and password vault.',
      themeConfig: { nav: nav(false), sidebar: sidebar(false) },
    },
    zh: {
      description: '自托管的监控、堡垒机和密码库。',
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
