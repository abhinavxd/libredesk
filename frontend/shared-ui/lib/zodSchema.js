// toTypedSchema adapts a zod 4 schema to vee-validate. It replaces @vee-validate/zod, which only
// supports zod 3, and behaves the same: errors are grouped by field path (array indexes in
// brackets), cast() fills in schema defaults, describe() says whether a field is required.
import { z } from 'zod'
import { isNotNestedPath, cleanupNonNestedPath } from 'vee-validate'

const isIndex = (value) => Number(value) >= 0

const isPlainObject = (value) => {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false
  const proto = Object.getPrototypeOf(value)
  return proto === null || proto === Object.prototype
}

function merge (target, source) {
  Object.keys(source).forEach((key) => {
    if (isPlainObject(source[key]) && isPlainObject(target[key])) {
      merge(target[key], source[key])
      return
    }
    target[key] = source[key]
  })
  return target
}

// normalizeFormPath turns ['items', 0, 'name'] into 'items[0].name', the vee-validate syntax.
export function normalizeFormPath (path) {
  if (!path.length) return ''
  let fullPath = String(path[0])
  for (let i = 1; i < path.length; i++) {
    fullPath += isIndex(path[i]) && typeof path[i] !== 'symbol' ? `[${path[i]}]` : `.${String(path[i])}`
  }
  return fullPath
}

function processIssues (issues, errors, prefix = []) {
  issues.forEach((issue) => {
    const fullPath = [...prefix, ...issue.path]
    if (issue.code === 'invalid_union' && Array.isArray(issue.errors)) {
      // Each union option failed with its own issues, relative to the union's path.
      issue.errors.forEach((optionIssues) => processIssues(optionIssues, errors, fullPath))
      if (!fullPath.length) return
    }
    const path = normalizeFormPath(fullPath)
    if (!errors[path]) errors[path] = { errors: [], path }
    errors[path].errors.push(issue.message)
  })
}

// getDefaults reads the defaults of an object schema, since zod cannot parse partial values.
function getDefaults (schema) {
  if (!(schema instanceof z.ZodObject)) return undefined
  return Object.fromEntries(
    Object.entries(schema.shape).map(([key, value]) => {
      if (value instanceof z.ZodDefault) return [key, value.parse(undefined)]
      if (value instanceof z.ZodObject) return [key, getDefaults(value)]
      return [key, undefined]
    })
  )
}

// unwrap looks through wrappers that do not change the shape: optional, nullable, default, pipes.
function unwrap (schema) {
  let current = schema
  for (let i = 0; i < 10 && current; i++) {
    if (current instanceof z.ZodOptional || current instanceof z.ZodNullable || current instanceof z.ZodDefault) {
      current = current.unwrap()
    } else if (current instanceof z.ZodPipe) {
      current = current.in
    } else {
      break
    }
  }
  return current
}

function getSchemaForPath (path, schema) {
  const root = unwrap(schema)
  if (!(root instanceof z.ZodObject)) return null
  if (isNotNestedPath(path)) return root.shape[cleanupNonNestedPath(path)] || null

  const parts = (path || '').split(/\.|\[(\d+)\]/).filter(Boolean)
  let current = root
  for (const part of parts) {
    const inner = unwrap(current)
    if (inner instanceof z.ZodObject) {
      current = inner.shape[part] || null
    } else if (isIndex(part) && inner instanceof z.ZodArray) {
      current = inner.element
    } else {
      return null
    }
    if (!current) return null
  }
  return current
}

const isOptional = (schema) => schema.safeParse(undefined).success

// useZodMessages makes a missing value fail with the translated "Required" wherever a schema gives
// no message of its own. Zod 3 said "Required"; zod 4 says "Invalid input: expected string, received
// undefined", which is no use on a form.
export function useZodMessages (t) {
  z.config({
    customError: (issue) => {
      if (issue.code === 'invalid_type' && issue.input === undefined) return t('globals.terms.required')
      return undefined
    }
  })
}

export function toTypedSchema (zodSchema, opts) {
  return {
    __type: 'VVTypedSchema',
    async parse (value) {
      const result = await zodSchema.safeParseAsync(value, opts)
      if (result.success) return { value: result.data, errors: [] }
      const errors = {}
      processIssues(result.error.issues, errors)
      return { errors: Object.values(errors) }
    },
    cast (values) {
      try {
        return zodSchema.parse(values)
      } catch {
        const defaults = getDefaults(unwrap(zodSchema))
        if (isPlainObject(defaults) && isPlainObject(values)) return merge(defaults, values)
        return values
      }
    },
    describe (path) {
      try {
        if (!path) return { required: !isOptional(zodSchema), exists: true }
        const field = getSchemaForPath(path, zodSchema)
        if (!field) return { required: false, exists: false }
        return { required: !isOptional(field), exists: true }
      } catch {
        return { required: false, exists: false }
      }
    }
  }
}
