const stamp = Date.now()
const agentLastName = `Mention${stamp}`
const agentName = `Composer ${agentLastName}`
const conversations = ['first', 'second', 'third'].map((name) => ({
  name, message: `Composer ${name} question ${stamp}`
}))
const [first, second, third] = conversations
const failure = {
  statusCode: 500, body: { status: 'error', message: 'Reply failed', error_type: 'GeneralException' }
}
const newerReplyUUID = '7d5cf0a5-6c2b-4c0e-9a43-0d5f0c1b2a11'
const teammateReplied = {
  statusCode: 409,
  body: {
    status: 'error', message: 'Priya Shah replied while you were writing', error_type: 'ConflictException',
    data: { uuid: newerReplyUUID, author_name: 'Priya Shah', text_content: 'Your refund is on its way.' }
  }
}
const ctrlEnter = { key: 'Enter', code: 'Enter', keyCode: 13, ctrlKey: true }
const ctrlZ = { key: 'z', code: 'KeyZ', keyCode: 90, ctrlKey: true }

const onMac = {
  onBeforeLoad(win) {
    Object.defineProperty(win.navigator, 'platform', { value: 'MacIntel' })
  }
}

// The editor is read-only while its draft loads.
const editor = () => cy.get('.tiptap.ProseMirror[contenteditable="true"]').first()
const sendButton = () => cy.contains('button', /^Send$/)
const removeButtons = () => cy.get('button[title="Remove attachment"]')
const row = ({ uuid }) => cy.get(`a[href$="/conversation/${uuid}"]`)
const messageTab = (name) => cy.contains('[role="tab"]', name)

// dispatchEvent returns false when a handler cancels the browser's default action.
const keydown = (target, options) => {
  const { KeyboardEvent } = target.ownerDocument.defaultView
  return target.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...options }))
}
const press = (options) => cy.document().then((doc) => { keydown(doc.activeElement, options) })
const pressSend = (options = {}) =>
  editor().then(([target]) => { keydown(target, { ...ctrlEnter, ...options }) })

const undo = () => editor().then(([target]) => { keydown(target, ctrlZ) })

const waitForConversation = ({ message }) => {
  cy.incomingEmail(message).find('iframe').should('be.visible')
  editor().should('be.visible')
}
const open = (conversation, options = {}) => {
  cy.visit(`/inboxes/all/conversation/${conversation.uuid}`, options)
  waitForConversation(conversation)
}
const switchTo = (conversation) => {
  row(conversation).click()
  waitForConversation(conversation)
}
// The recipient comes from the loaded thread, and sending without one is rejected.
const waitForRecipient = () =>
  cy.get('input[placeholder="Email addresses separated by comma"]').first().should('not.have.value', '')

const attach = (...names) =>
  cy.get('input[type="file"]').first().selectFile(
    names.map((name) => ({ contents: Cypress.Buffer.from(name), fileName: name, mimeType: 'text/plain' })),
    { force: true }
  )

const pasteImage = () => editor().then(([target]) => {
  const win = target.ownerDocument.defaultView
  const clipboardData = new win.DataTransfer()
  clipboardData.items.add(new win.File(['image'], 'image.png', { type: 'image/png' }))
  target.dispatchEvent(new win.ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }))
})
const openFullscreen = () => cy.get('.box button[aria-label="Collapse"]').next('button').click()

// Keeps a request open until finish() is called. Without a response it continues to the server.
const hold = (path, alias, response) => {
  const held = {}
  cy.intercept('POST', path, (req) =>
    new Cypress.Promise((resolve) => {
      held.finish = () => {
        if (response) req.reply(response)
        resolve()
      }
    })
  ).as(alias)
  return held
}
const waitUntilHeld = (held) => cy.wrap(held).should('have.property', 'finish')
const finish = (held) => cy.then(() => { held.finish() })

