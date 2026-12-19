// The steps run in order and share the agents, secrets and recovery codes created by the first ones.

const stamp = Date.now()
const password = 'TwoFactor!123'
const agentEmail = `cypress.2fa.agent.${stamp}@example.com`
const adminEmail = `cypress.2fa.admin.${stamp}@example.com`
const requireTitle = 'Require two-factor authentication for agents'

let agentId
let adminId
let agentSecret
let agentCodes = []
let adminSecret

const createAgent = (email, role) =>
  cy
    .api('POST', '/api/v1/agents', {
      first_name: 'Twofactor',
      last_name: role,
      email,
      roles: [role],
      enabled: true,
      send_welcome_email: false
    })
    .then(({ body }) => {
      const id = body.data.id
      return cy
        .api('PUT', `/api/v1/agents/${id}`, {
          first_name: 'Twofactor',
          last_name: role,
          email,
          roles: [role],
          enabled: true,
          new_password: password
        })
        .then(() => id)
    })

const signIn = (email) => {
  cy.clearCookies()
  cy.visit('/')
  cy.get('#email').type(email)
  cy.get('#password').type(password, { log: false })
  cy.contains('button', 'Sign in').click()
}

const enterCode = (selector, secret) =>
  cy.task('totpCode', secret).then((code) => {
    cy.get(selector).clear()
    cy.get(selector).type(code)
  })

// Signs in through the API, answering the code step when the account has an authenticator.
const apiSignIn = (email, secret) => {
  cy.clearCookies()
  cy.request('POST', '/api/v1/auth/login', { email, password }).then(({ body }) => {
    if (!body.data.two_factor_required) return
    cy.task('totpCode', secret).then((code) =>
      cy.request('POST', '/api/v1/auth/2fa/verify', { code })
    )
  })
}

const readRecoveryCodes = () =>
  cy
    .contains('h3', 'Save your recovery codes')
    .parent()
    .find('li')
    .then(($items) => [...$items].map((item) => item.textContent.trim()))

const setRequired = (value) =>
  cy.api('PUT', '/api/v1/settings/security', { 'security.require_two_factor': value })

// The shared switchField helper matches only visible labels. This one also finds a label below the fold.
const requireSwitch = () =>
  cy
    .contains('form p', requireTitle)
    .then(($label) => cy.get(`button[role="switch"][aria-labelledby="${$label.attr('id')}"]`))

