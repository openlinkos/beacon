#!/usr/bin/env node
// Pictures of the Feishu alert card in each state an alert goes through, as a phone shows them, to look at a
// change to the card before it is released:
//
//   node scripts/card-shots.mjs [-out DIR] [-lang zh|en] [-width 390] [-note TEXT]
//
// It has the bridge's own code write each card (go test -run TestCardShots ./internal/bridge), draws the parts
// of card JSON 2.0 that Beacon uses (header, markdown, divider, list, buttons) and has a headless Chrome
// or Chromium (CHROME names its binary) take one PNG per card and one of all, cards.png.
// A drawing, not Feishu: it shows the words, their order and what wraps; the last look is the real client.
import { execFileSync } from 'node:child_process'
import { mkdirSync, readdirSync, readFileSync, writeFileSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const options = { out: join(tmpdir(), 'beacon-card-shots'), lang: 'zh', width: '390', note: '' }
const args = process.argv.slice(2)
for (let i = 0; i < args.length; i++) options[args[i].replace(/^-+/, '')] = args[++i]
const chrome = process.env.CHROME || [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/Applications/Chromium.app/Contents/MacOS/Chromium',
  '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome',
].find(existsSync)
if (!chrome) {
  console.error('no Chrome or Chromium found: set CHROME')
  process.exit(1)
}
const out = resolve(options.out)
mkdirSync(out, { recursive: true })
const root = join(dirname(fileURLToPath(import.meta.url)), '..')
execFileSync('go', ['test', '-count=1', '-run', 'TestCardShots', './internal/bridge/'], {
  cwd: root, stdio: ['ignore', 'ignore', 'inherit'],
  env: { ...process.env, BEACON_CARD_SHOTS: out, BEACON_CARD_LANG: options.lang, BEACON_CARD_NOTE: options.note },
})

// Feishu's colours for a header and a tag, light theme: ground, text.
const heads = { red: ['#fde2e2', '#d83931'], orange: ['#feead2', '#de7802'], yellow: ['#faf1d1', '#dc9b04'], green: ['#d9f5d6', '#2ea121'], blue: ['#e1eaff', '#3370ff'], grey: ['#eff0f1', '#646a73'] }
const tags = { ...heads, neutral: ['#eff0f1', '#646a73'] }
const esc = s => s.replace(/&(?!#\d+;)/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
const tag = (text, colour) => `<span class="tag" style="background:${(tags[colour] || tags.neutral)[0]};color:${(tags[colour] || tags.neutral)[1]}">${text}</span>`
// The markdown Beacon writes: bold, a text tag, line breaks. Anything else stays as it was typed, as in Feishu.
const fonts = { grey: '#8f959e', red: '#d83931', green: '#2ea121' }
const markdown = s => s.split('\n').map(line => {
  const kept = []
  line = line.replace(/<text_tag color='([a-z]+)'>(.*?)<\/text_tag>/g, (_, colour, text) => `\u0000${kept.push(tag(esc(text), colour)) - 1}\u0000`)
  line = line.replace(/<font color='([a-z]+)'>(.*?)<\/font>/g, (_, colour, text) => `\u0000${kept.push(`<span style="color:${fonts[colour] || 'inherit'}">${esc(text)}</span>`) - 1}\u0000`)
  return esc(line).replace(/\*\*(.+?)\*\*/g, '<b>$1</b>').replace(/\u0000(\d+)\u0000/g, (_, i) => kept[i])
}).join('<br>')
const wide = el => (el.width === 'fill' ? 'display:flex' : '')
const offers = list => `<div class="options">${list.options.map(o => esc(o.text.content)).join(' · ')}</div>`
const element = el => {
  switch (el.tag) {
    case 'markdown': return `<div class="md${el.text_size === 'notation' ? ' small' : ''}">${markdown(el.content)}</div>`
    case 'hr': return '<hr>'
    case 'column_set':
      if (el.flex_mode === 'none') { // fields, or the list and the button, each column as wide as it says; what a list offers is drawn under them
        const lists = el.columns.flatMap(c => c.elements).filter(e => e.tag === 'select_static')
        const kind = el.columns[0].elements[0].tag === 'markdown' ? 'fields' : 'controls'
        return `<div class="${kind}">${el.columns.map(c => `<div style="flex:${c.width === 'weighted' ? c.weight : 'none'}">${c.elements.map(element).join('')}</div>`).join('')}</div>${lists.map(offers).join('')}`
      }
      return `<div class="row">${el.columns.map(c => c.elements.map(element).join('')).join('')}</div>`
    case 'select_static': return `<span class="select" style="${wide(el)}">${esc(el.placeholder.content)}<i></i></span>`
    case 'button': return el.type === 'default' ? `<span class="button" style="${wide(el)}">${esc(el.text.content)}</span>` : `<span class="link">${esc(el.text.content)}</span>`
    default: return `<div class="unknown">${esc(el.tag)}</div>`
  }
}
const draw = (name, card) => {
  const [ground, ink] = heads[card.header.template] || heads.grey
  const labels = (card.header.text_tag_list || []).map(t => tag(esc(t.text.content), t.color)).join('')
  return `<section><p class="name">${esc(name)}</p><div class="card">
<div class="head" style="background:${ground};color:${ink}"><b>${esc(card.header.title.content)}</b> ${labels}</div>
<div class="body">${card.body.elements.map(element).join('')}</div></div></section>`
}
const page = body => `<!doctype html><meta charset="utf-8"><style>
body{margin:0;padding:12px;background:#f2f3f5;font:16px/1.5 -apple-system,"PingFang SC","Noto Sans CJK SC",sans-serif;color:#1f2329;width:${Number(options.width) - 24}px}
section{margin-bottom:20px}.name{margin:0 0 4px;font-size:12px;color:#8f959e}
.card{background:#fff;border:1px solid #dee0e3;border-radius:10px;overflow:hidden}
.head{padding:12px 14px;font-size:17px;line-height:1.4}.body{padding:12px 14px}
.tag{display:inline-block;font-size:12px;line-height:18px;padding:0 5px;border-radius:4px;font-weight:400;vertical-align:1px}
.md{overflow-wrap:anywhere}.md.small{font-size:12px;line-height:1.6}.body>.md,.fields{margin-bottom:10px}
.fields{display:flex;gap:12px}.fields>div,.controls>div{min-width:0}hr{border:0;border-top:1px solid #dee0e3;margin:12px 0}
.row{display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin-top:8px}
.controls{display:flex;gap:8px;align-items:center}
.select,.button{display:inline-flex;align-items:center;box-sizing:border-box;height:36px;border:1px solid #d0d3d6;border-radius:6px;padding:0 12px;white-space:nowrap}
.select{justify-content:space-between;gap:18px;color:#8f959e}.button{justify-content:center}
.select i{width:7px;height:7px;border:solid #646a73;border-width:0 1.5px 1.5px 0;transform:rotate(45deg) translateY(-2px)}
.options{font-size:12px;color:#8f959e;margin-top:6px}.link{color:#3370ff;font-size:14px;margin-right:8px}.unknown{color:#d83931}
</style>${body}`

const all = []
for (const file of readdirSync(out).filter(f => f.endsWith('.json')).sort()) {
  const name = file.replace(/\.json$/, '')
  const html = draw(name, JSON.parse(readFileSync(join(out, file), 'utf8')))
  all.push(html)
  writeFileSync(join(out, name + '.html'), page(html))
}
writeFileSync(join(out, 'cards.html'), page(all.join('')))
execFileSync(chrome, ['--headless=new', '--disable-gpu', '--hide-scrollbars', '--force-device-scale-factor=2',
  `--window-size=${options.width},${all.length * 520}`, `--screenshot=${join(out, 'cards.png')}`, 'file://' + join(out, 'cards.html')], { stdio: 'ignore' })
console.log(join(out, 'cards.png'))
