/* eslint-env node */
// Reads brand/brand.json and turns it into what the frontend build needs: the theme variables of
// the brand colour (light and dark), the font family and the theme-color of the browser bar.
// tailwind.config.cjs hands the variables to main.scss; vite.config.js fills index.html and the manifest.
const crypto = require('crypto')
const fs = require('fs')
const path = require('path')

const BRAND_FILE = path.resolve(__dirname, '../brand/brand.json')

// Minimum contrast between the brand colour and the text drawn on it (WCAG AA for normal text).
const MIN_CONTRAST = 4.5

// Light neutrals are pure greys. Dark neutrals carry a faint tint of the brand hue: each entry
// is [hue offset from the primary hue, saturation %, lightness %]. With the default green
// (hue 152) they give the hand-picked values the dark theme had before brand.json.
const DARK_NEUTRALS = {
  background: [-32, 2.6, 7.6],
  foreground: [-2, 6, 93],
  'foreground-lighter': [-2, 1, 60],
  card: [-32, 2, 10],
  popover: [-32, 2, 12],
  secondary: [-2, 3, 12],
  muted: [-2, 3, 13],
  'muted-foreground': [-32, 1, 74],
  accent: [-2, 3, 15],
  border: [-2, 2, 16],
  input: [-2, 2, 19],
  canvas: [-32, 3, 4]
}

const FAMILY = /^[A-Za-z][A-Za-z0-9_-]*( [A-Za-z][A-Za-z0-9_-]*)*$/
const CSS_WIDE_KEYWORDS = ['inherit', 'initial', 'unset', 'revert', 'revert-layer', 'default']

const LIGHT_TEXT = { h: 0, s: 0, l: 100 }
const LIGHT_INK = { h: 0, s: 0, l: 1 }

const round = (n) => Math.round(n * 10) / 10
const clamp = (n, lo, hi) => Math.min(hi, Math.max(lo, n))
const wrapHue = (h) => ((h % 360) + 360) % 360

/** "H S% L%", the form the theme variables hold (used as hsl(var(--x))). */
const format = ({ h, s, l }) => `${round(h)} ${round(s)}% ${round(l)}%`

/**
 * Parses "#2f6a4e", "#36a", "hsl(152 39% 30%)", "hsl(152, 39%, 30%)" or "152 39% 30%".
 * @returns {{h: number, s: number, l: number}}
 */
function parseColor(value, name = 'color') {
  const str = String(value ?? '').trim()
  const hex = str.match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i)
  if (hex) {
    let digits = hex[1]
    if (digits.length === 3) digits = [...digits].map((c) => c + c).join('')
    const [r, g, b] = [0, 2, 4].map((i) => parseInt(digits.slice(i, i + 2), 16) / 255)
    return rgbToHsl(r, g, b)
  }
  const hsl = str.match(/^(?:hsl\(\s*)?(-?[\d.]+)(?:deg)?[\s,]+([\d.]+)%[\s,]+([\d.]+)%\s*\)?$/i)
  if (hsl && str.toLowerCase().startsWith('hsl(') === str.endsWith(')')) {
    const [h, s, l] = hsl.slice(1).map(Number)
    if (s <= 100 && l <= 100) return { h: wrapHue(h), s, l }
  }
  throw new Error(
    `brand.json: ${name} "${str}" is not a colour. Use "#2f6a4e", "hsl(152 39% 30%)" or "152 39% 30%".`
  )
}

function rgbToHsl(r, g, b) {
  const max = Math.max(r, g, b)
  const min = Math.min(r, g, b)
  const l = (max + min) / 2
  if (max === min) return { h: 0, s: 0, l: round(l * 100) }
  const d = max - min
  const s = l > 0.5 ? d / (2 - max - min) : d / (max + min)
  let h
  if (max === r) h = (g - b) / d + (g < b ? 6 : 0)
  else if (max === g) h = (b - r) / d + 2
  else h = (r - g) / d + 4
  return { h: round(h * 60), s: round(s * 100), l: round(l * 100) }
}

