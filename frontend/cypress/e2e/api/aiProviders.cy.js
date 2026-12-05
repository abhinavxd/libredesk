// AI provider settings with DeepSeek: it serves completions only, so it is refused for
// embeddings. The spec restores the completion settings it found.
describe('API: AI providers (DeepSeek)', () => {
  let original

  before(() => {
    cy.login()
    cy.api('GET', '/api/v1/ai/config/completion').then(({ body }) => {
      original = body.data
    })
  })

  beforeEach(() => cy.login())

  after(() => {
    cy.login()
    if (original) cy.api('PUT', '/api/v1/ai/config/completion', original)
  })

  it('saves DeepSeek for completions and never returns the key', () => {
    cy.api('PUT', '/api/v1/ai/config/completion', { provider: 'deepseek', api_key: 'sk-deepseek-e2e' })
      .its('status')
      .should('eq', 200)
    cy.api('GET', '/api/v1/ai/config/completion').then(({ body }) => {
      expect(body.data.provider).to.eq('deepseek')
      expect(body.data.has_api_key).to.eq(true)
      expect(JSON.stringify(body.data)).not.to.include('sk-deepseek-e2e')
    })
  })

  it('refuses DeepSeek for embeddings', () => {
    cy.api('GET', '/api/v1/ai/config/embedding').then(({ body }) => {
      const before = body.data
      cy.api('PUT', '/api/v1/ai/config/embedding', { provider: 'deepseek', api_key: 'sk-deepseek-e2e' }, { failOnStatusCode: false })
        .then(({ status, body: res }) => {
          expect(status).to.eq(400)
          expect(res.error_type).to.eq('InputException')
          expect(res.message).to.match(/embedding/i)
        })
      cy.api('GET', '/api/v1/ai/config/embedding').its('body.data.provider').should('eq', before.provider)
    })
  })
})
