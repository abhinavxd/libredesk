import { describe, expect, test } from 'vitest'
import { readableTextColor } from './email-text-contrast'

const THEME_TEXT = [236, 239, 237, 1]
const THEME_SURFACE = [19, 20, 19]
const WHITE = [255, 255, 255]
const BLACK = [0, 0, 0, 1]

const solid = (color) => ({ color, image: null })
const readable = (color, surface) => readableTextColor(color, surface, THEME_TEXT, THEME_SURFACE)

describe('readableTextColor', () => {
  test('lightens dark email text on the dark theme surface and keeps its hue', () => {
    expect(readable(BLACK, solid(THEME_SURFACE))).toEqual(WHITE)
    expect(readable([31, 73, 125, 1], solid(THEME_SURFACE))).toEqual([130, 172, 224])
  })

  test('leaves text that is already readable', () => {
    expect(readable(BLACK, solid(WHITE))).toBeNull()
    expect(readable(THEME_TEXT, solid(THEME_SURFACE))).toBeNull()
    expect(readable([230, 237, 243, 1], solid([13, 17, 23]))).toBeNull()
  })

  test('darkens uncolored text that lands on a light background painted by the email', () => {
    expect(readable(THEME_TEXT, solid([217, 226, 243]))).toEqual([16, 19, 17])
    expect(readable(THEME_TEXT, solid([255, 255, 0]))).toEqual([16, 19, 17])
  })

  test('mixes in the theme text color until blue text is readable, keeping it blue', () => {
    expect(readable([0, 0, 255, 1], solid(THEME_SURFACE))).toEqual([118, 119.5, 246])
    expect(readable([17, 85, 204, 1], solid(THEME_SURFACE))).toEqual([97.25, 149, 237.75])
  })

  test('falls back to the theme color with more contrast when no mix is readable', () => {
    expect(readable([100, 100, 100, 1], solid([110, 110, 110]))).toBe(THEME_TEXT)
  })

  test('measures see-through text against the background it blends into', () => {
    expect(readable([0, 0, 0, 0.5], solid(WHITE))).toEqual([100.375, 100.625, 100.375])
    expect(readable([0, 0, 0, 0.9], solid(WHITE))).toBeNull()
  })

  test('over a gradient, darkens only text the email left uncolored', () => {
    const gradient = { color: THEME_SURFACE, image: 'gradient' }
    expect(readable(THEME_TEXT, gradient)).toBe(THEME_SURFACE)
    expect(readable([120, 53, 15, 1], gradient)).toBeNull()
  })

  test('over a picture, measures uncolored text against the color under the picture', () => {
    expect(readable(THEME_TEXT, { color: WHITE, image: 'picture' })).toEqual([16, 19, 17])
    expect(readable(THEME_TEXT, { color: THEME_SURFACE, image: 'picture' })).toBeNull()
    expect(readable(BLACK, { color: THEME_SURFACE, image: 'picture' })).toBeNull()
  })
})
