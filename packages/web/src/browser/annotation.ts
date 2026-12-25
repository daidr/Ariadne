import type { BrowserNote } from '@ariadne/core'
import { t } from '../i18n'

// Burn the exact viewport-relative bounds into the submitted copy. The original
// browser frame is never painted over or fetched again when sending the message.
export async function annotationFile(src: string, selection: BrowserNote, names: string[]) {
  const img = new Image()
  img.src = src
  await img.decode()
  const canvas = document.createElement('canvas')
  canvas.width = img.naturalWidth
  canvas.height = img.naturalHeight
  const ctx = canvas.getContext('2d')!
  ctx.drawImage(img, 0, 0)
  ctx.scale(canvas.width / selection.width, canvas.height / selection.height)
  const { x, y, w, h } = selection.rect
  ctx.lineJoin = 'round'
  ctx.lineWidth = 5
  ctx.strokeStyle = '#fff'
  ctx.strokeRect(x, y, w, h)
  ctx.lineWidth = 3
  ctx.strokeStyle = '#e33f31'
  ctx.strokeRect(x, y, w, h)
  const blob = await new Promise<Blob>((resolve, reject) =>
    canvas.toBlob(
      (b) => (b ? resolve(b) : reject(new Error('Screenshot encoding failed'))),
      'image/jpeg',
      0.93,
    ),
  )
  let index = 1
  const name = () => t('browser.note') + ' ' + index + '.jpg'
  while (names.includes(name())) index++
  return new File([blob], name(), {
    type: 'image/jpeg',
  })
}
