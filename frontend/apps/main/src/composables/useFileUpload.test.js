import { beforeEach, expect, test, vi } from 'vitest'
import { useFileUpload } from './useFileUpload'

const { uploadMedia } = vi.hoisted(() => ({ uploadMedia: vi.fn() }))
vi.mock('@main/api', () => ({ default: { uploadMedia } }))
vi.mock('./useEmitter', () => ({ useEmitter: () => ({ emit: vi.fn() }) }))

let uploads
const finish = async (index) => {
  uploads[index].resolve({ data: { data: { uuid: `file-${index}` } } })
  await new Promise((resolve) => setTimeout(resolve))
}

beforeEach(() => {
  uploads = []
  uploadMedia.mockImplementation(() => {
    uploads.push(Promise.withResolvers())
    return uploads.at(-1).promise
  })
})

test('adds files in the order they were picked', async () => {
  const { uploadFiles, mediaFiles, isUploading } = useFileUpload()
  uploadFiles([new File(['a'], 'a.png'), new File(['b'], 'b.png')])
  await finish(1)
  expect(mediaFiles.value).toEqual([])
  expect(isUploading.value).toBe(true)
  await finish(0)
  expect(mediaFiles.value.map((file) => file.uuid)).toEqual(['file-0', 'file-1'])
  expect(isUploading.value).toBe(false)
})

test('keeps uploading until a second file with the same name finishes', async () => {
  const { uploadFiles, mediaFiles, isUploading } = useFileUpload()
  uploadFiles([new File(['a'], 'image.png')])
  uploadFiles([new File(['b'], 'image.png')])
  await finish(0)
  expect(isUploading.value).toBe(true)
  await finish(1)
  expect(mediaFiles.value).toHaveLength(2)
  expect(isUploading.value).toBe(false)
})

test('drops a file when another draft opened during its upload', async () => {
  let draft = 'first'
  const { uploadFiles, mediaFiles, isUploading } = useFileUpload({ getDraftKey: () => draft })
  uploadFiles([new File(['a'], 'a.png')])
  draft = 'second'
  uploadFiles([new File(['b'], 'b.png')])
  await finish(0)
  await finish(1)
  expect(mediaFiles.value.map((file) => file.uuid)).toEqual(['file-1'])
  expect(isUploading.value).toBe(false)
})
