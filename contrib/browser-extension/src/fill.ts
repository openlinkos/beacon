// fillLogin runs in the page (chrome.scripting.executeScript, in the extension's isolated world), so it
// is self-contained: nothing outside its body exists there. It fills the username and the password of
// the page's login form, or a lone username field on a page that asks for the password next, and never
// submits. It refuses unless it runs in the top frame of the origin the extension matched, and reaches
// into frames only of that same origin (a cross-origin frame's document cannot be read, and is skipped).
//
// onLoad is for filling when a page loads, which the person did not ask for on this page: it fills only
// a sign-in form nobody has started on. It leaves alone a form whose password field holds anything,
// whose username field holds another username than the login's, or whose password field is for a new
// password, and never fills a lone username field.
export function fillLogin(username: string, password: string, expectedOrigin: string, onLoad: boolean): { filled: boolean; reason?: string } {
  if (window !== window.top || location.origin !== expectedOrigin) return { filled: false, reason: 'origin' }

  const docs: Document[] = [document]
  for (const frame of Array.from(document.querySelectorAll('iframe, frame'))) {
    try {
      const d = (frame as HTMLIFrameElement).contentDocument
      if (d && d.location.origin === location.origin) docs.push(d)
    } catch {
      // another origin: never filled
    }
  }

  const visible = (el: HTMLInputElement): boolean => {
    if (el.disabled || el.readOnly || el.hidden) return false
    const r = el.getBoundingClientRect()
    if (r.width < 2 || r.height < 2) return false
    const s = (el.ownerDocument.defaultView ?? window).getComputedStyle(el)
    return s.visibility !== 'hidden' && s.display !== 'none' && Number(s.opacity) > 0.1
  }
  const textual = (el: HTMLInputElement): boolean => el.type === 'text' || el.type === 'email' || el.type === 'tel'
  const userish = (el: HTMLInputElement): boolean =>
    /\b(username|email)\b/.test(el.autocomplete) || el.type === 'email' || /user|login|email|account|mail|name/i.test(el.name + ' ' + el.id)
  const set = (el: HTMLInputElement, value: string): void => {
    el.focus()
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set
    if (setter) setter.call(el, value)
    else el.value = value
    el.dispatchEvent(new Event('input', { bubbles: true }))
    el.dispatchEvent(new Event('change', { bubbles: true }))
  }

  for (const doc of docs) {
    const inputs = Array.from(doc.querySelectorAll('input'))
    const target = inputs.find(i => i.type === 'password' && visible(i))
    if (!target) continue
    const before = inputs.filter(i => i !== target && textual(i) && visible(i) && i.form === target.form &&
      (i.compareDocumentPosition(target) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0)
    const user = before.find(i => /\b(username|email)\b/.test(i.autocomplete)) ?? before[before.length - 1]
    const typed = user?.value.trim() ?? ''
    if (onLoad && (target.value || target.autocomplete === 'new-password' || (typed && typed.toLowerCase() !== username.trim().toLowerCase()))) {
      return { filled: false, reason: 'in_use' }
    }
    if (user && username && !(onLoad && typed)) set(user, username)
    if (password) set(target, password)
    target.focus()
    return { filled: true }
  }

  if (username && !onLoad) {
    for (const doc of docs) {
      const lone = Array.from(doc.querySelectorAll('input')).find(i => textual(i) && visible(i) && userish(i))
      if (lone) {
        set(lone, username)
        return { filled: true }
      }
    }
  }
  return { filled: false, reason: 'no_form' }
}
