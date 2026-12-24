import { expect, test } from 'vitest'
import { createFormSchema } from './formSchema'

const schema = createFormSchema((key) => key, [], 20)
const valid = { max_attachments: '5', max_attachment_size_mb: '20' }

test('attachment limits accept whole numbers and preserve the application ceiling', () => {
  expect(schema.parse(valid)).toMatchObject({ max_attachments: 5, max_attachment_size_mb: 20 })
  expect(schema.parse({ max_attachments: 100, max_attachment_size_mb: 1 })).toMatchObject({
    max_attachments: 100,
    max_attachment_size_mb: 1
  })
})

test('attachment limits reject empty, fractional, negative, and excessive values', () => {
  for (const value of ['', 0, -1, 1.5, 101]) {
    expect(schema.safeParse({ ...valid, max_attachments: value }).success).toBe(false)
  }
  for (const value of ['', 0, -1, 1.5, 21]) {
    expect(schema.safeParse({ ...valid, max_attachment_size_mb: value }).success).toBe(false)
  }
})
