// Account lockout and two-factor sign-in, through the API. CI sets
// rate_limit.login_lockout.max_attempts to 3; the loops below stop at the first 429, so the spec
// also passes with the default of 10.
describe('API: account security', () => {
  const stamp = Date.now()
  const password = 'Lockout-pass-123!'
  const lockedEmail = `locked.${stamp}@example.com`
  const twoFactorEmail = `twofa.${stamp}@example.com`
  const agentIds = []

  // signIn posts the login form without the session of the System user.
  const signIn = (email, pass) =>
    cy.request({
      method: 'POST',
      url: '/api/v1/auth/login',
      body: { email, password: pass },
      failOnStatusCode: false
    })

  const createAgent = (email) =>
    cy.api('POST', '/api/v1/agents', {
      first_name: 'Security', email, roles: ['Agent'], send_welcome_email: false
    }).then(({ body }) => {
      const id = body.data.id
      agentIds.push(id)
      return cy.api('PUT', `/api/v1/agents/${id}`, {
        first_name: 'Security', email, roles: ['Agent'], enabled: true, new_password: password
      }).then(() => id)
    })

  // failUntilLocked repeats a failing request until the server answers 429.
  const failUntilLocked = (attempt, left = 12) => {
    expect(left, 'locked before running out of attempts').to.be.greaterThan(0)
    return attempt().then((res) => {
      if (res.status === 429) return res
      expect(res.status).to.be.oneOf([400, 401, 403])
      return failUntilLocked(attempt, left - 1)
    })
  }

  before(() => {
    cy.login()
    createAgent(lockedEmail)
    createAgent(twoFactorEmail)
  })

  after(() => {
    cy.clearCookies()
    cy.login()
    agentIds.forEach((id) => cy.api('DELETE', `/api/v1/agents/${id}`, undefined, { failOnStatusCode: false }))
  })

  it('locks the account after repeated wrong passwords, even for the right one', () => {
    cy.clearCookies()
    failUntilLocked(() => signIn(lockedEmail, 'wrong-password')).then((res) => {
      expect(Number(res.headers['retry-after'])).to.be.greaterThan(0)
    })
    signIn(lockedEmail, password).then(({ status, headers }) => {
      expect(status).to.eq(429)
      expect(Number(headers['retry-after'])).to.be.greaterThan(0)
    })
    // The lock is per account: other users still sign in.
    signIn(twoFactorEmail, password).its('status').should('eq', 200)
  })

  it('asks for a second factor once two-factor is on, and locks after wrong codes', () => {
    // Turn two-factor on as the agent.
    cy.clearCookies()
    signIn(twoFactorEmail, password).its('status').should('eq', 200)
    cy.api('POST', '/api/v1/agents/me/2fa/setup').then(({ body }) => {
      const secret = body.data.secret
      expect(secret).to.match(/^[A-Z2-7]+$/)
      cy.task('totp', { secret }).then((code) => {
        cy.api('POST', '/api/v1/agents/me/2fa/enable', { code, password }).then((res) => {
          expect(res.body.data.recovery_codes).to.have.length.greaterThan(0)
        })
      })
      cy.api('GET', '/api/v1/agents/me/2fa').its('body.data.enabled').should('eq', true)

      // The password alone now only earns a challenge.
      cy.clearCookies()
      signIn(twoFactorEmail, password).then(({ status, body }) => {
        expect(status).to.eq(200)
        expect(body.data.two_factor_required).to.eq(true)
        expect(body.data.two_factor_token).to.be.a('string').and.not.be.empty
        const token = body.data.two_factor_token

        // Without the second step there is no session.
        cy.request({ url: '/api/v1/agents/me', failOnStatusCode: false }).its('status').should('eq', 401)

        // A right code completes the sign-in. Codes are single use, so take the next step's.
        cy.task('totp', { secret, offset: 1 }).then((code) => {
          cy.request('POST', '/api/v1/auth/login/2fa', { token, code }).its('status').should('eq', 200)
        })
        cy.request('/api/v1/agents/me').its('body.data.email').should('eq', twoFactorEmail)
      })

      // Wrong codes lock the user, and then the right password is refused as well.
      cy.clearCookies()
      failUntilLocked(() =>
        signIn(twoFactorEmail, password).then((res) => {
          if (res.status !== 200) return res
          return cy.request({
            method: 'POST',
            url: '/api/v1/auth/login/2fa',
            body: { token: res.body.data.two_factor_token, code: '000000' },
            failOnStatusCode: false
          })
        })
      )
      signIn(twoFactorEmail, password).its('status').should('eq', 429)
    })
  })

  it('lets an admin reset the second factor', () => {
    cy.clearCookies()
    cy.login()
    const id = agentIds[1]
    cy.api('DELETE', `/api/v1/agents/${id}/2fa`).its('status').should('eq', 200)
  })
})
