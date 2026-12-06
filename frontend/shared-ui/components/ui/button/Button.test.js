// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import Button from './Button.vue'

let app
afterEach(() => app?.unmount())

const mount = async (render) => {
  const el = document.createElement('div')
  app = createApp({ render })
  app.mount(el)
  await nextTick()
  return el
}

it('gives its styles to the child with as-child', async () => {
  const el = await mount(() => h(Button, { asChild: true }, () => h('a', { href: '/x' }, 'New')))
  const link = el.querySelector('a')
  // The link itself is the button: no wrapper takes the classes.
  expect(el.firstElementChild).toBe(link)
  expect(link.className).toContain('bg-primary')
  expect(link.textContent).toBe('New')
})

it('keeps the spinner wrapper on a plain button', async () => {
  const el = await mount(() => h(Button, { isLoading: true }, () => 'Save'))
  const button = el.querySelector('button')
  expect(button.className).toContain('bg-primary')
  expect(button.disabled).toBe(true)
  expect(button.querySelector('span.contents.invisible').textContent).toBe('Save')
  expect(button.querySelector('svg.animate-spin')).not.toBeNull()
})