describe('Two-factor authentication', () => {
  before(() => {
    cy.login()
    createAgent(agentEmail, 'Agent').then((id) => {
      agentId = id
    })
    createAgent(adminEmail, 'Admin').then((id) => {
      adminId = id
    })
  })

  after(() => {
    // Turn the requirement off first, or the System login used by the next specs is asked to set up an authenticator.
    if (adminSecret) {
      apiSignIn(adminEmail, adminSecret)
      setRequired(false)
    }
    cy.login()
    if (agentId) cy.api('DELETE', `/api/v1/agents/${agentId}`, null, { failOnStatusCode: false })
    if (adminId) cy.api('DELETE', `/api/v1/agents/${adminId}`, null, { failOnStatusCode: false })
  })

  beforeEach(() => {
    cy.viewport(1280, 800)
  })

  it('sets up an authenticator from Account > Security', () => {
    signIn(agentEmail)
    cy.url().should('include', '/inboxes')

    cy.visit('/account/security')
    cy.get('[role="status"]').should('contain.text', 'Disabled')
    cy.get('#security-setup').click()
    cy.contains('button', 'Continue').click()
    cy.get('#security-error').should('contain.text', 'Password')

    cy.get('#security-password').type(password, { log: false })
    cy.contains('button', 'Continue').click()
    cy.get('img[alt^="QR code"]').should('be.visible')
    cy.get('details code')
      .invoke('text')
      .then((secret) => {
        agentSecret = secret.trim()
        expect(agentSecret).to.match(/^[A-Z2-7]+$/)
      })

    cy.get('#security-code').type('000000')
    cy.contains('button', 'Enable').click()
    cy.get('#security-error').should('contain.text', 'invalid')

    cy.then(() => enterCode('#security-code', agentSecret))
    cy.contains('button', 'Enable').click()
    readRecoveryCodes().then((codes) => {
      expect(codes).to.have.length(10)
      agentCodes = codes
    })
    cy.contains('button', 'Download').should('be.visible')
    cy.contains('button', 'I have saved my recovery codes').click()

    cy.get('[role="status"]').should('contain.text', 'Enabled')
    cy.contains('10 remaining').should('be.visible')
    cy.contains('button', 'Disable').should('be.visible')
  })

  it('asks for the authenticator code at sign-in', () => {
    signIn(agentEmail)
    cy.get('#two-factor-code').should('be.visible')
    cy.getCookie('libredesk_session').should('be.null')
    cy.url().should('not.include', '/inboxes')

    cy.contains('button', 'Verify code').click()
    cy.get('#two-factor-error').should('contain.text', 'No code entered')

    cy.get('#two-factor-code').type('000000')
    cy.contains('button', 'Verify code').click()
    cy.get('#two-factor-error').should('contain.text', 'invalid')

    cy.then(() => enterCode('#two-factor-code', agentSecret))
    cy.contains('button', 'Verify code').click()
    cy.url().should('include', '/inboxes')
  })

  it('accepts each recovery code once', () => {
    signIn(agentEmail)
    cy.contains('button', 'Use a recovery code').click()
    cy.get('#two-factor-code').type(agentCodes[0])
    cy.contains('button', 'Verify code').click()
    cy.url().should('include', '/inboxes')

    signIn(agentEmail)
    cy.contains('button', 'Use a recovery code').click()
    cy.get('#two-factor-code').type(agentCodes[0])
    cy.contains('button', 'Verify code').click()
    cy.get('#two-factor-error').should('contain.text', 'invalid')
  })

  it('returns to the password form from the code step', () => {
    signIn(agentEmail)
    cy.get('#two-factor-code').should('be.visible')
    cy.contains('button', 'Back to login').click()
    cy.get('#two-factor-code').should('not.exist')
    cy.get('#email').should('be.visible')
    cy.get('#password').should('have.value', '')
  })

  it('lets an admin retry an unavailable status without showing Disabled', () => {
    cy.login()
    cy.intercept(
      { method: 'GET', url: `**/api/v1/agents/${agentId}/2fa`, times: 1 },
      { statusCode: 500 }
    )
    cy.visit(`/admin/teams/agents/${agentId}/edit`)
    cy.contains('label', 'Two-factor authentication').parent().as('section')
    cy.get('@section')
      .should('contain.text', 'Status unavailable')
      .and('not.contain.text', 'Disabled')
    cy.get('@section').contains('button', 'Try again').click()
    cy.get('@section').should('contain.text', 'Enabled')
  })

  it("lets an admin reset an agent's two-factor", () => {
    cy.login()
    cy.intercept('DELETE', `**/api/v1/agents/${agentId}/2fa`).as('resetTwoFactor')
    cy.visit(`/admin/teams/agents/${agentId}/edit`)

    cy.contains('label', 'Two-factor authentication').parent().as('section')
    cy.get('@section').should('contain.text', 'Enabled')
    cy.get('@section').contains('button', 'Reset').click()
    cy.get('[role="alertdialog"]').should('contain.text', 'signs them out')
    cy.get('[role="alertdialog"]').contains('button', 'Reset').click()
    cy.wait('@resetTwoFactor').its('response.statusCode').should('eq', 200)
    cy.get('@section').should('contain.text', 'Disabled')
    cy.get('@section').contains('button', 'Reset').should('not.exist')

    signIn(agentEmail)
    cy.url().should('include', '/inboxes')
  })

  it('disables the switch and save button when security settings fail to load', () => {
    apiSignIn(adminEmail)
    cy.intercept('GET', '**/api/v1/settings/security', { statusCode: 500 }).as('getSecurity')
    cy.visit('/admin/two-factor')
    cy.wait('@getSecurity')
    requireSwitch().should('be.disabled')
    cy.contains('button', 'Save').should('be.disabled')
  })

  it('refuses to require two-factor while the admin has none', () => {
    signIn(adminEmail)
    cy.url().should('include', '/inboxes')
    cy.intercept('PUT', '**/api/v1/settings/security').as('saveSecurity')

    cy.visit('/admin/two-factor')
    cy.contains('a[href="/admin/two-factor"]', '2FA').should('be.visible')
    requireSwitch().should('have.attr', 'aria-checked', 'false')
    requireSwitch().click()
    cy.contains('button', 'Save').click()
    cy.wait('@saveSecurity').its('response.statusCode').should('eq', 400)
    cy.contains('Two-factor authentication is not set up on your account').should('be.visible')

    cy.api('GET', '/api/v1/settings/security')
      .its('body.data')
      .should('have.property', 'security.require_two_factor', false)
  })

  it('requires setup at the next password sign-in', () => {
    apiSignIn(adminEmail)
    cy.api('POST', '/api/v1/users/me/2fa/setup', { password }).then(({ body }) => {
      adminSecret = body.data.secret
      cy.task('totpCode', adminSecret).then((code) =>
        cy.api('POST', '/api/v1/users/me/2fa/enable', { password, code })
      )
    })

    cy.intercept('PUT', '**/api/v1/settings/security').as('saveSecurity')
    cy.visit('/admin/two-factor')
    requireSwitch().should('have.attr', 'aria-checked', 'false')
    requireSwitch().click()
    cy.contains('button', 'Save').click()
    cy.wait('@saveSecurity').its('response.statusCode').should('eq', 200)
    cy.api('GET', '/api/v1/settings/security')
      .its('body.data')
      .should('have.property', 'security.require_two_factor', true)

    signIn(agentEmail)
    cy.contains('Two-factor authentication is required for your account').should('be.visible')
    cy.getCookie('libredesk_session').should('be.null')
    cy.get('img[alt^="QR code"]').should('be.visible')
    cy.get('details code')
      .invoke('text')
      .then((secret) => {
        agentSecret = secret.trim()
      })

    cy.contains('button', 'Enable').click()
    cy.get('#two-factor-setup-error').should('contain.text', 'No code entered')

    cy.then(() => enterCode('#two-factor-setup-code', agentSecret))
    cy.contains('button', 'Enable').click()
    readRecoveryCodes().should('have.length', 10)
    cy.contains('button', 'I have saved my recovery codes').click()
    cy.url().should('include', '/inboxes')
  })

  it('keeps the requirement when General settings are saved', () => {
    apiSignIn(adminEmail, adminSecret)
    cy.api('GET', '/api/v1/settings/general').then(({ body }) =>
      cy.api('PUT', '/api/v1/settings/general', body.data)
    )
    cy.api('GET', '/api/v1/settings/security')
      .its('body.data')
      .should('have.property', 'security.require_two_factor', true)
  })

  it('keeps required two-factor turned on for the agent', () => {
    apiSignIn(agentEmail, agentSecret)
    cy.visit('/account/security')
    cy.get('[role="status"]').should('contain.text', 'Enabled')
    cy.contains('Two-factor authentication is required for all agents').should('be.visible')
    cy.contains('button', 'Disable').should('not.exist')

    cy.api(
      'POST',
      '/api/v1/users/me/2fa/disable',
      { password, code: '000000' },
      { failOnStatusCode: false }
    )
      .its('status')
      .should('eq', 403)
  })

  it('returns to the password form from required setup without a session', () => {
    // System has no authenticator while setup is required, so the enrolled admin does the reset.
    apiSignIn(adminEmail, adminSecret)
    cy.api('DELETE', `/api/v1/agents/${agentId}/2fa`).its('status').should('eq', 200)

    signIn(agentEmail)
    cy.get('#two-factor-setup-code').should('be.visible')
    cy.contains('button', 'Back to login').click()
    cy.get('#email').should('be.visible')
    cy.getCookie('libredesk_session').should('be.null')
  })
})
