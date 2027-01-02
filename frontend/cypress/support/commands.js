// ***********************************************
// This example commands.js shows you how to
// create various custom commands and overwrite
// existing commands.
//
// For more comprehensive examples of custom
// commands please read more here:
// https://on.cypress.io/custom-commands
// ***********************************************
//
//
// -- This is a parent command --
// Cypress.Commands.add('login', (email, password) => { ... })
//
//
// -- This is a child command --
// Cypress.Commands.add('drag', { prevSubject: 'element'}, (subject, options) => { ... })
//
//
// -- This is a dual command --
// Cypress.Commands.add('dismiss', { prevSubject: 'optional'}, (subject, options) => { ... })
//
//
// -- This will overwrite an existing command --
// Cypress.Commands.overwrite('visit', (originalFn, url, options) => { ... })

// Real login as the System user. Caches the session (and the csrf_token cookie
// the backend sets on login) across specs so subsequent writes don't 403.
Cypress.Commands.add('login', () => {
  const email = Cypress.env('SYSTEM_EMAIL') || 'System'
  const password = Cypress.env('SYSTEM_PASSWORD') || 'StrongPass!123'
  cy.session(
    'system-agent',
    () => {
      cy.visit('/')
      cy.get('#email').clear().type(email)
      cy.get('#password').clear().type(password, { log: false })
      cy.contains('button', 'Sign in').click()
      cy.url().should('include', '/inboxes')
    },
    {
      cacheAcrossSpecs: true,
      validate() {
        cy.request('/api/v1/agents/me').its('status').should('eq', 200)
      }
    }
  )
  cy.clearLocalStorage('replyBoxMinimized')
})

Cypress.Commands.add('setEmailInboxSection', (section, open) => {
  cy.get(`[data-section="${section}"] > h3 > button`).then(($trigger) => {
    if ($trigger.attr('aria-expanded') !== String(open)) cy.wrap($trigger).click()
  })
})

Cypress.Commands.add('toggleEmailInboxAdvanced', (connection) => {
  cy.setEmailInboxSection(connection, true)
  cy.get(`[data-connection="${connection}"]`).contains('button', 'Advanced').click()
})

Cypress.Commands.add('selectOption', (triggerLabel, optionText) => {
  cy.contains('button[role="combobox"]', triggerLabel).click()
  cy.get('[role="option"]').contains(optionText).click()
})

// The message row of an incoming email, found by its text. cy.contains() does not look inside frames.
Cypress.Commands.add('incomingEmail', (text, options = {}) =>
  cy
    .get('[data-message-uuid] iframe', options)
    .filter((_, frame) => frame.contentDocument.body.textContent.includes(text))
    .should('have.length', 1)
    .closest('[data-message-uuid]')
)

// Authenticated API request. Writes need the X-CSRFTOKEN header echoing the
// csrf_token cookie the backend set at login, else they are rejected with 403.
// Pass failOnStatusCode: false to assert on error responses.
Cypress.Commands.add('api', (method, path, body, options = {}) => {
  return cy.getCookie('csrf_token').then((cookie) => {
    const { headers, ...rest } = options
    return cy.request({
      method,
      url: path,
      body,
      ...rest,
      headers: {
        ...(cookie ? { 'X-CSRFTOKEN': cookie.value } : {}),
        ...headers
      }
    })
  })
})

Cypress.Commands.add('openImagePicker', (label) => {
  cy.get(`button[aria-label="${label}"]:visible`).click()
  cy.get('[role="dialog"]').should('be.visible')
})

Cypress.Commands.add('setImageURL', (label, url) => {
  cy.openImagePicker(label)
  cy.contains('[role="dialog"] [role="tab"]', 'Paste URL').click()
  cy.get('[role="dialog"] input[type="text"]').clear()
  cy.get('[role="dialog"] input[type="text"]').type(url)
  cy.contains('[role="dialog"] button', 'Use image').click()
  cy.get('[role="dialog"]').should('not.exist')
})

Cypress.Commands.add('checkImageURL', (label, url) => {
  cy.openImagePicker(label)
  cy.contains('[role="dialog"] [role="tab"]', 'Paste URL').click()
  cy.get('[role="dialog"] input[type="text"]').should('have.value', url)
  cy.contains('[role="dialog"] button', 'Cancel').click()
  cy.get('[role="dialog"]').should('not.exist')
})
