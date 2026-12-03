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
//
// linked are the login's linked fields, as Bitwarden's: each names a page field that takes the login's
// username or password, for sites whose fields the usual guesses miss. A name matches a field's id, name,
// label or placeholder, case aside, or only one of them when it starts with "id=", "name=", "label=" or
// "placeholder=". A field a link finds is used in place of the one guessed.
export function fillLogin(username: string, password: string, expectedOrigin: string, onLoad: boolean, linked: { name: string; value: string }[] = []): { filled: boolean; reason?: string } {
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

  const labelOf = (el: HTMLInputElement): string =>
    ((el.labels ? Array.from(el.labels).map(l => l.textContent ?? '').join(' ') : '') || el.getAttribute('aria-label') || '').trim()
  const named = (el: HTMLInputElement, spec: string): boolean => {
    const m = /^(id|name|label|placeholder)=(.*)$/i.exec(spec.trim())
    const want = (m ? m[2] : spec).trim().toLowerCase()
    if (!want) return false
    const props: Record<string, string> = { id: el.id, name: el.name, label: labelOf(el), placeholder: el.placeholder }
    return (m ? [m[1].toLowerCase()] : Object.keys(props)).some(k => props[k].trim().toLowerCase() === want)
  }
  const linkedIn = (doc: Document, value: string): HTMLInputElement | undefined => {
    const inputs = Array.from(doc.querySelectorAll('input')).filter(i => i.type !== 'hidden' && visible(i))
    for (const l of linked) {
      const el = l.value === value ? inputs.find(i => named(i, l.name)) : undefined
      if (el) return el
    }
    return undefined
  }

  for (const doc of docs) {
    const inputs = Array.from(doc.querySelectorAll('input'))
    const target = linkedIn(doc, 'password') ?? inputs.find(i => i.type === 'password' && visible(i))
    if (!target) continue
    const before = inputs.filter(i => i !== target && textual(i) && visible(i) && i.form === target.form &&
      (i.compareDocumentPosition(target) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0)
    const user = linkedIn(doc, 'username') ?? before.find(i => /\b(username|email)\b/.test(i.autocomplete)) ?? before[before.length - 1]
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
      const lone = linkedIn(doc, 'username') ?? Array.from(doc.querySelectorAll('input')).find(i => textual(i) && visible(i) && userish(i))
      if (lone) {
        set(lone, username)
        return { filled: true }
      }
    }
  }
  return { filled: false, reason: 'no_form' }
}