function hslToRgb({ h, s, l }) {
  s /= 100
  l /= 100
  const k = (n) => (n + h / 30) % 12
  const a = s * Math.min(l, 1 - l)
  const f = (n) => l - a * Math.max(-1, Math.min(k(n) - 3, Math.min(9 - k(n), 1)))
  return [f(0), f(8), f(4)]
}

function luminance(color) {
  const [r, g, b] = hslToRgb(color).map((c) =>
    c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4)
  )
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** WCAG contrast ratio between two colours, from 1 to 21. */
function contrast(a, b) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi + 0.05) / (lo + 0.05)
}

const better = (bg, a, b) => (contrast(bg, a) >= contrast(bg, b) ? a : b)

function darkNeutrals(hue, mode) {
  const out = {}
  for (const [name, [offset, s, l]] of Object.entries(DARK_NEUTRALS)) {
    out[name] = mode === 'neutral' ? { h: 0, s: 0, l } : { h: wrapHue(hue + offset), s, l }
  }
  return out
}

/** Reads and checks brand.json. */
function loadBrand(file = BRAND_FILE) {
  let brand
  try {
    brand = JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch (err) {
    throw new Error(`brand.json: ${err.message}`)
  }
  if (!brand?.color?.primary) throw new Error('brand.json: color.primary is required')
  // The family is written without quotes in CSS, so each word must be a CSS identifier: quoted,
  // "system-ui" would name a font called system-ui instead of the system font.
  const family = brand?.font?.family ?? ''
  if (
    family.length > 64 ||
    !FAMILY.test(family) ||
    CSS_WIDE_KEYWORDS.includes(family.toLowerCase())
  ) {
    throw new Error(
      `brand.json: font.family "${family}": words of letters, digits, '-' or '_' that start with a letter`
    )
  }
  return brand
}

/**
 * Works out the theme from the brand.
 * @returns {{light: Object<string,string>, dark: Object<string,string>, themeColor: string, fontFamily: string, warnings: string[]}}
 */
function brandTheme(brand) {
  const c = brand.color
  const mode = c.dark_neutrals ?? 'tinted'
  if (mode !== 'tinted' && mode !== 'neutral') {
    throw new Error(`brand.json: color.dark_neutrals "${mode}": "tinted" or "neutral"`)
  }
  const primary = parseColor(c.primary, 'color.primary')
  const neutrals = darkNeutrals(primary.h, mode)

  // Dark mode needs a lighter brand colour to stand out on the dark background.
  let primaryDark
  if (c.primary_dark) {
    primaryDark = parseColor(c.primary_dark, 'color.primary_dark')
  } else {
    primaryDark = { h: primary.h, s: clamp(primary.s * 1.5, 0, 90), l: 54 }
    while (primaryDark.l < 90 && contrast(primaryDark, neutrals.background) < MIN_CONTRAST)
      primaryDark.l += 2
  }
  const ring = c.ring
    ? parseColor(c.ring, 'color.ring')
    : { h: primary.h, s: clamp(primary.s + 2, 0, 100), l: clamp(primary.l + 15, 0, 85) }
  const ringDark = c.ring_dark
    ? parseColor(c.ring_dark, 'color.ring_dark')
    : {
        h: primaryDark.h,
        s: clamp(primaryDark.s - 13, 0, 100),
        l: clamp(primaryDark.l - 21, 15, 100)
      }

  // Text on the brand colour: white or near-black in light mode; the dark background or the light
  // foreground in dark mode. Whichever reads better.
  const onPrimary = better(primary, LIGHT_TEXT, LIGHT_INK)
  const onPrimaryDark = better(primaryDark, neutrals.background, neutrals.foreground)

  const warnings = []
  for (const [name, bg, fg] of [
    ['color.primary', primary, onPrimary],
    ['color.primary_dark', primaryDark, onPrimaryDark]
  ]) {
    const ratio = contrast(bg, fg)
    if (ratio < MIN_CONTRAST) {
      warnings.push(
        `brand.json: text on ${name} has a contrast of ${ratio.toFixed(2)}:1, below ${MIN_CONTRAST}:1. Make the colour darker or lighter.`
      )
    }
  }

  const light = {
    primary: format(primary),
    'primary-foreground': format(onPrimary),
    ring: format(ring),
    'sidebar-primary': format(primary),
    'sidebar-primary-foreground': format(onPrimary),
    'sidebar-ring': format(ring)
  }

  const n = Object.fromEntries(Object.entries(neutrals).map(([k, v]) => [k, format(v)]))
  const dark = {
    background: n.background,
    foreground: n.foreground,
    'foreground-lighter': n['foreground-lighter'],
    card: n.card,
    'card-foreground': n.foreground,
    popover: n.popover,
    'popover-foreground': n.foreground,
    primary: format(primaryDark),
    'primary-foreground': format(onPrimaryDark),
    secondary: n.secondary,
    'secondary-foreground': n.foreground,
    muted: n.muted,
    'muted-foreground': n['muted-foreground'],
    accent: n.accent,
    'accent-foreground': n.foreground,
    border: n.border,
    input: n.input,
    ring: format(ringDark),
    canvas: n.canvas,
    'sidebar-background': n.background,
    'sidebar-foreground': n.foreground,
    'sidebar-primary': format(primaryDark),
    'sidebar-primary-foreground': format(onPrimaryDark),
    'sidebar-accent': n.accent,
    'sidebar-accent-foreground': n.foreground,
    'sidebar-border': n.border,
    'sidebar-ring': format(ringDark)
  }

  return {
    light,
    dark,
    themeColor: `hsl(${format(primary)})`,
    fontFamily: brand.font.family,
    warnings
  }
}

/** The page's preload of the upright font file, or "" with no files. */
function fontPreloadTag(brand) {
  const files = brand.font.files ?? []
  const file = files.find((f) => f.style === 'normal') ?? files[0]
  if (!file) return ''
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.(woff2|woff|ttf|otf)$/.test(file.file)) {
    throw new Error(
      `brand.json: font file "${file.file}" is not a .woff2, .woff, .ttf or .otf file name`
    )
  }
  const ext = file.file.split('.').pop()
  return `<link rel="preload" href="/static/public/static/fonts/${file.file}" as="font" type="font/${ext}" crossorigin>`
}

