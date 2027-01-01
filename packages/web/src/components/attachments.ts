import {
  IMAGE_TYPES,
  type Attachment,
  type BrowserNote,
  type FileType,
  type ImageType,
  type ImageNote,
} from '@ariadne/core'
import type { ChatAttachment } from 'dou-ui'
import { onBeforeUnmount, ref, type Ref } from 'vue'
import { api } from '../api'
import { report } from '../store'

/** A file in the input, while it uploads and once it is stored. */
export interface Draft extends ChatAttachment {
  fileId?: string
  browserNote?: BrowserNote
  imageNotes?: ImageNote[]
  failedUpload?: File
}

/** What models take at most, as `MAX_MODEL_IMAGE_BYTES` in core says. */
const MAX_MODEL_IMAGE_BYTES = 5 * 1024 * 1024
/** Larger pictures are drawn again smaller, at most this long a side. */
const MAX_SIDE = 2560

export const isInlineImage = (type: string | undefined) =>
  !!type && IMAGE_TYPES.includes(type as ImageType)

/**
 * Convert AVIF and oversized pictures to a model-compatible JPEG. Preserve
 * GIFs and originals that the browser cannot convert.
 */
async function fitForModel(file: File): Promise<Blob> {
  if (
    !isInlineImage(file.type) ||
    file.type === 'image/gif' ||
    (file.size <= MAX_MODEL_IMAGE_BYTES && file.type !== 'image/avif')
  ) {
    return file
  }
  let bitmap: ImageBitmap
  try {
    bitmap = await createImageBitmap(file)
  } catch {
    return file
  }
  try {
    for (const [side, quality] of [
      [MAX_SIDE, 0.9],
      [MAX_SIDE, 0.75],
      [1600, 0.75],
    ] as const) {
      const scale = Math.min(1, side / Math.max(bitmap.width, bitmap.height))
      const canvas = new OffscreenCanvas(
        Math.round(bitmap.width * scale),
        Math.round(bitmap.height * scale),
      )
      canvas.getContext('2d')?.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
      const blob = await canvas.convertToBlob({ type: 'image/jpeg', quality })
      if (blob.size <= MAX_MODEL_IMAGE_BYTES) return blob
    }
    return file
  } catch {
    return file
  } finally {
    bitmap.close()
  }
}

/** Let go of a picked picture's preview. */
const release = (file: ChatAttachment) => {
  if (file.url?.startsWith('blob:')) URL.revokeObjectURL(file.url)
}

/** Files added to a message before it is sent: each uploads as soon as it is added. */
export function useAttachments(
  projectId: () => string | null,
  /**
   * The files, when they are kept elsewhere: they then outlive the component, and whoever
   * keeps them lets go of their previews.
   */
  kept?: Ref<Draft[]>,
) {
  const files = kept ?? ref<Draft[]>([])
  let next = 0

  async function upload(draft: Draft, file: File) {
    const project = projectId()
    if (!project) return
    try {
      const blob = await fitForModel(file)
      const { file: stored } = await api.uploadFile(project, blob, true)
      const entry = files.value.find((item) => item.uid === draft.uid)
      if (!entry) return
      entry.fileId = stored.id
      entry.type = stored.mime
      entry.size = stored.size
      if (!entry.url && isInlineImage(stored.mime)) entry.url = stored.url
      delete entry.failedUpload
      delete entry.status
    } catch (error) {
      const index = files.value.findIndex((item) => item.uid === draft.uid)
      const entry = files.value[index]
      // Keep the source and any selections together, including an open editor.
      if (entry?.url && !entry.browserNote && isInlineImage(entry.type)) {
        entry.status = 'error'
        entry.failedUpload = file
      } else if (index >= 0) release(files.value.splice(index, 1)[0]!)
      report(error)
    }
  }

  function retry(file: Draft) {
    if (file.status !== 'error' || !file.failedUpload) return
    file.status = 'running'
    void upload(file, file.failedUpload)
  }

  function add(list: Iterable<File>, browserNote?: BrowserNote) {
    for (const file of list) {
      const draft: Draft = {
        uid: `a${Date.now().toString(36)}${next++}`,
        name: file.name || 'file',
        ...(browserNote && { browserNote }),
        size: file.size,
        type: file.type,
        status: 'running',
        ...(isInlineImage(file.type) ? { url: URL.createObjectURL(file) } : {}),
      }
      files.value.push(draft)
      void upload(draft, file)
    }
  }

  /** Every file is stored: the message can be sent with them. */
  const ready = () => files.value.every((file) => !!file.fileId)

  /** The files for a message being sent, out of the list until `settle` says how it went. */
  function take() {
    const taken = files.value
    files.value = []
    const previews = taken.flatMap((file): Attachment[] =>
      file.fileId
        ? [
            {
              fileId: file.fileId,
              name: file.name,
              mime: (file.type || 'text/plain') as FileType,
              size: file.size ?? 0,
              ...(file.browserNote && { browserNote: file.browserNote }),
              ...(file.imageNotes?.length && { imageNotes: file.imageNotes }),
            },
          ]
        : [],
    )
    return {
      attachments: previews.map(({ fileId, name, browserNote, imageNotes }) => ({
        fileId,
        name,
        ...(imageNotes && { imageNotes }),
        ...(browserNote && { browserNote }),
      })),
      previews,
      /** Sent: let go of their previews. Not sent: back in the list for another try. */
      settle(sent: boolean) {
        if (sent) taken.forEach(release)
        else files.value = [...taken, ...files.value]
      },
    }
  }

  if (!kept) onBeforeUnmount(() => files.value.forEach(release))
  return { files, add, retry, ready, take, release }
}

/** A sent message's files, as the attachment list shows them. */
export function shownAttachments(attachments: Attachment[]): Draft[] {
  return attachments.map((file) => ({
    uid: file.fileId,
    fileId: file.fileId,
    ...(file.imageNotes?.length && { imageNotes: file.imageNotes }),
    name: file.name,
    size: file.size,
    type: file.mime,
    ...(file.browserNote && { browserNote: file.browserNote }),
    ...(isInlineImage(file.mime) ? { url: `/api/files/${file.fileId}` } : {}),
  }))
}
