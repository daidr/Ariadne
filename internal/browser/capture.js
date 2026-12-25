// oxlint-disable-next-line no-unused-vars -- embedded by media.go
function captureTab(streamId, width, height, local, fps = 60) {
  // A large fixed ideal can make Chrome supersample a second time (e.g.
  // 3840×2400 for a 1280×800 tab). Bound both axes at the capture source.
  const density = Math.max(1, Math.min(local ? 2 : 1.5, 2560 / width, 1600 / height))
  const pixels = (size) => {
    const max = 2 * Math.floor((size * density) / 2)
    return { ideal: max, max }
  }
  const captureSize = { width: pixels(width), height: pixels(height) }
  const source = { chromeMediaSource: 'tab', chromeMediaSourceId: streamId }
  const capture = navigator.mediaDevices.getUserMedia({
    audio: { mandatory: source },
    video: {
      mandatory: {
        ...source,
        maxWidth: captureSize.width.max,
        maxHeight: captureSize.height.max,
        maxFrameRate: fps,
      },
    },
  })
  return { capture, captureSize }
}
