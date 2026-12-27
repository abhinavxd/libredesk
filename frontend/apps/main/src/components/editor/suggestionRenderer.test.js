// @vitest-environment jsdom
import { describe, expect, it, vi } from 'vitest'
import { createSuggestionRenderer } from './suggestionRenderer'

vi.mock('@tiptap/vue-3', () => ({ VueRenderer: vi.fn() }))

describe('createSuggestionRenderer', () => {
  it('ignores key events before the suggestion list starts', () => {
    const renderer = createSuggestionRenderer({})

    expect(renderer.onKeyDown({ event: { key: 'Enter' } })).toBe(false)
  })

  it('can be closed before the items load', () => {
    const renderer = createSuggestionRenderer({})

    renderer.onBeforeStart()
    expect(() => renderer.onExit()).not.toThrow()
  })

  it('stays closed when Esc is pressed while the items load', () => {
    const renderer = createSuggestionRenderer({})
    const pressEsc = () => renderer.onKeyDown({ event: { key: 'Escape' } })
    const openLists = () => document.body.childElementCount

    renderer.onBeforeStart()
    expect(pressEsc()).toBe(false)
    renderer.onStart({ clientRect: () => null })
    expect(openLists()).toBe(0)

    renderer.onBeforeStart()
    renderer.onStart({ clientRect: () => null })
    expect(openLists()).toBe(1)
    expect(pressEsc()).toBe(true)
    expect(openLists()).toBe(0)
  })
})
