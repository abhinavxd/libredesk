export const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

const nonTextInputs = new Set(['button', 'checkbox', 'color', 'file', 'hidden', 'image', 'radio', 'range', 'reset', 'submit'])

export function isEditableTarget(target) {
  if (target?.tagName === 'INPUT') return !nonTextInputs.has(target.type)
  return target?.isContentEditable || target?.tagName === 'TEXTAREA'
}

// Some input methods send key code 229 before the browser sets isComposing.
export function shouldIgnoreShortcut(event) {
  return event.defaultPrevented || event.isComposing || event.keyCode === 229 || (event.ctrlKey && event.metaKey)
}

// Layouts without Latin letters, such as Russian, use the letter printed on the physical key.
export function shortcutKey(event) {
  const key = event.key.toLowerCase()
  return /^[ -~]+$/.test(key) ? key : event.code.replace(/^Key/, '').toLowerCase()
}

// macOS text fields use Control for editing commands such as Ctrl+K and Ctrl+P.
export function hasCommandModifier(event) {
  if (event.altKey) return false
  if (isMac && isEditableTarget(event.target)) return event.metaKey
  return event.ctrlKey || event.metaKey
}
