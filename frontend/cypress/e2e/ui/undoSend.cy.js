const stamp = Date.now()
const conversations = ['first', 'second', 'third'].map((name) => ({
  name, email: `undo.${name}.${stamp}@example.com`, message: `Undo ${name} question ${stamp}`
}))
const [first, second, third] = conversations
const colleague = 'colleague@example.com'
const alias = 'billing@example.com'
const messages = '**/conversations/*/messages'
const failure = {
  statusCode: 500, body: { status: 'error', message: 'Mail server is down', error_type: 'GeneralException' }
}

const composer = () => cy.get('[data-reply-composer]')
const editor = () => cy.get('.tiptap.ProseMirror').first()
const field = (name) => cy.get(`input[id$="-${name}"]`)
const send = () => cy.contains('button', /^Send$/).click()
const popup = () => cy.contains('[data-sonner-toast]', 'Reply sent')
const undo = () => popup().contains('button', 'Undo').click()
const sender = () => cy.get('button[id$="-from"]')

const setUndo = (seconds) =>
  cy.api('PUT', '/api/v1/agents/me/preferences', { undo_send_seconds: seconds })

// The first message can be scrolled out of view, so only its presence counts.
const waitForConversation = ({ email, message }) => {
  cy.contains('[data-message-uuid]', message).should('exist')
  field('to').should('have.value', email)
}
const open = (conversation) => {
  cy.visit(`/inboxes/all/conversation/${conversation.uuid}`)
  waitForConversation(conversation)
}
const switchTo = (conversation) => {
  cy.get(`a[href$="/conversation/${conversation.uuid}"]`).click()
  waitForConversation(conversation)
}

const addRecipients = (name, value) => {
  cy.contains('button', new RegExp(`^${name.toUpperCase()}$`)).click()
  field(name).type(value)
}
const checkFields = ({ cc, bcc }) => {
  for (const [name, value] of Object.entries({ cc, bcc })) {
    if (value) field(name).should('have.value', value)
    else field(name).should('not.exist')
  }
}
// Another agent's reply. Its recipients become the defaults of the next reply.
const addReply = ({ uuid }, text, { to, cc = [] }) =>
  cy.api('POST', `/api/v1/conversations/${uuid}/messages`, {
    sender_type: 'agent', private: false, message: `<p>${text}</p>`,
    attachments: [], mentions: [], to, cc, bcc: []
  })
const waitForReply = (text) => cy.contains('[data-message-uuid]', text).should('exist')

const openAndPickSender = (conversation) => {
  cy.intercept('GET', `**/api/v1/conversations/${conversation.uuid}`, (req) => {
    req.continue((res) => {
      res.body.data.inbox_aliases = [{ email: alias, verification_status: 'verified' }]
    })
  })
  open(conversation)
  sender().click()
  cy.contains('[role="option"]', alias).trigger('keydown', { key: 'Enter' })
  cy.get('[role="option"]').should('not.exist')
  sender().should('contain', alias)
}

const captureSend = () => cy.intercept('POST', messages, { body: { data: null } }).as('send')
const checkSent = (recipients) =>
  cy.wait('@send', { requestTimeout: 15000 }).its('request.body').should('deep.include', recipients)