/** Short hash of the font settings, to bust the cache of fonts.css when they change. */
function fontsVersion(brand) {
  return crypto.createHash('sha1').update(JSON.stringify(brand.font)).digest('hex').slice(0, 8)
}

/** The web app manifest with the brand's theme-color. */
function brandManifest(text, theme) {
  const manifest = JSON.parse(text)
  manifest.theme_color = theme.themeColor
  return JSON.stringify(manifest, null, 2) + '\n'
}

/**
 * Vite plugin: fills %BRAND_THEME_COLOR%, %BRAND_FONTS_VERSION% and <!-- brand:font-preload -->
 * in index.html and sets theme_color in manifest.webmanifest, in dev and in the build.
 */
function brandVitePlugin(file = BRAND_FILE) {
  const load = () => {
    const brand = loadBrand(file)
    return { brand, theme: brandTheme(brand) }
  }
  return {
    name: 'libredesk-brand',
    transformIndexHtml(html) {
      const { brand, theme } = load()
      return html
        .replaceAll('%BRAND_THEME_COLOR%', theme.themeColor)
        .replaceAll('%BRAND_FONTS_VERSION%', fontsVersion(brand))
        .replace('<!-- brand:font-preload -->', fontPreloadTag(brand))
    },
    configureServer(server) {
      server.middlewares.use('/manifest.webmanifest', (req, res, next) => {
        const src = path.join(server.config.publicDir, 'manifest.webmanifest')
        if (!fs.existsSync(src)) return next()
        res.setHeader('Content-Type', 'application/manifest+json')
        res.end(brandManifest(fs.readFileSync(src, 'utf8'), load().theme))
      })
    },
    writeBundle(options) {
      const out = path.join(options.dir, 'manifest.webmanifest')
      if (fs.existsSync(out))
        fs.writeFileSync(out, brandManifest(fs.readFileSync(out, 'utf8'), load().theme))
    }
  }
}

module.exports = {
  brandVitePlugin,
  brandManifest,
  fontsVersion,
  BRAND_FILE,
  MIN_CONTRAST,
  loadBrand,
  brandTheme,
  fontPreloadTag,
  parseColor,
  contrast,
  format
}
