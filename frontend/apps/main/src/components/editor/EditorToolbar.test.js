// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, ref } from 'vue'
import EditorToolbar from './EditorToolbar.vue'

const { store, slotOnly } = vi.hoisted(() => ({
  store: { prompts: [{ key: 'shorten', title: 'Shorten' }], complete: vi.fn() },
  slotOnly: { inheritAttrs: false, setup: (_, { slots }) => () => slots.default?.() }
}))
vi.mock('@main/stores/aiPrompt', () => ({ useAiPromptStore: () => store }))
vi.mock('@shared-ui/components/ui/tooltip', () => ({
  Tooltip: slotOnly,
  TooltipContent: slotOnly,
  TooltipTrigger: slotOnly
}))
vi.mock('@shared-ui/components/ui/dropdown-menu', () => ({
  DropdownMenu: slotOnly,
  DropdownMenuContent: slotOnly,
  DropdownMenuSeparator: slotOnly,
  DropdownMenuTrigger: slotOnly,
  DropdownMenuItem: {
    emits: ['select'],
    setup: (_, { emit, slots }) => () => h('button', { 'data-prompt': '', onClick: () => emit('select') }, slots.default?.())
  }
}))

let app, html, draftKey, answer

beforeEach(() => {
  html = '<p>Long text</p>'
  draftKey = ref('a::reply')
  answer = Promise.withResolvers()
  store.complete.mockReturnValue(answer.promise)
  const editor = {
    isActive: () => false,
    getAttributes: () => ({}),
    getHTML: () => html,
    commands: { setContent: (content) => (html = content) }
  }
  const root = document.createElement('div')
  app = createApp({ render: () => h(EditorToolbar, { editor, showAi: true, draftKey: draftKey.value }) })
  app.config.globalProperties.$t = (key) => key
  app.mount(root)
  root.querySelector('[data-prompt]').click()
})

afterEach(() => app.unmount())

const finish = async () => {
  answer.resolve('<p>Short</p>')
  await new Promise((resolve) => setTimeout(resolve))
}

it('replaces the text with the AI rewrite', async () => {
  await finish()
  expect(html).toBe('<p>Short</p>')
})

it('keeps text typed during the rewrite', async () => {
  html = '<p>Long text and more</p>'
  await finish()
  expect(html).toBe('<p>Long text and more</p>')
})

it('leaves another draft alone', async () => {
  draftKey.value = 'b::reply'
  await finish()
  expect(html).toBe('<p>Long text</p>')
})
