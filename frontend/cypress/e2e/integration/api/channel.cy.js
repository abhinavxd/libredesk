// API channel end to end: an external system posts customer messages with the inbox token, and
// agent replies reach its webhook signed with the inbox secret. The webhook receiver is the
// /hooks/ endpoint of the stand-in server cypress starts (cypress.config.js).

describe('Integration: API channel', () => {
  const stamp = Date.now()
  const inboxName = `api.${stamp}`
  const hookPath = `/hooks/${stamp}`
  const identifier = `cust-${stamp}`
  let inboxID
  let creds
  let inboundPath
  let conversationUUID

  const post = (body, token = creds.inbound_token) =>
    cy.request({
      method: 'POST',
      url: inboundPath,
      headers: { Authorization: `Bearer ${token}` },
      body,
      failOnStatusCode: false
    })

  const message = {
    contact: { identifier, first_name: 'Ana', email: `ana.${stamp}@example.com` },
    message_id: `ext-1-${stamp}`,
    content: 'Hola, ¿dónde está mi pedido?',
    attachments: [{ name: 'ticket.txt', content_type: 'text/plain', data: btoa('pedido 1001') }]
  }

  before(() => {
    cy.login()
    cy.api('POST', '/api/v1/inboxes', {
      name: inboxName,
      channel: 'api',
      enabled: true,
      config: { webhook_url: `http://127.0.0.1:9099${hookPath}` }
    }).then(({ body }) => {
      inboxID = body.data.id
    })
  })

  beforeEach(() => cy.login())

  after(() => {
    if (inboxID) cy.api('DELETE', `/api/v1/inboxes/${inboxID}`, undefined, { failOnStatusCode: false })
  })

  it('hands out credentials only through their own endpoint', () => {
    cy.api('GET', `/api/v1/inboxes/${inboxID}/api-credentials`).then(({ body }) => {
      creds = body.data
      expect(creds.inbound_token).to.be.a('string').and.not.be.empty
      expect(creds.webhook_secret).to.be.a('string').and.not.be.empty
      expect(creds.inbound_url).to.include('/api/v1/channels/api/')
      inboundPath = new URL(creds.inbound_url).pathname
    })
    cy.api('GET', `/api/v1/inboxes/${inboxID}`).then(({ body }) => {
      const config = JSON.stringify(body.data)
      expect(config).not.to.include(creds.inbound_token)
      expect(config).not.to.include(creds.webhook_secret)
    })
  })

  it('refuses a wrong token and a message without a contact', () => {
    post(message, 'not-the-token').its('status').should('eq', 401)
    post({ content: 'sin contacto' }).its('status').should('eq', 400)
  })

  it('stores a message once, however many times it is posted', () => {
    post(message).then(({ status, body }) => {
      expect(status).to.eq(200)
      conversationUUID = body.data.conversation_uuid
      post(message).its('body.data.message_uuid').should('eq', body.data.message_uuid)
    })
    post({ contact: { identifier }, message_id: `ext-2-${stamp}`, content: 'Sigo esperando' })
      .its('body.data.conversation_uuid')
      .should((uuid) => expect(uuid).to.eq(conversationUUID))

    cy.then(() => cy.api('GET', `/api/v1/conversations/${conversationUUID}`))
      .its('body.data.contact.first_name')
      .should('eq', 'Ana')
    cy.then(() => cy.waMessages(conversationUUID)).then((messages) => {
      const incoming = messages.filter((m) => m.type === 'incoming')
      expect(incoming).to.have.length(2)
      expect(incoming.some((m) => m.attachments?.length === 1), 'attachment kept').to.eq(true)
    })
  })

  it('delivers agent replies to the webhook, signed, retrying a failed delivery', () => {
    // The first delivery gets a 503; the reply must still arrive.
    cy.task('metaMock:failHook', 1)
    cy.then(() =>
      cy.api('POST', `/api/v1/conversations/${conversationUUID}/messages`, {
        message: '<p>Tu pedido sale <strong>hoy</strong>.</p>',
        private: false,
        sender_type: 'agent'
      })
    )
    cy.waPoll(
      'the reply delivered to the webhook',
      () => cy.waMetaCalls((r) => r.path === hookPath && !r.failed),
      (calls) => calls.length > 0,
      120
    ).then(([hook]) => {
      expect(hook.event).to.eq('message.created')
      expect(hook.body.conversation.uuid).to.eq(conversationUUID)
      expect(hook.body.contact.identifier).to.eq(identifier)
      expect(hook.body.message.text_content).to.include('hoy')
      cy.task('metaMock:sign', { body: hook.raw, secret: creds.webhook_secret }).should('eq', hook.signature)
    })
    cy.waMetaCalls((r) => r.path === hookPath && r.failed).should('have.length', 1)
    cy.waPoll(
      'the reply marked sent',
      () => cy.waMessages(conversationUUID),
      (messages) => messages.some((m) => m.type === 'outgoing' && m.status === 'sent')
    )
  })
})
