// Overview heatmap: conversations created and resolved per day and hour. The spec makes its
// own API inbox so the counts it checks are not shared with other specs.
describe('API: overview heatmap', () => {
  const stamp = Date.now()
  let inboxID
  let conversationUUID

  const heatmap = (query) => cy.api('GET', `/api/v1/reports/overview/heatmap?${query}`, undefined, { failOnStatusCode: false })
  const total = (cells) => cells.reduce((sum, c) => sum + c.count, 0)

  before(() => {
    cy.login()
    cy.api('POST', '/api/v1/inboxes', { name: `heatmap.${stamp}`, channel: 'api', enabled: true, config: { webhook_url: '' } })
      .then(({ body }) => {
        inboxID = body.data.id
        return cy.api('GET', `/api/v1/inboxes/${inboxID}/api-credentials`)
      })
      .then(({ body }) =>
        cy.request({
          method: 'POST',
          url: new URL(body.data.inbound_url).pathname,
          headers: { Authorization: `Bearer ${body.data.inbound_token}` },
          body: { contact: { identifier: `heat-${stamp}`, first_name: 'Heat' }, message_id: `heat-${stamp}`, content: 'Hola' }
        })
      )
      .then(({ body }) => {
        conversationUUID = body.data.conversation_uuid
      })
  })

  beforeEach(() => cy.login())

  after(() => {
    if (inboxID) cy.api('DELETE', `/api/v1/inboxes/${inboxID}`, undefined, { failOnStatusCode: false })
  })

  it('lists every day of the range, ending today', () => {
    heatmap('metric=conversations&days=7&inbox_id=0').then(({ status, body }) => {
      expect(status).to.eq(200)
      expect(body.data.dates).to.have.length(7)
      const sorted = [...body.data.dates].sort()
      expect(body.data.dates).to.deep.eq(sorted)
      body.data.cells.forEach((c) => {
        expect(body.data.dates).to.include(c.date)
        expect(c.hour).to.be.within(0, 23)
        expect(c.count).to.be.greaterThan(0)
      })
    })
  })

  it('counts the conversations of one inbox', () => {
    heatmap(`metric=conversations&days=7&inbox_id=${inboxID}`).then(({ body }) => {
      expect(total(body.data.cells)).to.eq(1)
      expect(body.data.cells[0].date).to.eq(body.data.dates[body.data.dates.length - 1])
    })
    heatmap(`metric=resolutions&days=7&inbox_id=${inboxID}`).its('body.data.cells').should('have.length', 0)
  })

  it('counts a resolution once the conversation is resolved', () => {
    cy.api('PUT', `/api/v1/conversations/${conversationUUID}/status`, { status: 'Resolved' }).its('status').should('eq', 200)
    heatmap(`metric=resolutions&days=7&inbox_id=${inboxID}`).then(({ body }) => {
      expect(total(body.data.cells)).to.eq(1)
    })
  })

  it('caps the range and rejects an unknown metric', () => {
    heatmap('metric=resolutions&days=999').its('body.data.dates').should('have.length', 31)
    heatmap('metric=bogus').then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })
})
