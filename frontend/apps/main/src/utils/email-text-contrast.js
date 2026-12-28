import { contrastRatioRGB } from '@shared-ui/utils/color'

// WCAG AA minimum contrast for body text.
const MIN_CONTRAST = 4.5
const COMPUTED_COLOR = /^rgba?\(([\d.]+), ([\d.]+), ([\d.]+)(?:, ([\d.]+))?\)$/

// Recolors dark-theme email text that is hard to read on the background behind it, and returns a function that undoes it.
export function fixUnreadableText(root) {
  // Each element's surface is kept for its descendants, so a deeply nested email is read once per element.
  const surfaces = new Map()
  const themeText = parseColor(getComputedStyle(root).color)
  const themeSurface = surfaceBehind(root, root, surfaces)?.color
  if (!themeText || !themeSurface) return () => {}

  // Every color is read before any is written, so the browser recalculates styles once.
  const changes = []
  const recolored = new Set()
  const underRecolored = new Map()
  for (const el of root.querySelectorAll('*:not(style)')) {
    if (!paintsText(el)) continue
    const computed = getComputedStyle(el).color
    const color = parseColor(computed)
    if (!color) continue
    // Fully see-through text was hidden by the sender and stays hidden.
    if (color[3] === 0) continue
    const surface = surfaceBehind(el, root, surfaces)
    const readable = surface ? readableTextColor(color, surface, themeText, themeSurface) : null
    if (readable) {
      recolored.add(el)
      changes.push(colorChange(el, toCSS(readable)))
      continue
    }
    // Readable text keeps its own color when a recolored ancestor would otherwise pass a new one down.
    if (hasRecoloredAncestor(el, root, recolored, underRecolored))
      changes.push(colorChange(el, computed))
  }
  for (const { el, color } of changes) el.style.setProperty('color', color, 'important')
  return () => {
    for (const { el, value, priority } of changes) el.style.setProperty('color', value, priority)
  }
}

// Picks a readable [r, g, b] for text on the surface behind it, or returns null when the text keeps its color.
export function readableTextColor(color, surface, themeText, themeSurface) {
  if (surface.image) {
    // An image cannot be measured, so text the sender colored over one is left as designed.
    if (!sameColor(color, themeText)) return null
    // A gradient always paints, and uncolored text on it gets a dark color, as a mail client would show it.
    if (surface.image === 'gradient') return themeSurface
  }

  // Uncolored text over a picture is measured against the color under it, because a picture may not load or cover the text.
  const background = surface.color
  const visible = blend(color, background)
  if (contrastRatioRGB(visible, background) >= MIN_CONTRAST) return null

  const flipped = flipLightness(visible)
  if (contrastRatioRGB(flipped, background) >= MIN_CONTRAST) return flipped

  const textContrast = contrastRatioRGB(themeText, background)
  const surfaceContrast = contrastRatioRGB(themeSurface, background)
  const target = textContrast > surfaceContrast ? themeText : themeSurface
  // Mixing in the theme color a quarter at a time keeps as much of the text's hue as readability allows.
  for (const share of [0.25, 0.5, 0.75]) {
    const mixed = blend([target[0], target[1], target[2], share], flipped)
    if (contrastRatioRGB(mixed, background) >= MIN_CONTRAST) return mixed
  }
  return target
}

// Returns the solid [r, g, b] under an element and the image the email paints over it: null, 'gradient' or 'picture'.
function surfaceBehind(el, root, surfaces) {
  const unread = []
  let node = el
  while (node && !surfaces.has(node)) {
    unread.push(node)
    // An email sits in a frame, and the page shows through where the email sets no background.
    node = node.parentElement ?? node.ownerDocument.defaultView?.frameElement
  }
  // The browser paints white behind a page that sets no background.
  let under = node ? surfaces.get(node) : { color: [255, 255, 255], image: null }
  for (let i = unread.length - 1; i >= 0; i--) {
    under = paintOver(unread[i], root, under)
    surfaces.set(unread[i], under)
  }
  return under
}

// Adds one element's background to the surface under it, or returns null when a background cannot be read.
function paintOver(el, root, under) {
  const style = getComputedStyle(el)
  const color = parseColor(style.backgroundColor)
  if (!color) return null
  let image = null
  if (style.backgroundImage !== 'none' && root.contains(el)) {
    image = style.backgroundImage.startsWith('url(') ? 'picture' : 'gradient'
  }
  // A solid background hides everything under it.
  if (color[3] === 1) return { color: color.slice(0, 3), image }
  if (!under) return null
  return {
    color: color[3] === 0 ? under.color : blend(color, under.color),
    image: image || under.image
  }
}

// Reads a computed style color into [r, g, b, alpha], or returns null for formats other than rgb() and rgba().
function parseColor(value) {
  const match = COMPUTED_COLOR.exec(value)
  if (!match) return null
  const alpha = match[4] === undefined ? 1 : Number(match[4])
  return [Number(match[1]), Number(match[2]), Number(match[3]), alpha]
}

// Records the color to set on an element together with the inline value needed to undo it.
function colorChange(el, color) {
  return {
    el,
    color,
    value: el.style.getPropertyValue('color'),
    priority: el.style.getPropertyPriority('color')
  }
}

// True when an ancestor inside root was recolored. Answers are kept per element, because ancestors are visited before their descendants.
function hasRecoloredAncestor(el, root, recolored, underRecolored) {
  const unread = []
  let node = el.parentElement
  while (node && node !== root && !underRecolored.has(node)) {
    unread.push(node)
    node = node.parentElement
  }
  let found = node && node !== root ? underRecolored.get(node) : false
  for (let i = unread.length - 1; i >= 0; i--) {
    found = found || recolored.has(unread[i])
    underRecolored.set(unread[i], found)
  }
  return found
}

// True for an element that draws text in its own color: direct text, or the marker of a list item.
function paintsText(el) {
  if (el.tagName === 'LI') return true
  for (const node of el.childNodes) {
    if (node.nodeType === Node.TEXT_NODE && node.nodeValue.trim()) return true
  }
  return false
}

// Flattens a see-through color onto the solid color behind it.
function blend([r, g, b, alpha = 1], [underR, underG, underB]) {
  return [
    r * alpha + underR * (1 - alpha),
    g * alpha + underG * (1 - alpha),
    b * alpha + underB * (1 - alpha)
  ]
}

// Mirrors a color's lightness and keeps its hue, so black turns white and dark blue turns light blue.
function flipLightness([r, g, b]) {
  const shift = 255 - Math.max(r, g, b) - Math.min(r, g, b)
  return [r + shift, g + shift, b + shift]
}

function sameColor(a, b) {
  return a[0] === b[0] && a[1] === b[1] && a[2] === b[2] && (a[3] ?? 1) === (b[3] ?? 1)
}

function toCSS([r, g, b]) {
  return `rgb(${Math.round(r)}, ${Math.round(g)}, ${Math.round(b)})`
}
