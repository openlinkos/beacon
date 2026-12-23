// Glide is a row or a column of choices with one mark behind the one chosen, which slides to the next one
// chosen rather than going out and coming on again; it can be stopped halfway and sent elsewhere.
import { useLayoutEffect, useRef } from 'react'
import type { ReactNode } from 'react'

const chosen = '[aria-pressed="true"], [aria-current="page"], [aria-selected="true"]'

export function Glide({ className, label, role = 'group', children }: { className: string; label?: string; role?: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null)
  const mark = useRef<HTMLElement>(null)
  const placed = useRef(false)
  useLayoutEffect(() => {
    const el = box.current
    const m = mark.current
    if (!el || !m) return
    const place = () => {
      const on = el.querySelector<HTMLElement>(chosen)
      if (!on || !on.offsetWidth) { m.style.opacity = '0'; placed.current = false; return }
      m.style.transition = placed.current ? '' : 'none'
      m.style.opacity = '1'
      m.style.transform = `translate(${on.offsetLeft}px, ${on.offsetTop}px)`
      m.style.width = on.offsetWidth + 'px'
      m.style.height = on.offsetHeight + 'px'
      if (!placed.current) { void m.offsetWidth; m.style.transition = ''; placed.current = true }
    }
    place()
    const observer = new ResizeObserver(place)
    observer.observe(el)
    return () => observer.disconnect()
  })
  return (
    <div className={'glide ' + className} role={role} aria-label={label} ref={box}>
      <i className="glide-mark" ref={mark} aria-hidden="true" />
      {children}
    </div>
  )
}
