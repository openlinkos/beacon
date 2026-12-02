// A status page reads itself again every so many seconds (data-refresh on <body>) without a reload: it
// fetches its own address and puts the new <main> in place of the old one, keeping where the reader has
// scrolled to and which day histories are open. It waits while the tab is hidden and catches up when it
// is shown again. Without script the page is the same, only not refreshed. Served from Beacon, so the
// pages' Content-Security-Policy (script-src 'self') allows it and nothing else.
(function () {
  'use strict'
  var every = parseInt(document.body.getAttribute('data-refresh'), 10)
  if (!(every >= 10) || !window.fetch || !window.DOMParser) return
  var timer = 0
  var last = Date.now()
  var busy = false

  function schedule() {
    clearTimeout(timer)
    timer = setTimeout(refresh, Math.max(every * 1000 - (Date.now() - last), 1000))
  }

  // openKeys names the open <details> by the element with an id around them and their class.
  function openKeys(root) {
    var keys = {}
    root.querySelectorAll('details[open]').forEach(function (d) {
      var owner = d.parentElement && d.parentElement.closest('[id]')
      keys[(owner ? owner.id : '') + ' ' + d.className] = true
    })
    return keys
  }

  function refresh() {
    if (document.hidden || busy) return
    busy = true
    fetch(location.href, { credentials: 'same-origin', cache: 'no-cache', headers: { Accept: 'text/html' } })
      .then(function (r) {
        if (!r.ok) throw new Error('HTTP ' + r.status)
        return r.text()
      })
      .then(function (html) {
        var next = new DOMParser().parseFromString(html, 'text/html').getElementById('main')
        var cur = document.getElementById('main')
        if (!next || !cur || next.innerHTML === cur.innerHTML) return
        var open = openKeys(cur)
        var x = window.scrollX
        var y = window.scrollY
        var nodes = []
        next.childNodes.forEach(function (n) { nodes.push(document.importNode(n, true)) })
        cur.replaceChildren.apply(cur, nodes)
        cur.querySelectorAll('details').forEach(function (d) {
          var owner = d.parentElement && d.parentElement.closest('[id]')
          if (open[(owner ? owner.id : '') + ' ' + d.className]) d.open = true
        })
        window.scrollTo(x, y)
      })
      .catch(function () { /* offline or the page is gone: try again next time */ })
      .then(function () {
        busy = false
        last = Date.now()
        schedule()
      })
  }

  document.addEventListener('visibilitychange', function () {
    if (!document.hidden && Date.now() - last >= every * 1000) refresh()
    else if (!document.hidden) schedule()
  })
  schedule()
})()
