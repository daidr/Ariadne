// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import { api } from '../api'
import DocumentBody from './DocumentBody.vue'

const url = '/api/files/fil_mountains'

test('read-only documents render Markdown and resized images without editing controls', async () => {
  const content = [
    `![山景](${url} "清晨")`,
    `<figure style="width: 62.5%"><img src="${url}" alt="" title="A &amp; B"></figure>`,
  ].join('\n\n')
  const wrapper = mount(DocumentBody, {
    props: { projectId: 'project', content, readonly: true },
    attachTo: document.body,
  })
  try {
    await flushPromises()
    const images = wrapper.findAll('.dou-editor-image')
    expect(images.map((image) => image.get('img').attributes('src'))).toEqual([url, url])
    expect(images.map((image) => image.get('figcaption').text())).toEqual(['清晨', 'A & B'])
    expect(images[0]!.get('img').attributes('alt')).toBe('山景')
    expect(images[1]!.get('figure').element.style.width).toBe('62.5%')
    expect(
      wrapper.find('.dou-editor-image__handle, .dou-editor-image__caption-input').exists(),
    ).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

test('pasting an image uploads it to the active project and replaces the local preview', async () => {
  const file = new File(['png'], 'view.png', { type: 'image/png' })
  const upload = vi.spyOn(api, 'uploadFile').mockResolvedValue({
    file: { id: 'fil_mountains', url, mime: file.type, size: file.size },
  })
  const wrapper = mount(DocumentBody, {
    props: { projectId: 'project', content: '正文', readonly: false },
    attachTo: document.body,
  })
  try {
    await flushPromises()
    const event = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(event, 'clipboardData', { value: { files: [file], getData: () => '' } })
    wrapper.get('.ProseMirror').element.dispatchEvent(event)
    await flushPromises()
    expect(upload).toHaveBeenCalledWith('project', file)
    expect(wrapper.get('.dou-editor-image img').attributes('src')).toBe(url)
    expect(wrapper.find('.dou-editor-image__caption-input').exists()).toBe(true)
  } finally {
    wrapper.unmount()
    upload.mockRestore()
  }
})
