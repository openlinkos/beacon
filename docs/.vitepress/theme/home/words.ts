// The words of the home page's pictures and controls. What the page says is in docs/index.md and docs/zh/index.md.
// The timeline's words are the console's own (its translations are in internal/i18n).
import { useData } from 'vitepress';
import { computed } from 'vue';
import type { Recording } from './recording.data';

/** The day of the recording, in words. */
const day = (r: Recording, language: string): string => new Intl.DateTimeFormat(language, { timeZone: 'UTC', dateStyle: 'long' }).format(new Date(r.day));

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
  captions: (time: string) => [`${time} Up`, '1 location fails. Not down yet.', '3 locations fail. Down.'],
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
  terminal: 'Terminal replay: an agent finds out why the shop is down and brings it back',
  play: 'Play',
  film: (r: Recording) =>
    `Recorded on a demonstration machine at ${r.facts.session.at.slice(0, 5)} on ${day(r, 'en-GB')}. ` +
    (r.took > r.lasts ? `${r.took} seconds in all, with pauses over ${r.idle} seconds shortened` : `${r.took} seconds, uncut`) +
    '. We planted the fault. The alert started Claude Code, and it typed every command.',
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
  captions: (time) => [`${time} 正常`, '1 个节点失败，还不算故障', '3 个节点失败，故障'],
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
  terminal: '终端回放：Agent 查出商城打不开的原因，把它修好',
  play: '播放',
  film: (r) =>
    `${day(r, 'zh-CN')} ${r.facts.session.at.slice(0, 5)} 录于演示机器，` +
    (r.took > r.lasts ? `全长 ${r.took} 秒，超过 ${r.idle} 秒的停顿剪短了` : `${r.took} 秒，一刀未剪`) +
    '。故障是我们埋的。告警启动了 Claude Code，命令全是它敲的。',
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
