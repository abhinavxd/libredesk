// Updates carry the full attribute map, so merging it would keep attributes that were removed.
const REPLACED_KEYS = ['custom_attributes']
// Merging into these would change every object on the page.
const UNSAFE_KEYS = ['__proto__', 'constructor', 'prototype']

export function deepMerge (target, source) {
  for (const key of Object.keys(source)) {
    if (UNSAFE_KEYS.includes(key)) continue
    const val = source[key]
    if (!REPLACED_KEYS.includes(key) && val !== null && typeof val === 'object' && !Array.isArray(val) && typeof target[key] === 'object' && target[key] !== null) {
      deepMerge(target[key], val)
    } else {
      target[key] = val
    }
  }
}
