import { describe, expect, it } from 'vitest'
import { z } from 'zod'
import { normalizeFormPath, toTypedSchema, useZodMessages } from './zodSchema'

describe('toTypedSchema (zod 4)', () => {
  const required = 'Obligatorio'
  const schema = toTypedSchema(
    z
      .object({
        name: z.string({ error: required }).min(1, { message: required }),
        port: z.number({ error: (issue) => (issue.input === undefined ? required : 'Número') }),
        tags: z.array(z.object({ label: z.string().min(2, { message: 'Corta' }) })).default([]),
        contact: z.union([z.object({ email: z.email({ message: 'Email' }) }), z.object({ phone: z.string().min(5, { message: 'Teléfono' }) })]).optional(),
        mode: z.string().default('auto'),
        note: z.string().optional()
      })
      .superRefine((data, ctx) => {
        if (data.name === 'admin') ctx.addIssue({ code: 'custom', message: 'Reservado', path: ['name'] })
      })
  )

  it('returns the parsed value when valid', async () => {
    const res = await schema.parse({ name: 'Ana', port: 25 })
    expect(res.errors).toEqual([])
    expect(res.value).toMatchObject({ name: 'Ana', port: 25, tags: [], mode: 'auto' })
  })

  it('groups the translated messages by field path', async () => {
    const res = await schema.parse({ port: 'x', tags: [{ label: 'a' }] })
    const byPath = Object.fromEntries(res.errors.map((e) => [e.path, e.errors]))
    expect(byPath.name).toEqual([required])
    expect(byPath.port).toEqual(['Número'])
    expect(byPath['tags[0].label']).toEqual(['Corta'])
  })

  it('tells missing from wrongly typed values', async () => {
    const res = await schema.parse({ name: 'Ana' })
    expect(res.errors.find((e) => e.path === 'port').errors).toEqual([required])
  })

  it('keeps refinements and union branches', async () => {
    const refined = await schema.parse({ name: 'admin', port: 1 })
    expect(refined.errors).toEqual([{ path: 'name', errors: ['Reservado'] }])
    const union = await schema.parse({ name: 'Ana', port: 1, contact: { phone: '1' } })
    const paths = union.errors.map((e) => e.path)
    expect(paths).toContain('contact.phone')
  })

  it('casts partial values with the schema defaults', () => {
    expect(schema.cast({ name: 'Ana' })).toMatchObject({ name: 'Ana', mode: 'auto', note: undefined })
  })

  it('describes which fields are required', () => {
    expect(schema.describe('name')).toEqual({ required: true, exists: true })
    expect(schema.describe('note')).toEqual({ required: false, exists: true })
    expect(schema.describe('tags[0].label')).toEqual({ required: true, exists: true })
    expect(schema.describe('missing')).toEqual({ required: false, exists: false })
  })

  it('formats paths the way vee-validate expects', () => {
    expect(normalizeFormPath(['items', 0, 'name'])).toBe('items[0].name')
    expect(normalizeFormPath([])).toBe('')
  })

  it('says a missing value is required, in the app language', async () => {
    useZodMessages((key) => (key === 'globals.terms.required' ? 'Requerido' : key))
    try {
      const plain = toTypedSchema(z.object({ name: z.string(), port: z.number(), label: z.string({ error: 'Propio' }) }))
      const res = await plain.parse({ port: 'x' })
      const byPath = Object.fromEntries(res.errors.map((e) => [e.path, e.errors]))
      expect(byPath.name).toEqual(['Requerido'])
      expect(byPath.port[0]).not.toBe('Requerido')
      expect(byPath.label).toEqual(['Propio'])
    } finally {
      z.config({ customError: undefined })
    }
  })
})
