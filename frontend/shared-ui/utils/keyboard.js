export const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

export function isEditableTarget(target) {
  return target?.isContentEditable || target?.tagName === 'INPUT' || target?.tagName === 'TEXTAREA'
}

// Some input methods send key code 229 before the browser sets isComposing.
export function shouldIgnoreShortcut(event) {
  return event.defaultPrevented || event.isComposing || event.keyCode === 229 || (event.ctrlKey && event.metaKey)
}

// macOS text fields use Control for editing commands such as Ctrl+K and Ctrl+P.
export function hasCommandModifier(event) {
  if (event.altKey) return false
  if (isMac && isEditableTarget(event.target)) return event.metaKey
  return event.ctrlKey || event.metaKey
}
