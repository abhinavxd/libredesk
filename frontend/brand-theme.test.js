/* eslint-env node */
import { describe, expect, it } from 'vitest'
import fs from 'fs'
import os from 'os'
import path from 'path'
import brand from './brand-theme.cjs'

const { loadBrand, brandTheme, fontPreloadTag, parseColor, contrast, format, MIN_CONTRAST } = brand

// The values main.scss had before brand.json: the default brand must give exactly these.
const BEFORE_LIGHT = {
  primary: '152 39% 30%',
  'primary-foreground': '0 0% 100%',
  ring: '151 41% 45%',
  'sidebar-primary': '152 39% 30%',
  'sidebar-primary-foreground': '0 0% 100%',
  'sidebar-ring': '151 41% 45%'
}
const BEFORE_DARK = {
  background: '120 2.6% 7.6%',
  foreground: '150 6% 93%',
  'foreground-lighter': '150 1% 60%',
  card: '120 2% 10%',
  'card-foreground': '150 6% 93%',
  popover: '120 2% 12%',
  'popover-foreground': '150 6% 93%',
  primary: '152 58% 54%',
  'primary-foreground': '120 2.6% 7.6%',
  secondary: '150 3% 12%',
  'secondary-foreground': '150 6% 93%',
  muted: '150 3% 13%',
  'muted-foreground': '120 1% 74%',
  accent: '150 3% 15%',
  'accent-foreground': '150 6% 93%',
  border: '150 2% 16%',
  input: '150 2% 19%',
  ring: '152 45% 33%',
  canvas: '120 3% 4%',
  'sidebar-background': '120 2.6% 7.6%',
  'sidebar-foreground': '150 6% 93%',
  'sidebar-primary': '152 58% 54%',
  'sidebar-primary-foreground': '120 2.6% 7.6%',
  'sidebar-accent': '150 3% 15%',
  'sidebar-accent-foreground': '150 6% 93%',
  'sidebar-border': '150 2% 16%',
  'sidebar-ring': '152 45% 33%'
}

