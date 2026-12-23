// Tree is a hierarchy to pick from (machine groups, folders): expand and collapse, select, a count per
// node, and a search that keeps the matches and their ancestors, highlighting what matched. The arrow before
// a name opens and closes what is under it; a name with nothing of its own to show (folds) does so too. It is one
// tab stop: arrows move, Right opens, Left closes or goes to the parent, Enter or Space selects,
// Home and End go to the ends.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'
import { Icon } from '../icons'
import { useT } from '../lib/i18n'

export type TreeNode = {
  id: string
  label: string
  count?: number
  icon?: string
  // hint is a few muted words after the label (a machine's route, say); the search does not read it.
  hint?: string
  children?: TreeNode[]
  // action is a small button at the end of the row (a star, say), shown on hover and while pressed; it
  // is not a tab stop of its own, so the tree stays one.
  action?: { icon: string; label: string; pressed?: boolean; onClick: () => void }
}

type Row = { node: TreeNode; depth: number; parent: string | null; open: boolean; leaf: boolean }

function highlight(label: string, q: string): ReactNode {
  if (!q) return label
  const at = label.toLowerCase().indexOf(q)
  if (at < 0) return label
  return <>{label.slice(0, at)}<mark>{label.slice(at, at + q.length)}</mark>{label.slice(at + q.length)}</>
}

// keep is the tree with only the nodes that match q and their ancestors.
function keep(nodes: TreeNode[], q: string): TreeNode[] {
  if (!q) return nodes
  const out: TreeNode[] = []
  for (const n of nodes) {
    const children = keep(n.children ?? [], q)
    if (n.label.toLowerCase().includes(q) || children.length) out.push({ ...n, children })
  }
  return out
}

function kept(name?: string): string[] | null {
  try {
    const ids: unknown = name ? JSON.parse(localStorage.getItem('beacon-tree-' + name) ?? 'null') : null
    return Array.isArray(ids) ? ids.map(String) : null
  } catch {
    return null
  }
}

export function Tree({ nodes, selected, onSelect, folds, label, searchable = true, defaultExpanded, remember }: {
  nodes: TreeNode[]
  selected?: string
  onSelect: (id: string) => void
  folds?: (id: string) => boolean // a click on the name opens and closes it, as on its arrow
  label: string
  searchable?: boolean
  defaultExpanded?: string[] // the nodes open at first; none: the top level
  remember?: string // the name under which the browser keeps which nodes are open
}) {
  const t = useT()
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(kept(remember) ?? defaultExpanded ?? nodes.map(n => n.id)))
  useEffect(() => { if (remember) localStorage.setItem('beacon-tree-' + remember, JSON.stringify([...expanded])) }, [remember, expanded])
  const [query, setQuery] = useState('')
  const [focus, setFocus] = useState<string | undefined>(selected)
  const list = useRef<HTMLUListElement>(null)
  const q = query.trim().toLowerCase()

  const rows = useMemo(() => {
    const out: Row[] = []
    const walk = (list: TreeNode[], depth: number, parent: string | null) => {
      for (const node of list) {
        const leaf = !node.children?.length
        const open = !leaf && (q !== '' || expanded.has(node.id))
        out.push({ node, depth, parent, open, leaf })
        if (open) walk(node.children!, depth + 1, node.id)
      }
    }
    walk(keep(nodes, q), 0, null)
    return out
  }, [nodes, q, expanded])

  const active = rows.find(r => r.node.id === focus) ?? rows.find(r => r.node.id === selected) ?? rows[0]

  const toggle = (id: string, open?: boolean) => setExpanded(prev => {
    const next = new Set(prev)
    if (open ?? !next.has(id)) next.add(id)
    else next.delete(id)
    return next
  })

  const choose = (row: Row) => {
    if (!row.leaf && folds?.(row.node.id)) toggle(row.node.id)
    else onSelect(row.node.id)
  }

  const moveTo = (id: string) => {
    setFocus(id)
    list.current?.querySelector<HTMLElement>(`[data-id="${CSS.escape(id)}"]`)?.focus()
  }

  const onKey = (e: KeyboardEvent, row: Row) => {
    const i = rows.indexOf(row)
    const go = (r: Row | undefined) => { if (r) { e.preventDefault(); moveTo(r.node.id) } }
    switch (e.key) {
      case 'ArrowDown': go(rows[i + 1]); break
      case 'ArrowUp': go(rows[i - 1]); break
      case 'Home': go(rows[0]); break
      case 'End': go(rows[rows.length - 1]); break
      case 'ArrowRight':
        e.preventDefault()
        if (!row.leaf && !row.open) toggle(row.node.id, true)
        else if (row.open) go(rows[i + 1])
        break
      case 'ArrowLeft':
        e.preventDefault()
        if (row.open && !q) toggle(row.node.id, false)
        else if (row.parent) go(rows.find(r => r.node.id === row.parent))
        break
      case 'Enter':
      case ' ':
        e.preventDefault()
        choose(row)
        break
    }
  }

  return (
    <div className="tree">
      {searchable && (
        <label className="search-input-wrap tree-search">
          <Icon name="search" size="xs" />
          <input type="search" value={query} placeholder={t('Search')} aria-label={t('Search {name}', { name: label })} onChange={e => setQuery(e.target.value)} />
        </label>
      )}
      <ul className="tree-list" role="tree" aria-label={label} ref={list}>
        {rows.map(row => (
          <li
            key={row.node.id}
            role="treeitem"
            data-id={row.node.id}
            aria-level={row.depth + 1}
            aria-expanded={row.leaf ? undefined : row.open}
            aria-selected={row.node.id === selected}
            tabIndex={row === active ? 0 : -1}
            className="tree-row"
            style={{ paddingInlineStart: 8 + row.depth * 16 }}
            onKeyDown={e => onKey(e, row)}
            onFocus={() => setFocus(row.node.id)}
            onClick={() => choose(row)}
          >
            <span
              className="tree-toggle"
              aria-hidden="true"
              onClick={e => { if (!row.leaf) { e.stopPropagation(); toggle(row.node.id) } }}
            >
              {!row.leaf && <Icon name={row.open ? 'chevron-down' : 'chevron-right'} size="xs" />}
            </span>
            {row.node.icon && <Icon name={row.node.icon} size="xs" />}
            <span className="tree-label">{highlight(row.node.label, q)}{row.node.hint && <small className="tree-hint">{row.node.hint}</small>}</span>
            {row.node.count !== undefined && <span className="tree-count">{row.node.count}</span>}
            {row.node.action && (
              <button type="button" tabIndex={-1} className={'tree-action' + (row.node.action.pressed ? ' on' : '')} aria-label={row.node.action.label}
                aria-pressed={row.node.action.pressed} title={row.node.action.label} onClick={e => { e.stopPropagation(); row.node.action!.onClick() }}>
                <Icon name={row.node.action.icon} size="xs" />
              </button>
            )}
          </li>
        ))}
        {rows.length === 0 && <li className="tree-none" role="none">{t('No matches')}</li>}
      </ul>
    </div>
  )
}
