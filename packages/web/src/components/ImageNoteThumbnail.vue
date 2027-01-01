<script setup lang="ts">
import type { ImageNote } from '@ariadne/core'
import { useTemplateRef, watchEffect } from 'vue'
const props = defineProps<{ src: string; note: ImageNote }>()
const canvas = useTemplateRef<HTMLCanvasElement>('canvas')

const offset = (center: number, size: number, space: number) =>
  size < space ? (space - size) / 2 : Math.min(0, Math.max(space - size, space / 2 - center * size))

// Leave context around the selection, even when it touches a corner.
watchEffect((cleanup) => {
  const { src, note } = props
  const ctx = canvas.value?.getContext('2d')
  if (!ctx) return
  ctx.clearRect(0, 0, 104, 76)
  const image = new Image()
  const paint = () => {
    const width = image.naturalWidth,
      height = image.naturalHeight
    const scale = Math.min(
      96 / (width * Math.max(0.22, note.w * 1.3)),
      68 / (height * Math.max(0.22, note.h * 1.3)),
    )
    const w = width * scale,
      h = height * scale
    const dx = 4 + offset(note.x + note.w / 2, w, 96),
      dy = 4 + offset(note.y + note.h / 2, h, 68)
    ctx.drawImage(image, dx, dy, w, h)
    const x = dx + note.x * w,
      y = dy + note.y * h
    ctx.strokeStyle = 'white'
    ctx.lineWidth = 6
    ctx.fillStyle = '#4168ff'
    if (!note.w) {
      ctx.beginPath()
      ctx.arc(x, y, 7, 0, 2 * Math.PI)
      ctx.stroke()
      ctx.fill()
      return
    }
    ctx.strokeRect(x, y, note.w * w, note.h * h)
    ctx.strokeStyle = '#4168ff'
    ctx.lineWidth = 3
    ctx.strokeRect(x, y, note.w * w, note.h * h)
  }
  image.addEventListener('load', paint)
  cleanup(() => image.removeEventListener('load', paint))
  image.src = src
})
</script>
<template><canvas ref="canvas" width="104" height="76" aria-hidden="true" /></template>