describe('brand-theme', () => {
  it('reproduces the previous theme with the default brand.json', () => {
    const theme = brandTheme(loadBrand())
    expect(theme.light).toEqual(BEFORE_LIGHT)
    expect(theme.dark).toEqual(BEFORE_DARK)
    expect(theme.themeColor).toBe('hsl(152 39% 30%)')
    expect(theme.fontFamily).toBe('Geist')
    expect(theme.warnings).toEqual([])
    expect(fontPreloadTag(loadBrand())).toBe(
      '<link rel="preload" href="/static/public/static/fonts/Geist-Variable.woff2" as="font" type="font/woff2" crossorigin>'
    )
  })

  it('names files that exist in static/public/static/fonts', () => {
    for (const f of loadBrand().font.files) {
      expect(
        fs.existsSync(path.resolve(__dirname, '../static/public/static/fonts', f.file)),
        f.file
      ).toBe(true)
    }
  })

  it('reads hex, hsl() and bare triplets', () => {
    expect(format(parseColor('#2f6a4e'))).toBe('151.5 38.6% 30%')
    expect(format(parseColor('#fff'))).toBe('0 0% 100%')
    expect(format(parseColor('hsl(152 39% 30%)'))).toBe('152 39% 30%')
    expect(format(parseColor('hsl(152, 39%, 30%)'))).toBe('152 39% 30%')
    expect(format(parseColor('152 39% 30%'))).toBe('152 39% 30%')
    for (const bad of ['', 'blue', '#12', 'hsl(152 39% 30%', '152 139% 30%', 'rgb(1,2,3)']) {
      expect(() => parseColor(bad), bad).toThrow(/brand.json/)
    }
  })

  it('derives dark mode, focus ring and text colours from one primary', () => {
    const theme = brandTheme({ color: { primary: '#2563eb' }, font: { family: 'Inter' } })
    expect(theme.light.primary).toBe('221.2 83.2% 53.3%')
    // White reads better than ink on this blue.
    expect(theme.light['primary-foreground']).toBe('0 0% 100%')
    // Dark neutrals take the blue hue; the dark primary is light enough to read on them.
    expect(theme.dark.background).toBe('189.2 2.6% 7.6%')
    const dark = parseColor(theme.dark.primary)
    expect(dark.h).toBeCloseTo(221.2)
    expect(contrast(dark, parseColor(theme.dark.background))).toBeGreaterThanOrEqual(MIN_CONTRAST)
    expect(theme.dark['primary-foreground']).toBe(theme.dark.background)
    expect(theme.dark['sidebar-primary']).toBe(theme.dark.primary)
    expect(theme.fontFamily).toBe('Inter')
    expect(
      brandTheme({ color: { primary: '#000' }, font: { family: 'Open Sans' } }).fontFamily
    ).toBe('Open Sans')
  })

  it('picks dark text on a light brand colour', () => {
    const theme = brandTheme({ color: { primary: '#facc15' }, font: { family: 'Inter' } })
    expect(theme.light['primary-foreground']).toBe('0 0% 1%')
    expect(theme.warnings).toEqual([])
  })

  it('warns when no text colour reads well on the dark brand colour', () => {
    // White or ink always reach 4.5:1 in light mode; in dark mode a mid grey reads badly on
    // both the dark background and the light foreground.
    const theme = brandTheme({
      color: { primary: '#2563eb', primary_dark: 'hsl(0 0% 46%)' },
      font: { family: 'X' }
    })
    expect(theme.warnings).toHaveLength(1)
    expect(theme.warnings[0]).toMatch(/color.primary_dark .*below 4.5:1/)
  })

  it('makes the dark neutrals pure grey with dark_neutrals "neutral"', () => {
    const theme = brandTheme({
      color: { primary: '#2563eb', dark_neutrals: 'neutral' },
      font: { family: 'X' }
    })
    expect(theme.dark.background).toBe('0 0% 7.6%')
    expect(theme.dark.border).toBe('0 0% 16%')
    expect(() =>
      brandTheme({ color: { primary: '#000', dark_neutrals: 'grey' }, font: { family: 'X' } })
    ).toThrow(/dark_neutrals/)
  })

  it('rejects a broken brand.json', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'brand-'))
    const write = (body) => {
      const file = path.join(dir, 'brand.json')
      fs.writeFileSync(file, body)
      return file
    }
    expect(() => loadBrand(write('{'))).toThrow(/brand.json/)
    expect(() => loadBrand(write('{"font":{"family":"X"}}'))).toThrow(/color.primary/)
    expect(() => loadBrand(write('{"color":{"primary":"#000"},"font":{"family":"X; }"}}'))).toThrow(
      /font.family/
    )
    for (const family of ['Source Sans 3', 'inherit', '"Geist"']) {
      const body = JSON.stringify({ color: { primary: '#000' }, font: { family } })
      expect(() => loadBrand(write(body)), family).toThrow(/font.family/)
    }
    expect(fontPreloadTag({ font: { family: 'system-ui' } })).toBe('')
    expect(() =>
      fontPreloadTag({
        font: { family: 'X', files: [{ file: '"><script>.woff2', style: 'normal' }] }
      })
    ).toThrow()
    fs.rmSync(dir, { recursive: true })
  })
})

describe('brandVitePlugin', () => {
  it('fills index.html and the manifest', () => {
    const plugin = brand.brandVitePlugin()
    const html = plugin.transformIndexHtml(
      '<meta name="theme-color" content="%BRAND_THEME_COLOR%" />\n<!-- brand:font-preload -->\n<link href="/fonts.css?v=%BRAND_FONTS_VERSION%">'
    )
    expect(html).toContain('content="hsl(152 39% 30%)"')
    expect(html).toContain('href="/static/public/static/fonts/Geist-Variable.woff2"')
    expect(html).toMatch(/fonts\.css\?v=[0-9a-f]{8}"/)
    expect(html).not.toMatch(/%BRAND|brand:/)

    const manifest = fs.readFileSync(path.resolve(__dirname, 'public/manifest.webmanifest'), 'utf8')
    const theme = brandTheme({ color: { primary: '#2563eb' }, font: { family: 'X' } })
    const out = JSON.parse(brand.brandManifest(manifest, theme))
    expect(out.theme_color).toBe('hsl(221.2 83.2% 53.3%)')
    expect({ ...out, theme_color: undefined }).toEqual({
      ...JSON.parse(manifest),
      theme_color: undefined
    })
  })
})
