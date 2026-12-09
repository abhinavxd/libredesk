// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import TicketFormEditor from './TicketFormEditor.vue'

vi.mock('@/api', () => ({
  default: { getCustomAttributes: vi.fn().mockResolvedValue({ data: { data: [] } }) }
}))

let app
let container

afterEach(() => {
  app?.unmount()
  container?.remove()
})

async function mountEditor(fields) {
  const value = ref({ name: 'Support', ask_subject: true, fields })
  container = document.createElement('div')
  document.body.append(container)
  app = createApp({
    setup: () => () =>
      h(TicketFormEditor, {
        modelValue: value.value,
        'onUpdate:modelValue': (updated) => {
          value.value = updated
        }
      })
  })
  app.use(
    createI18n({
      legacy: false,
      locale: 'en',
      missingWarn: false,
      fallbackWarn: false,
      messages: { en: {} }
    })
  )
  app.mount(container)
  await nextTick()
  return value
}

function field(key, type = 'text') {
  return { key, label: key, type, target: 'message', required: false, options: [] }
}

test('options keep spaces while typing and commit separately with Enter or blur', async () => {
  const value = await mountEditor([field('category', 'select')])
  const input = container.querySelector('input[id$="-options"]')
  for (const text of ['Account ', 'Account access']) {
    input.value = text
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    expect(input.value).toBe(text)
    expect(value.value.fields[0].options).toEqual([])
  }
  input.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
  )
  await vi.waitFor(() => expect(value.value.fields[0].options).toEqual(['Account access']))
  input.value = ' Billing '
  input.dispatchEvent(new Event('input', { bubbles: true }))
  input.dispatchEvent(new FocusEvent('blur'))
  await vi.waitFor(() =>
    expect(value.value.fields[0].options).toEqual(['Account access', 'Billing'])
  )
  input.value = 'Billing '
  input.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
  )
  await nextTick()
  await nextTick()
  expect(value.value.fields[0].options).toEqual(['Account access', 'Billing'])
  input.value = ' '
  input.dispatchEvent(new FocusEvent('blur'))
  await nextTick()
  await nextTick()
  expect(value.value.fields[0].options).toEqual(['Account access', 'Billing'])
  input.value = ''
  const emptyEnter = new KeyboardEvent('keydown', {
    key: 'Enter',
    bubbles: true,
    cancelable: true
  })
  input.dispatchEvent(emptyEnter)
  expect(emptyEnter.defaultPrevented).toBe(true)
})

test('fields can be reordered and removed by named buttons without modifying the original form', async () => {
  const initial = [field('first'), field('second')]
  const value = await mountEditor(initial)
  container.querySelector('button[aria-label="globals.messages.moveDown"]').click()
  await nextTick()
  expect(value.value.fields.map((item) => item.key)).toEqual(['second', 'first'])
  expect(initial.map((item) => item.key)).toEqual(['first', 'second'])
  container.querySelector('button[aria-label="globals.messages.delete"]').click()
  await nextTick()
  expect(value.value.fields.map((item) => item.key)).toEqual(['first'])
  expect(initial).toHaveLength(2)
})
