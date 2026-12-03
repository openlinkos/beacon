// Starts the web analytics a status page names when the service needs starting: Google Analytics
// (gtag) and Matomo (_paq), from this script tag's own data-* attributes, before the service's script,
// which the page loads next, runs. Plausible and Umami need no starting. Served from Beacon, so the
// page's Content-Security-Policy needs no inline script.
(function () {
  'use strict'
  var s = document.currentScript
  if (!s) return
  var id = s.getAttribute('data-id')
  var provider = s.getAttribute('data-provider')
  if (provider === 'google') {
    window.dataLayer = window.dataLayer || []
    window.gtag = function () { window.dataLayer.push(arguments) }
    window.gtag('js', new Date())
    window.gtag('config', id)
  } else if (provider === 'matomo') {
    var q = (window._paq = window._paq || [])
    q.push(['setTrackerUrl', s.getAttribute('data-url') + 'matomo.php'])
    q.push(['setSiteId', id])
    q.push(['trackPageView'])
    q.push(['enableLinkTracking'])
  }
})()