const captureSend = () =>
  cy.intercept('POST', '**/conversations/*/messages', { body: { data: null } }).as('captureSend')

describe('Reply composer', () => {
  let inboxId
  let agentId
  const macroIds = []

  before(() => {
    cy.login()
    cy.api('POST', '/api/v1/agents', {
      first_name: 'Composer', last_name: agentLastName, email: `composer.agent.${stamp}@example.com`,
      roles: ['Agent'], enabled: true, send_welcome_email: false
    }).then(({ body }) => { agentId = body.data.id })
    cy.api('POST', '/api/v1/inboxes', {
      name: `Composer Inbox ${stamp}`, channel: 'email', enabled: true,
      from: `Composer <composer+${stamp}@cypress.test>`,
      config: {
        auth_type: 'password',
        imap: [],
        smtp: [{
          host: Cypress.env('SMTP_HOST') || '127.0.0.1', port: Number(Cypress.env('SMTP_PORT') || 1025),
          auth_protocol: 'none', max_conns: 2, idle_timeout: '5s', pool_wait_timeout: '5s',
          max_msg_retries: 1, tls_type: 'none'
        }]
      }
    }).then(({ body }) => {
      inboxId = body.data.id
      for (const conversation of conversations) {
        cy.api('POST', '/api/v1/conversations', {
          inbox_id: inboxId, contact_email: `composer.${conversation.name}.${stamp}@example.com`,
          first_name: 'Composer', last_name: conversation.name, subject: `Composer ${conversation.name} ${stamp}`,
          content: `<p>${conversation.message}</p>`, initiator: 'contact'
        }).then((res) => { conversation.uuid = res.body.data.uuid })
      }
    })
  })

  // Teardown never asserts: a failed cleanup must not mask the real failure.
  after(() => {
    cy.login()
    const drop = (path) => cy.api('DELETE', path, null, { failOnStatusCode: false })
    for (const id of macroIds) drop(`/api/v1/macros/${id}`)
    if (agentId) drop(`/api/v1/agents/${agentId}`)
    if (inboxId) drop(`/api/v1/inboxes/${inboxId}`)
  })

  beforeEach(() => {
    cy.viewport(1440, 900)
    cy.login()
    for (const { uuid } of conversations) {
      for (const type of ['reply', 'private_note']) {
        cy.api('DELETE', `/api/v1/conversations/${uuid}/draft?type=${type}`)
      }
    }
  })

  describe('shortcuts', () => {
    it('steps through several conversations with Option+K and Option+J on a Mac', () => {
      open(third, onMac)
      row(first).should('exist')
      editor().should('be.focused').blur()
      for (const [step, conversation] of [
        [{ key: '˚', code: 'KeyK' }, second],
        [{ key: '˚', code: 'KeyK' }, first],
        [{ key: '∆', code: 'KeyJ' }, second]
      ]) {
        press({ ...step, altKey: true })
        waitForConversation(conversation)
        editor().should('not.be.focused').and('have.text', '')
      }
    })

    it('opens the command bar with ⌘+K and explains Option shortcuts on a Mac', () => {
      open(first, onMac)
      editor().click()
      editor().then(([target]) => {
        expect(keydown(target, { key: 'k', code: 'KeyK', ctrlKey: true }), 'native Ctrl+K').to.be.true
      })
      cy.get('[cmdk-input-wrapper] input').should('not.exist')
      editor().then(([target]) => { keydown(target, { key: 'k', code: 'KeyK', metaKey: true }) })
      cy.get('[cmdk-input-wrapper] input').should('be.visible').type('{esc}')
      cy.get('[cmdk-input-wrapper] input').should('not.exist')
      press({ key: '/', code: 'Slash', metaKey: true })
      cy.contains('[role="dialog"]', 'Option shortcuts work outside text fields. Press Esc to leave a reply.').should('be.visible')
    })

    it('leaves the reply with Esc so Option shortcuts work on a Mac', () => {
      const hasFocus = (expected) =>
        editor().should(([target]) => {
          expect(target.ownerDocument.activeElement === target, 'editor has focus').to.eq(expected)
        })
      open(first, onMac)
      editor().type('Thanks{esc}')
      hasFocus(false)
      editor().should('have.text', 'Thanks')
      press({ key: 'Dead', code: 'KeyN', altKey: true })
      messageTab('Private note').should('have.attr', 'aria-selected', 'true')
      editor().type(`@${agentLastName}`)
      cy.contains('.mention-item', agentName).should('be.visible')
      editor().type('{esc}')
      cy.get('.mention-item').should('not.exist')
      hasFocus(true)
      editor().type('{esc}')
      hasFocus(false)
    })

    it('leaves the conversation behind an open dialog alone', () => {
      const altN = { key: 'n', code: 'KeyN', altKey: true }
      open(first)
      press({ key: '/', code: 'Slash', metaKey: true })
      cy.contains('[role="dialog"]', 'Keyboard shortcuts').should('be.visible')
      press(altN)
      messageTab('Reply').should('have.attr', 'aria-selected', 'true')
      cy.get('[role="dialog"]').trigger('keydown', { key: 'Escape' })
      cy.get('[role="dialog"]').should('not.exist')
      press(altN)
      messageTab('Private note').should('have.attr', 'aria-selected', 'true')
    })

    it('uses conversation shortcuts again once the new conversation panel is minimized', () => {
      const panel = () => cy.get('section[role="dialog"]')
      const altN = { key: 'n', code: 'KeyN', altKey: true }
      open(first)
      press({ key: 'c', code: 'KeyC', altKey: true })
      panel().find('input:visible').first().then(([input]) => { keydown(input, altN) })
      messageTab('Reply').should('have.attr', 'aria-selected', 'true')
      panel().find('header button[aria-label="Expand"]').click()
      cy.document().then((doc) => { keydown(doc.body, altN) })
      panel().find('header button[aria-label="Collapse"]').first().click()
      panel().should('have.attr', 'data-minimized')
      messageTab('Reply').should('have.attr', 'aria-selected', 'true')
      panel().find('header button').first().then(([button]) => { keydown(button, altN) })
      messageTab('Private note').should('have.attr', 'aria-selected', 'true')
    })

    it('opens the command bar with Ctrl+K on a Cyrillic keyboard', () => {
      open(first)
      press({ key: 'л', code: 'KeyK', ctrlKey: true })
      cy.get('[cmdk-input-wrapper] input').should('be.visible')
    })

    it('focuses the editor once a slow conversation finishes loading', () => {
      let finishLoad
      cy.intercept('GET', `**/api/v1/conversations/${first.uuid}`, () =>
        new Cypress.Promise((resolve) => { finishLoad = resolve })
      )
      cy.visit(`/inboxes/all/conversation/${first.uuid}`)
      cy.get('[data-panel-group][inert]').should('exist').then(() => { finishLoad() })
      waitForConversation(first)
      // Cypress reports focus() calls as focused even when the browser refuses them.
      editor().should(([target]) => { expect(target.ownerDocument.activeElement).to.eq(target) })
    })

    it('opens a conversation link with an uppercase ID', () => {
      cy.visit(`/inboxes/all/conversation/${first.uuid.toUpperCase()}`)
      cy.location('pathname').should('eq', `/inboxes/all/conversation/${first.uuid}`)
      waitForConversation(first)
    })
  })

  describe('sending', () => {
    it('returns a failed reply to its own conversation after switching', () => {
      const send = hold('**/conversations/*/messages', 'failedReply', failure)
      open(first)
      waitForRecipient()
      editor().type('Failed reply')
      pressSend()
      waitUntilHeld(send)
      switchTo(second)
      finish(send)
      cy.wait('@failedReply')
      cy.contains('Reply failed').should('be.visible')
      editor().should('have.text', '')
      switchTo(first)
      editor().should('have.text', 'Failed reply')
    })

    it('keeps new text when a send fails and does not resend while the key is held', () => {
      const send = hold('**/conversations/*/messages', 'failedReply', failure)
      open(first)
      waitForRecipient()
      editor().type('Failed reply')
      pressSend()
      waitUntilHeld(send)
      editor().should('have.text', '')
      editor().type('Newer text')
      finish(send)
      cy.wait('@failedReply')
      editor().find('p').should(($lines) => {
        expect([...$lines].map((line) => line.textContent)).to.deep.eq(['Failed reply', 'Newer text'])
      })
      sendButton().should('be.enabled')
      pressSend({ repeat: true })
      editor().should('contain.text', 'Failed reply')
      cy.get('@failedReply.all').should('have.length', 1)
    })

    it('shows a teammate\'s newer reply before sending', () => {
      cy.intercept('POST', '**/conversations/*/messages', teammateReplied).as('refused')
      open(first)
      waitForRecipient()
      editor().type('Second answer')
      pressSend()
      cy.wait('@refused').its('request.body.last_seen_message_uuid').should('match', /^[0-9a-f-]{36}$/)
      cy.contains('[role="alertdialog"]', 'Your refund is on its way.').should('be.visible')
      editor().should('have.text', 'Second answer')
      captureSend()
      cy.contains('[role="alertdialog"] button', 'Send anyway').click()
      cy.wait('@captureSend').then(({ request }) => {
        expect(request.url).to.contain(first.uuid)
        expect(request.body.message).to.contain('Second answer')
        expect(request.body.last_seen_message_uuid).to.eq(newerReplyUUID)
      })
    })

    it('keeps a refused reply in its own conversation after switching', () => {
      const send = hold('**/conversations/*/messages', 'refused', teammateReplied)
      open(first)
      waitForRecipient()
      editor().type('Second answer')
      pressSend()
      waitUntilHeld(send)
      switchTo(second)
      editor().type('Reply to second')
      finish(send)
      cy.wait('@refused')
      cy.contains('Priya Shah replied while you were writing').should('be.visible')
      cy.get('[role="alertdialog"]').should('not.exist')
      editor().should('have.text', 'Reply to second')
      switchTo(first)
      editor().should('have.text', 'Second answer')
    })

    it('clears the composer after sending from fullscreen', () => {
      captureSend()
      open(first)
      waitForRecipient()
      openFullscreen()
      cy.get('[role="dialog"]').should('be.visible')
      editor().type('Fullscreen reply')
      cy.get('[role="dialog"]').contains('button', /^Send$/).click()
      cy.wait('@captureSend').its('request.body.message').should('contain', 'Fullscreen reply')
      cy.get('[role="dialog"]').should('not.exist')
      editor().should('have.text', '')
      sendButton().should('be.disabled')
    })

    it('retries only the WhatsApp files that failed', () => {
      const sent = []
      cy.intercept('GET', `**/api/v1/conversations/${first.uuid}`, (req) => {
        req.continue((res) => {
          res.body.data.inbox_channel = 'whatsapp'
          res.body.data.contact_last_inbound_at = new Date().toISOString()
        })
      })
      cy.intercept('POST', '**/conversations/*/messages', (req) => {
        sent.push(req.body)
        req.reply(sent.length === 2 ? failure : { body: { data: null } })
      })
      open(first)
      attach('one.txt', 'two.txt', 'three.txt')
      removeButtons().should('have.length', 3)
      editor().type('Order details')
      pressSend()
      cy.contains('Reply failed').should('be.visible')
      removeButtons().should('have.length', 2)
      sendButton().should('be.enabled')
      pressSend()
      removeButtons().should('not.exist')
      cy.then(() => {
        const [one, two, retried, three] = sent.map(({ attachments }) => attachments)
        expect(sent).to.have.length(4)
        expect(retried, 'failed file').to.deep.eq(two)
        expect(new Set([...one, ...two, ...three]).size, 'different files').to.eq(3)
        expect(sent[0].message).to.contain('Order details')
        expect(sent[2].message, 'retry text').not.to.contain('Order details')
      })
    })
  })

  describe('AI and macros', () => {
    it('keeps the private note when a Copilot answer goes into the reply', () => {
      cy.intercept('GET', '**/api/v1/ai/copilot/messages*', {
        body: { data: [{ role: 'assistant', content: '<p>Copilot answer</p>' }] }
      })
      open(first)
      messageTab('Private note').click()
      editor().type('Internal note')
      messageTab('Juno').click()
      cy.contains('[role="tabpanel"]', 'Copilot answer').find('button:has(svg[class*="lucide-reply"])').click()
      messageTab('Reply').should('have.attr', 'aria-selected', 'true')
      editor().should('have.text', 'Copilot answer')
      messageTab('Private note').click()
      editor().should('have.text', 'Internal note')
    })

    const startRewrite = () => {
      cy.intercept('GET', '**/api/v1/ai/prompts', { body: { data: [{ key: 'friendly', title: 'Make friendly' }] } })
      const rewrite = hold('**/api/v1/ai/completion', 'rewrite', { body: { data: '<p>Rewritten for first</p>' } })
      open(first)
      waitForRecipient()
      editor().type('Text for first{selectall}')
      cy.contains('button', 'AI').click()
      cy.contains('[role="menuitem"]', 'Make friendly').click()
      waitUntilHeld(rewrite)
      return rewrite
    }

    it('drops an AI rewrite that finishes in another conversation', () => {
      const rewrite = startRewrite()
      switchTo(second)
      finish(rewrite)
      cy.wait('@rewrite')
      cy.get('.ai-generating').should('not.exist')
      editor().should('have.text', '')
    })

    it('keeps new text when an AI rewrite finishes after sending', () => {
      captureSend()
      const rewrite = startRewrite()
      pressSend()
      cy.wait('@captureSend')
      editor().should('have.text', '').type('Newer text')
      finish(rewrite)
      cy.wait('@rewrite')
      cy.get('.ai-generating').should('not.exist')
      editor().should('have.text', 'Newer text')
    })

    it('keeps the composer usable when fullscreen opens during an AI rewrite', () => {
      const rewrite = startRewrite()
      openFullscreen()
      cy.get('[role="dialog"] .tiptap').should('have.text', 'Text for first')
      cy.get('.ai-generating').should('not.exist')
      finish(rewrite)
    })

    it('keeps the private note when a generated reply arrives late', () => {
      const reply = hold('**/api/v1/ai/generate-reply', 'generate', {
        body: { data: { status: 'completed', content: '<p>Generated reply</p>' } }
      })
      open(first)
      cy.get('button[aria-label="Generate reply"]').click()
      waitUntilHeld(reply)
      messageTab('Private note').click()
      editor().type('Internal note')
      finish(reply)
      cy.wait('@generate')
      cy.get('.ai-generating').should('not.exist')
      editor().should('have.text', 'Internal note')
      messageTab('Reply').click()
      editor().should('have.text', 'Generated reply')
    })

    it('closes Send anyway when the agent goes back to another conversation', () => {
      captureSend()
      open(first)
      editor().type('Unfinished reply to first')
      switchTo(second)
      waitForRecipient()
      editor().type('Reply to second')
      cy.get('input[id$="-to"]').clear()
      cy.get('input[id$="-to"]').type('someone@example.com')
      sendButton().click()
      cy.contains('[role="alertdialog"] button', 'Send anyway').should('be.visible')
      cy.go('back')
      waitForConversation(first)
      cy.get('[role="alertdialog"]').should('not.exist')
      editor().should('have.text', 'Unfinished reply to first')
      cy.get('@captureSend.all').should('have.length', 0)
    })

    it('allows a macro only after drafts load and keeps it in its own conversation', () => {
      const name = `Composer text macro ${stamp}`
      cy.api('POST', '/api/v1/macros', {
        name, message_content: '<p>Macro text</p>', visibility: 'all', visible_when: ['replying'], actions: []
      }).then(({ body }) => { macroIds.push(body.data.id) })
      const drafts = {}
      cy.intercept('GET', '**/api/v1/drafts', () =>
        new Cypress.Promise((resolve) => { drafts.finish = resolve })
      ).as('drafts')
      cy.visit(`/inboxes/all/conversation/${first.uuid}`)
      cy.incomingEmail(first.message).find('iframe').should('be.visible')
      row(second).click()
      cy.incomingEmail(second.message).find('iframe').should('be.visible')
      press({ key: 'm', code: 'KeyM', ctrlKey: true })
      cy.get('[cmdk-input-wrapper] input').type(name)
      cy.contains('[role="option"]', name).should('have.attr', 'data-disabled')
      waitUntilHeld(drafts)
      finish(drafts)
      cy.wait('@drafts')
      cy.contains('[role="option"]', name).should('not.have.attr', 'data-disabled')
      cy.contains('[role="option"]', name).click()
      editor().should('have.text', 'Macro text')
      switchTo(first)
      editor().should('have.text', '')
    })

    it('drops a private note macro that loads after switching to Reply', () => {
      const name = `Composer note macro ${stamp}`
      const content = {}
      cy.api('POST', '/api/v1/macros', {
        name, message_content: '<p>Internal text</p>', visibility: 'all',
        visible_when: ['adding_private_note'], actions: []
      }).then(({ body }) => {
        macroIds.push(body.data.id)
        cy.intercept('GET', `**/api/v1/macros/${body.data.id}`, () =>
          new Cypress.Promise((resolve) => { content.finish = resolve })
        ).as('macroContent')
      })
      open(first)
      messageTab('Private note').click()
      messageTab('Private note').should('have.attr', 'aria-selected', 'true')
      press({ key: 'm', code: 'KeyM', ctrlKey: true })
      cy.get('[cmdk-input-wrapper] input').type(name)
      cy.contains('[role="option"]', name).click()
      waitUntilHeld(content)
      cy.get('[cmdk-input-wrapper] input').type('{esc}')
      cy.get('[cmdk-input-wrapper]').should('not.exist')
      messageTab('Reply').click()
      finish(content)
      cy.wait('@macroContent')
      editor().type('Public reply')
      editor().should('have.text', 'Public reply')
    })

    it('keeps the actions of a macro picked during a send', () => {
      const name = `Composer macro ${stamp}`
      cy.api('POST', '/api/v1/macros', {
        name, message_content: '', visibility: 'all', visible_when: ['replying'],
        actions: [{ type: 'set_status', value: ['1'], display_value: ['Open'] }]
      }).then(({ body }) => { macroIds.push(body.data.id) })
      const send = hold('**/conversations/*/messages', 'slowSend', { body: { data: null } })
      open(first)
      waitForRecipient()
      editor().type('First reply')
      pressSend()
      waitUntilHeld(send)
      press({ key: 'm', code: 'KeyM', ctrlKey: true })
      cy.get('[cmdk-input-wrapper] input').type(name)
      cy.contains('[role="option"]', name).click()
      sendButton().should('be.disabled')
      finish(send)
      cy.wait('@slowSend')
      sendButton().should('be.enabled')
    })
  })

  describe('drafts', () => {
    it('does not undo into a private note or another conversation', () => {
      // Waiting for the save leaves enough time for the switch to become its own undo step.
      cy.intercept('POST', '**/conversations/*/draft').as('saveDraft')
      open(first)
      messageTab('Private note').click()
      editor().type('Internal only')
      cy.wait('@saveDraft')
      messageTab('Reply').click()
      editor().should('have.text', '')
      undo()
      editor().should('have.text', '').type('Reply for first')
      cy.wait('@saveDraft')
      switchTo(second)
      editor().should('have.text', '')
      undo()
      editor().should('have.text', '').type('Reply for second')
      undo()
      editor().should('have.text', '')
    })

    it('sends a saved draft from a phone without editing it first', () => {
      cy.viewport(390, 844)
      cy.api('POST', `/api/v1/conversations/${first.uuid}/draft`, {
        type: 'reply', content: '<p>Saved draft</p>', meta: {}
      })
      cy.visit(`/inboxes/all/conversation/${first.uuid}`)
      cy.contains('button', 'Saved draft').click()
      editor().should('have.text', 'Saved draft')
      cy.get('[role="dialog"]').contains('button', /^Send$/).should('be.enabled')
    })

    it('can send after leaving a conversation during an image upload', () => {
      const upload = hold('**/api/v1/media', 'imageUpload', failure)
      open(first)
      waitForRecipient()
      editor().type('See image')
      pasteImage()
      waitUntilHeld(upload)
      sendButton().should('be.disabled')
      switchTo(second)
      switchTo(first)
      editor().should('contain.text', 'See image')
      sendButton().should('be.enabled')
      finish(upload)
    })

    it('can send after opening fullscreen during an image upload', () => {
      const upload = hold('**/api/v1/media', 'imageUpload', failure)
      open(first)
      waitForRecipient()
      editor().type('See image')
      pasteImage()
      waitUntilHeld(upload)
      openFullscreen()
      cy.get('[role="dialog"]').contains('button', /^Send$/).should('be.enabled')
      finish(upload)
    })

    it('keeps a file with its conversation when the upload finishes after switching', () => {
      const upload = hold('**/api/v1/media', 'upload')
      open(first)
      attach('report.txt')
      waitUntilHeld(upload)
      switchTo(second)
      finish(upload)
      cy.wait('@upload').its('response.statusCode').should('eq', 200)
      cy.contains('report.txt').should('not.exist')
      switchTo(first)
      cy.contains('report.txt').should('be.visible')
      removeButtons().should('have.length', 1)
      sendButton().should('be.enabled')
    })

    it('notifies an agent mentioned in a saved private note', () => {
      captureSend()
      cy.intercept('POST', '**/conversations/*/draft', (req) => {
        if (req.body.content?.includes('data-type="agent"')) req.alias = 'savedMention'
      })
      open(first)
      messageTab('Private note').click()
      editor().type(`Please check @${agentLastName}`)
      cy.contains('.mention-item', agentName).click()
      cy.wait('@savedMention').its('response.statusCode').should('eq', 200)
      cy.reload()
      waitForConversation(first)
      messageTab('Private note').click()
      editor().find('.ld-mention').should('contain.text', agentName)
      pressSend()
      cy.wait('@captureSend').then(({ request }) => {
        expect(request.body.private).to.eq(true)
        expect(request.body.mentions).to.deep.eq([{ id: agentId, type: 'agent' }])
      })
    })
  })

  it('saves a contact note only when it has content', () => {
    cy.intercept('POST', '**/contacts/*/notes').as('saveNote')
    cy.api('GET', `/api/v1/conversations/${first.uuid}`).then(({ body }) => {
      cy.visit(`/contacts/${body.data.contact_id}?tab=notes`)
    })
    cy.contains('button', 'New note').click()
    editor().type('   ')
    pressSend()
    cy.contains('button', 'Save note').should('be.disabled')
    cy.get('@saveNote.all').should('have.length', 0)
    editor().type('Prefers email')
    cy.contains('button', 'Save note').should('be.enabled').click()
    cy.wait('@saveNote').its('response.statusCode').should('eq', 200)
    cy.contains('Prefers email').should('be.visible')
  })
})
