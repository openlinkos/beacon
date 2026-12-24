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
  again: 'Replay',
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
    degraded: 'Degraded',
    up: 'Up',
    told: 'People notified',
    channel: 'Ops chat',
    session: 'Session',
    command: 'Command',
    file: 'File',
    resolved: 'Resolved',
  },
  after: (seconds: number) => `+${seconds} s`,
  replay: 'Replay',
  stages: ['Detected', 'Notified', 'Agent at work', 'Confirmed'],
  seconds: (seconds: number) => `${seconds} s`,
  locations: 'Probe locations',
  channel: 'Notification channel',
  rule: 'Self-healing rule',
  alert: 'Alert',
  pause: 'Pause',
  speed: 'Speed',
  restart: 'Replay from the start',
  commands: 'Commands',
  changed: 'File changed',
  terminal: 'Replay of the session on web-1',
  play: 'Play',
  // What was mended is the recording's own: change it with the recording.
  film: ({ loop: l }: Recording) =>
    `${l.judged} seconds after the first probe location failed, Beacon judged the shop down. ${l.called} seconds later it sent one notification for the alerts it had gathered, and the self-healing rule started Claude Code. ` +
    `It logged in to web-1, corrected the certificate paths in the nginx configuration and started nginx, and ${l.confirmed} seconds later the probes confirmed the shop was up. ` +
    `From the verdict to that confirmation took ${l.whole} seconds.`,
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
  again: '重播',
  timeline: '时间线',
  towers: { frankfurt: '法兰克福', singapore: '新加坡', tokyo: '东京', 'sao-paulo': '圣保罗', virginia: '弗吉尼亚' },
  failed: '连接失败',
  captions: (time) => [`${time} 正常`, '1 个节点失败', '3 个节点失败，判定故障'],
  chain: (time) => `五个拨测节点先后检测到故障，${time} 全部恢复正常。`,
  rows: {
    monitor: '监控项',
    why: (from) => `连接失败 · ${from}`,
    comma: '、',
    down: '故障',
    degraded: '部分故障',
    up: '正常',
    told: '已发送通知',
    channel: '运维群',
    session: '会话',
    command: '命令',
    file: '文件',
    resolved: '已恢复',
  },
  after: (seconds) => `+${seconds} 秒`,
  replay: '回放',
  stages: ['判定故障', '发送通知', 'Agent 处理', '确认恢复'],
  seconds: (seconds) => `${seconds} 秒`,
  locations: '拨测节点',
  channel: '通知渠道',
  rule: '自愈规则',
  alert: '告警',
  pause: '暂停',
  speed: '速度',
  restart: '从头回放',
  commands: '命令',
  changed: '改了文件',
  terminal: 'web-1 会话回放',
  play: '播放',
  film: ({ loop: l }) =>
    `第一个拨测节点检测失败 ${l.judged} 秒后，Beacon 判定故障，${l.called} 秒后合并告警发出通知，自愈规则同时启动 Claude Code。` +
    `它登录 web-1，修正 nginx 配置中的证书路径并启动 nginx，${l.confirmed} 秒后拨测确认恢复。` +
    `从判定故障到拨测确认恢复，用时 ${l.whole} 秒。`,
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
