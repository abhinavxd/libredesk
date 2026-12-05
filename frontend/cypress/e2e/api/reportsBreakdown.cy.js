// Report breakdown per agent, team, inbox or tag, as JSON and as CSV. The spec makes its own API
// inbox, so the inbox row it checks only holds its conversation.
describe('API: report breakdown', () => {
  const stamp = Date.now()
  const inboxName = `breakdown.${stamp}`
  let inboxID

  const breakdown = (query) =>
    cy.api('GET', `/api/v1/reports/breakdown?${query}`, undefined, { failOnStatusCode: false })

  before(() => {
    cy.login()
    cy.api('POST', '/api/v1/inboxes', { name: inboxName, channel: 'api', enabled: true, config: { webhook_url: '' } })
      .then(({ body }) => {
        inboxID = body.data.id
        return cy.api('GET', `/api/v1/inboxes/${inboxID}/api-credentials`)
      })
      .then(({ body }) =>
        cy.request({
          method: 'POST',
          url: new URL(body.data.inbound_url).pathname,
          headers: { Authorization: `Bearer ${body.data.inbound_token}` },
          body: { contact: { identifier: `bd-${stamp}`, first_name: 'Desglose' }, message_id: `bd-${stamp}`, content: 'Hola' }
        })
      )
  })

  beforeEach(() => cy.login())

  after(() => {
    if (inboxID) cy.api('DELETE', `/api/v1/inboxes/${inboxID}`, undefined, { failOnStatusCode: false })
  })

  it('counts the conversations of each inbox', () => {
    breakdown('group_by=inbox&days=7').then(({ status, body }) => {
      expect(status).to.eq(200)
      const row = body.data.find((r) => r.id === inboxID)
      expect(row).to.include({ name: inboxName, conversations: 1, open: 1, resolved: 0, replies: 0 })
    })
  })

  it('groups by agent, team and tag, with a row for unassigned conversations', () => {
    breakdown('group_by=agent&days=7').then(({ body }) => {
      const unassigned = body.data.find((r) => r.id === 0)
      expect(unassigned, 'unassigned row').to.exist
      expect(unassigned.open).to.be.greaterThan(0)
    })
    breakdown('group_by=team&days=7').its('status').should('eq', 200)
    breakdown('group_by=tag&days=7').then(({ status, body }) => {
      expect(status).to.eq(200)
      expect(body.data.every((r) => r.id !== 0), 'tags have no unassigned row').to.eq(true)
    })
  })

  it('exports the same rows as CSV', () => {
    breakdown('group_by=inbox&days=7&format=csv').then(({ status, headers, body }) => {
      expect(status).to.eq(200)
      expect(headers['content-type']).to.include('text/csv')
      expect(headers['content-disposition']).to.match(/attachment; filename="libredesk-inbox-7d-\d{8}\.csv"/)
      const lines = body.replace(/^\ufeff/, '').trim().split('\n')
      expect(lines[0]).to.eq(
        'id,name,conversations,resolved,open,replies,avg_first_response_seconds,avg_resolution_seconds,csat_average,csat_responses'
      )
      expect(lines).to.include(`${inboxID},${inboxName},1,0,1,0,0,0,0.00,0`)
    })
  })

  it('rejects an unknown grouping', () => {
    breakdown('group_by=contact').then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })
})
