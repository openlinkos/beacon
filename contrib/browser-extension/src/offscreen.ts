// The offscreen document (Chrome and Edge): a service worker has no clipboard, so the background opens
// this page to empty the clipboard 30 seconds after a secret was copied.

chrome.runtime.onMessage.addListener((msg: { type?: string; target?: string }) => {
  if (msg.target !== 'offscreen' || msg.type !== 'offscreenClear') return
  const onCopy = (e: ClipboardEvent) => {
    e.clipboardData?.setData('text/plain', '')
    e.preventDefault()
  }
  document.addEventListener('copy', onCopy)
  try {
    document.execCommand('copy')
  } finally {
    document.removeEventListener('copy', onCopy)
  }
})
