// CommandPalette (Cmd/Ctrl-K) jumps to any page of the navigation, runs a few commands, and finds
// objects by name through the providers areas register (machines, monitors, alerts, vault items,
// people): each gets the query after a short pause and answers with items to open. Arrows move, Enter
// opens, Esc closes.
import { useEffect, useMemo, useRef, useState } from 'react'
import { Icon } from '../icons'
import { useI18n } from '../lib/i18n'
import type { I18n } from '../lib/i18n'
import { useMe } from '../lib/session'
import type { Me } from '../lib/session'
import { navigate } from '../navigation'

export type PaletteItem = {
  id: string // unique among the provider's items
  label: string
  sub?: string // a second, dimmer part: an address, a type
  icon?: string
  group: string // the heading it is listed under, translated
  href?: string // a console address to open
  run?: () => void // or something to do
}

export type PaletteProvider = {
  id: string
  scope?: string // 'a|b': asked only for whoever has one of them
  minQuery?: number // characters before it is asked; default 1
  search: (query: string, ctx: { t: I18n['t']; signal: AbortSignal; me: Me }) => Promise<PaletteItem[]> | PaletteItem[]
}

type Entry = PaletteItem & { key: string }

function matches(item: PaletteItem, q: string): boolean {
  return !q || item.label.toLowerCase().includes(q) || (item.sub ?? '').toLowerCase().includes(q) || item.group.toLowerCase().includes(q)
}

export function CommandPalette({ open, onClose, items, providers }: {
  open: boolean
  onClose: () => void
  items: PaletteItem[] // the pages and commands, filtered here
  providers: PaletteProvider[] // already filtered by scope
}) {
  const { t } = useI18n()
  const me = useMe()
  const dialog = useRef<HTMLDialogElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState(0)
  const [found, setFound] = useState<Entry[]>([])
  const [searching, setSearching] = useState(false)

  useEffect(() => {
    const el = dialog.current
    if (!el) return
    if (open) {
      setQuery('')
      setSelected(0)
      setFound([])
      if (!el.open) el.showModal()
      input.current?.focus()
    } else if (el.open) {
      el.close()
    }
  }, [open])

  const q = query.trim().toLowerCase()
  useEffect(() => {
    if (!open) return
    const asked = providers.filter(p => q.length >= (p.minQuery ?? 1))
    if (!asked.length) {
      setFound([])
      return
    }
    const controller = new AbortController()
    const timer = window.setTimeout(async () => {
      setSearching(true)
      const answers = await Promise.all(asked.map(async p => {
        try {
          const list = await p.search(q, { t, signal: controller.signal, me })
          return list.map(item => ({ ...item, key: p.id + ':' + item.id }))
        } catch {
          return [] // one provider failing leaves the others
        }
      }))
      if (!controller.signal.aborted) {
        setFound(answers.flat().slice(0, 50))
        setSearching(false)
      }
    }, 150)
    return () => {
      controller.abort()
      window.clearTimeout(timer)
    }
  }, [q, open, providers, t, me])

  const entries: Entry[] = useMemo(
    () => [...items.filter(i => matches(i, q)).map(i => ({ ...i, key: 'page:' + i.id })), ...found],
    [items, found, q],
  )
  const active = Math.min(selected, Math.max(0, entries.length - 1))

  useEffect(() => {
    dialog.current?.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' })
  }, [active])

  function run(entry: Entry) {
    onClose()
    if (entry.run) entry.run()
    else if (entry.href) navigate(entry.href)
  }

  let lastGroup = ''
  return (
    <dialog
      ref={dialog}
      className="palette"
      aria-label={t('Go to')}
      onClose={onClose}
      onCancel={e => { e.preventDefault(); onClose() }}
      onClick={e => { if (e.target === dialog.current) onClose() }}
    >
      <div className="palette-head">
        <Icon name="search" size="sm" />
        <input
          ref={input}
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls="palette-list"
          aria-activedescendant={entries[active] ? 'palette-' + active : undefined}
          value={query}
          onChange={e => { setQuery(e.target.value); setSelected(0) }}
          onKeyDown={e => {
            if (e.key === 'ArrowDown') {
              e.preventDefault()
              setSelected(Math.min(entries.length - 1, active + 1))
            } else if (e.key === 'ArrowUp') {
              e.preventDefault()
              setSelected(Math.max(0, active - 1))
            } else if (e.key === 'Enter' && entries[active]) {
              e.preventDefault()
              run(entries[active])
            }
          }}
          placeholder={t('Search pages, machines, monitors…')}
          aria-label={t('Go to')}
        />
        <kbd>Esc</kbd>
      </div>
      <div className="palette-list" role="listbox" id="palette-list">
        {entries.map((entry, idx) => {
          const heading = entry.group !== lastGroup ? entry.group : ''
          lastGroup = entry.group
          return (
            <div key={entry.key} role="presentation">
              {heading && <div className="palette-heading" role="presentation">{heading}</div>}
              <div
                id={'palette-' + idx}
                role="option"
                aria-selected={idx === active}
                className={`palette-item${idx === active ? ' is-active' : ''}`}
                onMouseMove={() => { if (idx !== active) setSelected(idx) }}
                onClick={() => run(entry)}
              >
                <Icon name={entry.icon || 'chevron-right'} size="sm" />
                <span className="palette-label">{entry.label}</span>
                {entry.sub && <span className="palette-group">{entry.sub}</span>}
                {idx === active && <Icon name="corner-down-left" size="xs" />}
              </div>
            </div>
          )
        })}
        {entries.length === 0 && !searching && <p className="palette-empty">{t('Nothing found')}</p>}
        {searching && <p className="palette-empty" role="status">{t('Searching…')}</p>}
      </div>
    </dialog>
  )
}
