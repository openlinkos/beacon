// Where a menu opens: under its button and in line with its right edge, over it when there is no room
// below, and in line with its left edge when it would leave the screen.

export type Box = { left: number; right: number; top: number; bottom: number }
export type Place = { left: number; top: number; maxHeight: number; up: boolean; start: boolean }

const gap = 4, edge = 8

export function placeMenu(button: Box, menu: { width: number; height: number }, screen: { width: number; height: number }): Place {
  const below = screen.height - edge - (button.bottom + gap), above = button.top - gap - edge
  const up = menu.height > below && above > below
  const maxHeight = Math.max(up ? above : below, 0)
  const height = Math.min(menu.height, maxHeight)
  const start = button.right - menu.width < edge
  const left = start ? Math.max(edge, Math.min(button.left, screen.width - edge - menu.width)) : Math.min(button.right, screen.width - edge) - menu.width
  return { left, top: up ? button.top - gap - height : button.bottom + gap, maxHeight, up, start }
}
