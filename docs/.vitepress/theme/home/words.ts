// The words of the home page's pictures and controls. What the page says is in docs/index.md and docs/zh/index.md.
// The timeline's words are the console's own (its translations are in internal/i18n).
import { useData } from 'vitepress';
import { computed } from 'vue';
import type { Recording } from './recording.data';

const en = {
  docs: 'Docs',
  changelog: 'Changelog',
  install: 'Install',
  language: { text: '中文', label: '中文', link: '/zh/', lang: 'zh-CN' },
  dark: 'Dark theme',
  skip: 'Skip to the content',
  home: '/',
  copy: 'Copy',
  copied: 'Copied',
  again: 'Play again',
  timeline: 'Timeline',
  towers: { frankfurt: 'Frankfurt', singapore: 'Singapore', tokyo: 'Tokyo', 'sao-paulo': 'São Paulo', virginia: 'Virginia' } as Record<string, string>,
  failed: 'Failed',
  captions: (time: string) => [`${time} Up`, '1 location fails', '3 fail. Down.'],
  chain: (time: string) => `Five probe locations see the service fail, one after another. At ${time} all five see it up again.`,
  rows: {
    monitor: 'Monitor',
    why: (from: string) => `Connection failed · from ${from}`,
    comma: ', ',
    down: 'Down',
    up: 'Up',
    told: 'People notified',
    channel: 'Ops chat',
    session: 'Session',
    command: 'Command',
    file: 'File',
    resolved: 'Resolved',
  },
  replay: 'Replay',
  commands: 'Commands',
  changed: 'File changed',
  terminal: 'Replay: an agent finds and fixes the fault in the shop',
  play: 'Play',
  film: (r: Recording) =>
    (r.took > r.lasts
      ? `The whole run took ${r.took} seconds, with pauses over ${r.idle} seconds shortened in the recording`
      : `The whole run took ${r.took} seconds`) + ', and the fault was set up in advance for the demonstration.',
  licence: 'Apache License 2.0',
  privacy: { text: 'Privacy', link: 'https://openlinkos.com/privacy' },
};

const zh: typeof en = {
  docs: '文档',
  changelog: '更新日志',
  install: '安装',
  language: { text: 'English', label: 'English', link: '/', lang: 'en-US' },
  dark: '深色主题',
  skip: '跳到正文',
  home: '/zh/',
  copy: '复制',
  copied: '已复制',
  again: '再放一次',
  timeline: '时间线',
  towers: { frankfurt: '法兰克福', singapore: '新加坡', tokyo: '东京', 'sao-paulo': '圣保罗', virginia: '弗吉尼亚' },
  failed: '连接失败',
  captions: (time) => [`${time} 正常`, '1 个节点失败', '3 个节点失败，故障'],
  chain: (time) => `五个拨测节点先后检测到故障，${time} 全部恢复正常。`,
  rows: {
    monitor: '监控项',
    why: (from) => `连接失败 · ${from}`,
    comma: '、',
    down: '故障',
    up: '正常',
    told: '已发送通知',
    channel: '运维群',
    session: '会话',
    command: '命令',
    file: '文件',
    resolved: '已恢复',
  },
  replay: '回放',
  commands: '命令',
  changed: '改了文件',
  terminal: '回放：Agent 排查并修复商城的故障',
  play: '播放',
  film: (r) =>
    (r.took > r.lasts ? `整个过程用时 ${r.took} 秒，录像中超过 ${r.idle} 秒的停顿已缩短` : `整个过程用时 ${r.took} 秒`) +
    '，故障是为演示预先设置的。',
  licence: 'Apache 许可证 2.0',
  privacy: { text: '隐私说明', link: 'https://openlinkos.com/zh/privacy' },
};

/** Where the documentation begins: the first link of the site's own navigation. */
export const useDocs = () => {
  const { theme } = useData();
  return computed<string>(() => theme.value.nav.find((item: { link?: string }) => item.link).link);
};

/** The words in the language of the page. */
export const useWords = () => {
  const { lang } = useData();
  return computed(() => (lang.value.startsWith('zh') ? zh : en));
};
