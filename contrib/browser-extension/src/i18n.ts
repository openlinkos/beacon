// Text from _locales/<language>/messages.json, in the browser's language (English otherwise).

export function t(key: string, ...subs: string[]): string {
  return chrome.i18n.getMessage(key, subs) || key
}

// localise fills every element with data-i18n (its text), data-i18n-placeholder, data-i18n-title and
// data-i18n-aria-label, and sets the document's language.
export function localise(root: ParentNode = document): void {
  document.documentElement.lang = chrome.i18n.getUILanguage()
  for (const el of root.querySelectorAll<HTMLElement>('[data-i18n]')) el.textContent = t(el.dataset.i18n!)
  for (const el of root.querySelectorAll<HTMLInputElement>('[data-i18n-placeholder]')) el.placeholder = t(el.dataset.i18nPlaceholder!)
  for (const el of root.querySelectorAll<HTMLElement>('[data-i18n-title]')) el.title = t(el.dataset.i18nTitle!)
  for (const el of root.querySelectorAll<HTMLElement>('[data-i18n-aria-label]')) el.setAttribute('aria-label', t(el.dataset.i18nAriaLabel!))
}

// errorText says what went wrong in the person's words, from the API's stable code.
export function errorText(code: string, error = ''): string {
  switch (code) {
    case 'vault.rate_limited':
    case 'auth.too_many_failures':
      return t('errRateLimited')
    case 'vault.denied':
      return t('errDenied')
    case 'vault.not_found':
      return t('errNotFound')
    case 'vault.password_wrong':
      return t('passwordWrong')
    case 'auth.invalid':
    case 'auth.required':
    case 'not_connected':
      return t('errDisconnected')
    case 'auth.device_scope':
      return t('errScope')
    case 'vault.unavailable':
    case 'vault.anchor_pending':
      return t('errUnavailable')
    case 'network':
      return t('errNetwork')
    case 'no_access':
      return t('errNoAccess')
    case 'page_changed':
      return t('errPageChanged')
    case 'no_password':
      return t('noPassword')
    case 'device.code_invalid':
    case 'access_denied':
      return t('connectRefused')
  }
  return t('errGeneric', error || code)
}
