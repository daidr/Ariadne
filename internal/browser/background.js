// The background worker is installed per capture. Do not accept messages
// from any page or request capture of the whole desktop.
// oxlint-disable-next-line no-undef
chrome.action.onClicked.addListener(async (tab) => {
  await chrome.offscreen.createDocument({
    url: 'capture.html',
    reasons: ['USER_MEDIA'],
    justification: 'Encode the selected Ariadne tab and its audio',
  })
  const stream = await chrome.tabCapture.getMediaStreamId({ targetTabId: tab.id })
  await chrome.runtime.sendMessage({ stream, tabId: tab.id })
})

// A stream ID is single-use. Only our own offscreen document can request a
// replacement for its tab, even after the extension worker has gone idle.
chrome.runtime.onMessage.addListener((message, sender, respond) => {
  if (sender.url !== chrome.runtime.getURL('capture.html') || !Number.isInteger(message?.recapture))
    return
  chrome.tabCapture
    .getMediaStreamId({ targetTabId: message.recapture })
    .then(respond, () => respond(null))
  return true
})
