// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { Editor } from '@tiptap/vue-3'
import { buildConversationExtensions } from './editorExtensions'

describe('pasting template variables', () => {
  let editor

  beforeEach(() => {
    editor = new Editor({
      extensions: buildConversationExtensions({ getPlaceholder: () => '' })
    })
  })

  afterEach(() => editor.destroy())

  it.each([
    '{{ .Contact.Email }}',
    '{{.Conversation.AssignedTeam.Name}}',
    'Hi {{ .Contact.FirstName }}, from {{ .Inbox.Name }} in {{ .Contact.Country }}'
  ])('keeps %s as plain text', (text) => {
    editor.view.pasteText(text, new Event('paste'))
    expect(editor.getHTML()).toBe(`<p>${text}</p>`)
  })

  it('links only the URL next to a variable', () => {
    editor.view.pasteText('{{ .Contact.Email }} example.com', new Event('paste'))
    const links = new DOMParser()
      .parseFromString(editor.getHTML(), 'text/html')
      .querySelectorAll('a')
    expect([...links].map((link) => [link.textContent, link.getAttribute('href')])).toEqual([
      ['example.com', 'http://example.com']
    ])
    expect(editor.getText()).toBe('{{ .Contact.Email }} example.com')
  })

  it('keeps a typed variable as plain text', () => {
    for (const char of '{{ .Contact.Email }} ') editor.commands.insertContent(char)
    expect(editor.getHTML()).not.toContain('<a')
  })
})