describe('Undo send', () => {
  let inboxId

  before(() => {
    cy.login()
    cy.api('POST', '/api/v1/inboxes', {
      name: `Undo Inbox ${stamp}`, channel: 'email', enabled: true,
      from: `Undo <undo+${stamp}@cypress.test>`,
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
          inbox_id: inboxId, contact_email: conversation.email, first_name: 'Undo', last_name: conversation.name,
          subject: `Undo ${conversation.name} ${stamp}`, content: `<p>${conversation.message}</p>`, initiator: 'contact'
        }).then((res) => { conversation.uuid = res.body.data.uuid })
      }
    })
  })

  after(() => {
    cy.login()
    setUndo(0)
    if (inboxId) cy.api('DELETE', `/api/v1/inboxes/${inboxId}`, null, { failOnStatusCode: false })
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

  it('saves the chosen wait', () => {
    setUndo(0)
    cy.intercept('PUT', '**/agents/me/preferences').as('save')
    cy.visit('/account/preferences')
    cy.get('#undo-send').click()
    cy.contains('[role="option"]', '10s').click()
    cy.wait('@save').its('request.body').should('deep.eq', { undo_send_seconds: 10 })
    cy.reload()
    cy.get('#undo-send').should('contain', '10s')
  })

  it('sends to the recipients shown at Send, even from another conversation', () => {
    setUndo(5)
    captureSend()
    open(first)
    addRecipients('cc', 'boss@example.com')
    addRecipients('bcc', 'secret@example.com')
    editor().type('Reply to everyone')
    send()
    popup().should('be.visible')
    switchTo(second)
    checkFields({ cc: '', bcc: '' })
    checkSent({ to: [first.email], cc: ['boss@example.com'], bcc: ['secret@example.com'] })
    popup().should('not.exist')
    checkFields({ cc: '', bcc: '' })
  })

  it('sends two waiting replies to their own customers', () => {
    setUndo(5)
    captureSend()
    for (const [index, conversation] of [first, second].entries()) {
      if (index === 0) open(conversation)
      else switchTo(conversation)
      addRecipients('cc', `${conversation.name}.cc@example.com`)
      addRecipients('bcc', `${conversation.name}.bcc@example.com`)
      editor().type(`Only for ${conversation.name}`)
      send()
      editor().should('have.text', '')
    }
    cy.wait(['@send', '@send'], { requestTimeout: 15000 }).then((sent) => {
      for (const { name, email, uuid } of [first, second]) {
        const replies = sent.filter(({ request }) => request.url.includes(uuid))
        expect(replies, `replies sent to ${name}`).to.have.length(1)
        expect(replies[0].request.body).to.deep.include({
          message: `<p>Only for ${name}</p>`, to: [email], cc: [`${name}.cc@example.com`], bcc: [`${name}.bcc@example.com`]
        })
      }
    })
  })

  it('puts the text and recipients back on undo and sends nothing', () => {
    setUndo(20)
    captureSend()
    open(first)
    addRecipients('cc', 'boss@example.com')
    addRecipients('bcc', 'secret@example.com')
    editor().type('Not yet')
    send()
    editor().should('have.text', '')
    composer().should('have.attr', 'inert')
    undo()
    editor().should('have.text', 'Not yet')
    composer().should('not.have.attr', 'inert')
    checkFields({ cc: 'boss@example.com', bcc: 'secret@example.com' })
    cy.get('@send.all').should('have.length', 0)
  })

  it('keeps recipients in their own conversation when undo is clicked from another one', () => {
    setUndo(20)
    captureSend()
    open(first)
    addRecipients('cc', 'boss@example.com')
    editor().type('Reply to first')
    send()
    popup().should('be.visible')
    switchTo(second)
    addRecipients('cc', 'keep@example.com')
    undo()
    popup().should('not.exist')
    checkFields({ cc: 'keep@example.com', bcc: '' })
    switchTo(first)
    editor().should('have.text', 'Reply to first')
    checkFields({ cc: 'boss@example.com', bcc: '' })
    cy.get('@send.all').should('have.length', 0)
  })

  it('does not bring back a recipient removed after undo', () => {
    setUndo(20)
    captureSend()
    open(first)
    addRecipients('cc', 'wrong@example.com, right@example.com')
    editor().type('Wrong person')
    send()
    undo()
    checkFields({ cc: 'wrong@example.com, right@example.com', bcc: '' })
    field('cc').clear()
    field('cc').type('right@example.com')
    switchTo(second)
    checkFields({ cc: '', bcc: '' })
    switchTo(first)
    checkFields({ cc: 'right@example.com', bcc: '' })
  })

  it('keeps typed recipients when the customer writes and after switching', () => {
    const message = `Any news ${stamp}`
    setUndo(0)
    captureSend()
    open(first)
    field('to').clear()
    field('to').type(`${first.email}, vendor@example.com`)
    addRecipients('cc', 'boss@example.com')
    cy.api('POST', `/api/v1/conversations/${first.uuid}/messages`, {
      sender_type: 'contact', private: false, message: `<p>${message}</p>`,
      attachments: [], mentions: [], to: [], cc: [], bcc: []
    })
    cy.contains('[data-message-uuid]', message).should('be.visible')
    field('to').should('have.value', `${first.email}, vendor@example.com`)
    checkFields({ cc: 'boss@example.com', bcc: '' })
    switchTo(second)
    checkFields({ cc: '', bcc: '' })
    cy.get(`a[href$="/conversation/${first.uuid}"]`).click()
    field('to').should('have.value', `${first.email}, vendor@example.com`)
    editor().type('For both of you')
    send()
    checkSent({ to: [first.email, 'vendor@example.com'], cc: ['boss@example.com'], bcc: [] })
  })

  for (const seconds of [0, 5]) {
    it(`uses a BCC for one reply only with a ${seconds}s wait`, () => {
      setUndo(seconds)
      captureSend()
      open(first)
      addRecipients('bcc', 'secret@example.com')
      editor().type('First reply')
      send()
      checkSent({ bcc: ['secret@example.com'] })
      composer().should('not.have.attr', 'inert')
      checkFields({ cc: '', bcc: '' })
      editor().type('Second reply')
      send()
      checkSent({ to: [first.email], cc: [], bcc: [] })
    })

    it(`puts recipients back when a send fails with a ${seconds}s wait`, () => {
      setUndo(seconds)
      cy.intercept('POST', messages, failure).as('failedSend')
      open(first)
      addRecipients('cc', 'boss@example.com')
      addRecipients('bcc', 'secret@example.com')
      editor().type('Try again')
      send()
      cy.wait('@failedSend', { requestTimeout: 15000 })
      cy.contains('[data-sonner-toast]', 'Mail server is down').should('be.visible')
      editor().should('have.text', 'Try again')
      checkFields({ cc: 'boss@example.com', bcc: 'secret@example.com' })
      captureSend()
      send()
      checkSent({ to: [first.email], cc: ['boss@example.com'], bcc: ['secret@example.com'] })
    })
  }

  it('keeps a BCC typed during a send that then fails', () => {
    const held = {}
    setUndo(0)
    cy.intercept('POST', messages, (req) =>
      new Cypress.Promise((resolve) => {
        held.fail = () => {
          req.reply(failure)
          resolve()
        }
      })
    ).as('failedSend')
    open(first)
    addRecipients('cc', 'boss@example.com')
    addRecipients('bcc', 'old@example.com')
    editor().type('Try again')
    send()
    cy.wrap(held).should('have.property', 'fail')
    field('bcc').should('not.exist')
    addRecipients('bcc', 'new@example.com')
    field('bcc').should('have.value', 'new@example.com')
    cy.then(() => { held.fail() })
    cy.wait('@failedSend')
    editor().should('have.text', 'Try again')
    checkFields({ cc: 'boss@example.com', bcc: 'new@example.com' })
  })

  for (const leave of [false, true]) {
    it(`puts recipients back when the server does not answer${leave ? ' and the agent left the page' : ''}`, () => {
      setUndo(0)
      // The browser gives up after 10 seconds, long before this answer arrives.
      cy.intercept('POST', messages, { ...failure, delay: 60000 })
      open(first)
      addRecipients('cc', 'boss@example.com')
      editor().type('Try again')
      send()
      editor().should('have.text', '')
      if (leave) {
        cy.get('a[href="/contacts"]').first().click()
        cy.location('pathname').should('eq', '/contacts')
        cy.go('back')
        waitForConversation(first)
      }
      cy.contains('.tiptap.ProseMirror', 'Try again', { timeout: 15000 }).should('be.visible')
      checkFields({ cc: 'boss@example.com', bcc: '' })
    })
  }

  it('fills To when the thread loads after a BCC was typed', () => {
    const thread = {}
    const loaded = new Cypress.Promise((resolve) => { thread.finish = resolve })
    cy.intercept('GET', `**/conversations/${first.uuid}/messages?page=*`, () => loaded)
    cy.visit(`/inboxes/all/conversation/${first.uuid}`)
    addRecipients('bcc', 'secret@example.com')
    field('to').should('have.value', '')
    cy.then(() => { thread.finish() })
    waitForConversation(first)
    checkFields({ cc: '', bcc: 'secret@example.com' })
  })

  it('sends from the picked address after opening another conversation', () => {
    setUndo(0)
    captureSend()
    openAndPickSender(first)
    switchTo(second)
    switchTo(first)
    sender().should('contain', alias)
    editor().type('From billing')
    send()
    checkSent({ to: [first.email], send_from: alias })
  })

  it('keeps the picked address when undo is clicked from another conversation', () => {
    setUndo(10)
    captureSend()
    openAndPickSender(first)
    editor().type('From billing')
    send()
    popup().should('be.visible')
    switchTo(second)
    undo()
    popup().should('not.exist')
    switchTo(first)
    editor().should('have.text', 'From billing')
    sender().should('contain', alias)
    send()
    checkSent({ to: [first.email], send_from: alias })
  })

  it('keeps everyone on the reply when a new message moves people between To and CC', () => {
    const update = `Replied to all ${stamp}`
    setUndo(0)
    captureSend()
    addReply(third, `Adding a colleague ${stamp}`, { to: [third.email], cc: [colleague] })
    open(third)
    checkFields({ cc: colleague, bcc: '' })
    field('to').type(', manager@example.com')
    addReply(third, update, { to: [colleague], cc: [third.email] })
    waitForReply(update)
    field('to').should('have.value', `${third.email}, manager@example.com`)
    checkFields({ cc: colleague, bcc: '' })
    editor().type('For everyone')
    send()
    checkSent({ to: [third.email, 'manager@example.com'], cc: [colleague], bcc: [] })
  })

  it('keeps a removed CC out after a new message, a switch and undo', () => {
    const update = `Another update ${stamp}`
    const recipients = { to: [third.email], cc: [colleague] }
    setUndo(20)
    addReply(third, `Still copying a colleague ${stamp}`, recipients)
    open(third)
    checkFields({ cc: colleague, bcc: '' })
    cy.get('button[aria-label="Remove CC"]').click()
    addReply(third, update, recipients)
    waitForReply(update)
    checkFields({ cc: '', bcc: '' })
    switchTo(first)
    switchTo(third)
    checkFields({ cc: '', bcc: '' })
    editor().type('Only for the customer')
    send()
    undo()
    editor().should('have.text', 'Only for the customer')
    checkFields({ cc: '', bcc: '' })
  })

  it('sends private notes immediately and keeps Undo when another popup closes', () => {
    setUndo(20)
    cy.intercept('POST', messages, (req) => req.reply(req.body.private ? failure : { body: { data: null } })).as('send')
    open(first)
    editor().type('Held reply')
    send()
    popup().should('be.visible')
    cy.get('body').trigger('keydown', { key: 'n', code: 'KeyN', altKey: true })
    cy.contains('[role="tab"]', 'Private note').should('have.attr', 'aria-selected', 'true')
    editor().type('Note to the team')
    send()
    cy.wait('@send').its('request.body.private').should('eq', true)
    cy.contains('[data-sonner-toast]', 'Mail server is down').should('be.visible')
    cy.contains('[data-sonner-toast]', 'Mail server is down', { timeout: 12000 }).should('not.exist')
    popup().should('be.visible')
  })

  it('keeps an edited BCC and follows a new CC in the thread after undo', () => {
    const update = `Copying someone new ${stamp}`
    setUndo(20)
    addReply(third, `Only the customer ${stamp}`, { to: [third.email] })
    open(third)
    checkFields({ cc: '', bcc: '' })
    addRecipients('bcc', 'secret@example.com')
    editor().type('Not yet')
    send()
    undo()
    editor().should('have.text', 'Not yet')
    addReply(third, update, { to: [third.email], cc: ['new.colleague@example.com'] })
    waitForReply(update)
    checkFields({ cc: 'new.colleague@example.com', bcc: 'secret@example.com' })
  })
})
