// Fitting a terminal to its frame, while the frame is shown. A tab in the background (display: none)
// has no size: fitting it would shrink its terminal, and the session's shell with it, to the smallest
// size Beacon allows, garbling what the shell draws, its recording and its live watch. It is fitted
// again once shown, when its frame takes its size back.

type Fits = { fit(): void }
type Sized = { clientWidth: number; clientHeight: number }

// fitShown fits the terminal (addon) to its frame el, unless el is not shown; it reports whether it
// did.
export function fitShown(addon: Fits | null | undefined, el: Sized | null | undefined): boolean {
  if (!addon || !el || el.clientWidth === 0 || el.clientHeight === 0) return false
  try {
    addon.fit()
    return true
  } catch {
    return false // not laid out yet
  }
}
