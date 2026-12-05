// Messenger channel end to end against the stand-in Graph API cypress starts (cypress.config.js).
// The app must run with LIBREDESK_META__API_URL pointing at it, as the CI workflow does.

describe('Integration: Messenger channel', () => {
  const stamp = Date.now()
  const inboxName = `messenger.${stamp}`
  const pageID = `PAGE${stamp}`
  const appSecret = `secret-${stamp}`
  const psid = `PSID${stamp}`
  let inboxID
  let verifyToken
  let conversationUUID

  const event = (mid, text) => ({
    object: 'page',
    entry: [
      {
        id: pageID,
        time: Date.now(),
        messaging: [{ sender: { id: psid }, recipient: { id: pageID }, timestamp: Date.now(), message: { mid, text } }]
      }
    ]
  })

  const post = (payload, secret = appSecret) => {
    const body = JSON.stringify(payload)
    return cy.task('metaMock:sign', { body, secret }).then((signature) =>
      cy.request({
        method: 'POST',
        url: `/webhooks/messenger/${inboxID}`,
        headers: { 'Content-Type': 'application/json', 'X-Hub-Signature-256': signature },
        body,
        failOnStatusCode: false
      })
    )
  }

  const findConversation = () =>
    cy
      .api('GET', '/api/v1/conversations/all?order=desc&order_by=conversations.created_at&page=1&page_size=50')
      .then(({ body }) => body.data.results.find((c) => c.inbox_name === inboxName) ?? null)

  before(() => {
    cy.login()
    cy.task('metaMock:reset')
    cy.api('POST', '/api/v1/inboxes', {
      name: inboxName,
      channel: 'messenger',
      enabled: true,
      config: { page_id: pageID, access_token: 'page-token', app_secret: appSecret }
    }).then(({ status, body }) => {
      expect(status).to.eq(200)
      inboxID = body.data.id
      expect(body.data.from).to.eq('Mock Page')
    })
  })

  beforeEach(() => cy.login())

  it('checks the token and subscribes the page when the inbox is saved', () => {
    cy.waMetaCalls((r) => r.path.endsWith(`/${pageID}`) && r.method === 'GET').then((calls) => {
      expect(calls, 'page check').to.have.length.at.least(1)
    })
    cy.waPoll(
      'the page subscription',
      () => cy.waMetaCalls((r) => r.path.endsWith(`/${pageID}/subscribed_apps`) && r.method === 'POST').then((calls) => (calls.length ? calls : null)),
      Boolean
    )
    cy.api('GET', `/api/v1/inboxes/${inboxID}`).then(({ body }) => {
      verifyToken = body.data.config.verify_token
      expect(verifyToken).to.have.length.greaterThan(10)
      // The token and the app secret never come back.
      expect(JSON.stringify(body.data.config)).not.to.contain('page-token')
      expect(JSON.stringify(body.data.config)).not.to.contain(appSecret)
    })
  })

  it("answers Meta's verification handshake", () => {
    cy.request(`/webhooks/messenger/${inboxID}?hub.mode=subscribe&hub.verify_token=${verifyToken}&hub.challenge=CH42`)
      .its('body')
      .should('eq', 'CH42')
    cy.request({
      url: `/webhooks/messenger/${inboxID}?hub.mode=subscribe&hub.verify_token=wrong&hub.challenge=CH42`,
      failOnStatusCode: false
    })
      .its('status')
      .should('eq', 403)
  })

  it('rejects a delivery signed with another secret', () => {
    post(event(`m.bad.${stamp}`, 'forged'), 'not-the-secret').its('status').should('eq', 403)
  })

  it('stores an inbound message once, even when Meta delivers it twice', () => {
    post(event(`m.1.${stamp}`, 'Hola, ¿dónde está mi pedido?')).its('status').should('eq', 200)
    post(event(`m.1.${stamp}`, 'Hola, ¿dónde está mi pedido?')).its('status').should('eq', 200)

    cy.waPoll('the conversation to be created', findConversation, Boolean).then((conversation) => {
      conversationUUID = conversation.uuid
      expect(conversation.contact.first_name).to.eq('Ana')
    })
    cy.waPoll(
      'the message to be stored',
      () => cy.waMessages(conversationUUID).then((list) => list.filter((m) => m.type === 'incoming')),
      (list) => list.length > 0
    )
    // Give a duplicate time to be processed before counting.
    // eslint-disable-next-line cypress/no-unnecessary-waiting
    cy.wait(1500)
    // conversationUUID is only known once the poll above has run.
    cy.then(() => cy.waMessages(conversationUUID)).then((list) => {
      expect(list.filter((m) => m.type === 'incoming' && m.content.includes('mi pedido'))).to.have.length(1)
    })
  })

  it('sends an agent reply through the Send API', () => {
    cy.api('POST', `/api/v1/conversations/${conversationUUID}/messages`, {
      message: '<p>Lo revisamos ahora mismo</p>',
      sender_type: 'agent'
    })
      .its('status')
      .should('eq', 200)
    cy.waPoll(
      'the reply to reach Meta',
      () => cy.waMetaCalls((r) => r.method === 'POST' && r.path.endsWith(`/${pageID}/messages`)).then((calls) => (calls.length ? calls : null)),
      Boolean
    ).then((calls) => {
      const sent = calls[calls.length - 1].body
      expect(sent.recipient.id).to.eq(psid)
      expect(sent.message.text).to.contain('Lo revisamos ahora mismo')
    })
  })
})
