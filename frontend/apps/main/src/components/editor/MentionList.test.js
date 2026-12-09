// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import MentionList from './MentionList.vue'

let app
let container

function mountList(props) {
  const list = ref(null)
  container = document.createElement('div')
  document.body.appendChild(container)
  app = createApp({ render: () => h(MentionList, { ...props, ref: list }) })
  app.use(createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false }))
  app.mount(container)
  return list.value
}

afterEach(() => {
  app?.unmount()
  container?.remove()
})

describe('MentionList', () => {
  it('lets the editor handle Enter when there are no matches', () => {
    const command = vi.fn()
    const list = mountList({ items: [], query: 'nobody', command })

    expect(list.onKeyDown({ event: { key: 'Enter' } })).toBe(false)
    expect(list.onKeyDown({ event: { key: 'ArrowDown' } })).toBe(false)
    expect(command).not.toHaveBeenCalled()
  })

  it('selects the highlighted match on Enter', () => {
    const command = vi.fn()
    const items = [{ id: 1, type: 'agent', label: 'Ada Lovelace' }]
    const list = mountList({ items, query: 'ada', command })

    expect(list.onKeyDown({ event: { key: 'Enter' } })).toBe(true)
    expect(command).toHaveBeenCalledWith({ id: 1, type: 'agent', label: 'Ada Lovelace' })
  })
})
