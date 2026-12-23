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
  captions: (time: string) => [`${time} All well`, '1 fails. Not enough.', '3 agree. Down.'],
  chain: (time: string) => `Five probe locations in a row. One after another sees the service fail, and at ${time} all of them see it well again.`,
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
  terminal: 'The recording: an agent finds out why the shop is down and brings it back',
  play: 'Play the recording',
  film: (r: Recording) =>
    (r.took > r.lasts ? `Pauses over ${r.idle} seconds shortened, ${r.took} seconds in all` : `${r.took} seconds, uncut`) +
    `, recorded on a demonstration machine at ${r.facts.session.at.slice(0, 5)} on ${day(r, 'en-GB')}. We set the fault. Claude Code, started by the alert, typed every command.`,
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
  captions: (time) => [`${time} 平安`, '1 处失败，不算', '3 处确认，故障'],
  chain: (time) => `一排五个拨测节点，先后看到服务故障，${time} 五个都恢复正常。`,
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
  terminal: '录像：Agent 查出网站为什么停了，把它修好',
  play: '播放录像',
  film: (r) =>
    `${day(r, 'zh-CN')} ${r.facts.session.at.slice(0, 5)} 录于演示机器，` +
    (r.took > r.lasts ? `全长 ${r.took} 秒，超过 ${r.idle} 秒的停顿已剪短` : `${r.took} 秒，一刀未剪`) +
    '。故障是我们埋的，命令全是告警启动的 Claude Code 敲的。',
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
