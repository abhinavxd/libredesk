// Incoming HTML is shown in a frame that cannot run scripts or reach the page around it.
// The customer side is simulated over the API with messages:write_as_contact.

describe('Incoming email HTML', () => {
  const stamp = Date.now()
  const roleName = `Email HTML Role ${stamp}`
  const agentEmail = `email.html.agent.${stamp}@example.com`
  const agentPassword = 'StrongPass!123'
  const smtpHost = Cypress.env('SMTP_HOST') || '127.0.0.1'
  const smtpPort = Number(Cypress.env('SMTP_PORT') || 1025)
  const imageUrl = `${Cypress.config('baseUrl')}/images/pwa-icon-192.png`

  const runScript = 'window.__ldRan=1;window.parent.__ldRan=1'
  const hidePage = 'html, body, #app { display: none !important; opacity: 0 !important }'
  const hostile = {
    scriptTags: `<p>scriptTags ${stamp}</p><script>${runScript}</script><img src="x" onerror="${runScript}"><svg onload="${runScript}"></svg><iframe srcdoc="<script>parent.parent.__ldRan=1</script>"></iframe>`,
    scriptInCss: `<div><p>scriptInCss ${stamp}</p><style>p{font-family:"\\3C /style\\3E \\3C img src=x onerror='${runScript}'\\3E ";}</style></div>`,
    hidesPage: `<style>@media all { @supports (display:block) { ${hidePage} } }</style><p>hidesPage ${stamp}</p>`,
    nestedRule: `<style>p { html:has(&) body, html:has(&) #app { display: none; position: fixed } }</style><p>nestedRule ${stamp}</p>`,
    coversPage: `<style>div { position: fixed !important; inset: 0 !important; z-index: 99999 !important; width: 9000px !important; height: 9000px !important; margin: -3000px !important; background: red !important }</style><div>coversPage ${stamp}</div>`,
    appClasses: `<a class="fixed inset-0 z-50 bg-background" href="https://attacker.invalid/">appClasses ${stamp}</a>`,
    leavesPage: `<meta http-equiv="refresh" content="0;url=https://attacker.invalid/"><base href="https://attacker.invalid/"><form action="https://attacker.invalid/"><input name="q"><button>Go</button></form><p>leavesPage ${stamp}</p>`
  }
  const lastText = `Last message ${stamp}`
  const formatted = [
    '<style>body { color: rgb(200, 0, 0) } .loud { color: rgb(0, 128, 0) }</style>',
    `<p>Formatted ${stamp}</p><p class="loud">Styled</p>`,
    '<ul><li>item</li></ul><table><tr><td>cell</td></tr></table>',
    '<a href="https://example.com/doc">a link</a> <a href="javascript:void 0">bad link</a>'
  ].join('')
  const crashing = `<style type="text/plain">p{}</style><p>Kept text ${stamp}</p>`
  const quoted = `<p>Reply ${stamp}</p><blockquote><p>Earlier ${stamp}</p></blockquote>`
  const picture = `<p>Picture ${stamp}</p><a href="https://example.com/"><img src="${imageUrl}" alt="logo"></a>`

  let inboxId
  let roleId
  let agentId
  let formattedConversation
  let hostileConversation

  const loginAsAgent = () => {
    cy.session(
      agentEmail,
      () => {
        cy.visit('/')
        cy.get('#email').clear()
        cy.get('#email').type(agentEmail)
        cy.get('#password').clear()
        cy.get('#password').type(agentPassword, { log: false })
        cy.contains('button', 'Sign in').click()
        cy.url().should('include', '/inboxes')
      },
      {
        validate() {
          cy.request('/api/v1/agents/me').its('status').should('eq', 200)
        }
      }
    )
  }

  const createConversation = (subject, contents) =>
    cy
      .api('POST', '/api/v1/conversations', {
        inbox_id: inboxId,
        contact_email: `email.html.customer.${stamp}@example.com`,
        first_name: 'Email',
        last_name: `Customer${stamp}`,
        subject,
        content: contents[0],
        initiator: 'contact'
      })
      .then(({ body }) => {
        contents.slice(1).forEach((message) => {
          cy.api('POST', `/api/v1/conversations/${body.data.uuid}/messages`, { message, sender_type: 'contact' })
            .its('status')
            .should('eq', 200)
        })
        return cy.wrap(body.data.uuid, { log: false })
      })

  const openConversation = (uuid) => {
    cy.intercept('GET', '**/messages?page=*').as('loadMessages')
    // Dark mode recolors email text, so the color checks need the light theme.
    cy.visit(`/inboxes/all/conversation/${uuid}`, {
      onBeforeLoad: (win) => win.localStorage.setItem('vueuse-color-scheme', 'light')
    })
    cy.wait('@loadMessages')
  }

  const emailBody = (text) => cy.incomingEmail(text).find('iframe').its('0.contentDocument.body').then(cy.wrap)

  const pageIsIntact = () => {
    cy.window().then((win) => expect(win.__ldRan, 'script from an email').to.be.undefined)
    cy.get('html').should('have.css', 'display', 'block')
    cy.get('body').should('have.css', 'display', 'block')
    cy.get('#app').should('have.css', 'display', 'block').and('have.css', 'opacity', '1')
    cy.url().should('include', `/conversation/${hostileConversation}`)
  }

  before(() => {
    cy.login()
    cy.api('POST', '/api/v1/roles', {
      name: roleName,
      description: 'Agent role that may post messages on behalf of a contact',
      permissions: [
        'conversations:read_all',
        'conversations:read_unassigned',
        'conversations:read_assigned',
        'conversations:read',
        'conversations:write',
        'messages:read',
        'messages:write',
        'messages:write_as_contact',
        'view:manage'
      ]
    }).then(({ body }) => {
      roleId = body.data.id
    })
    cy.api('POST', '/api/v1/agents', {
      first_name: 'Email',
      last_name: `Agent${stamp}`,
      email: agentEmail,
      roles: [roleName],
      enabled: true,
      send_welcome_email: false
    }).then(({ body }) => {
      agentId = body.data.id
      cy.api('PUT', `/api/v1/agents/${agentId}`, {
        first_name: 'Email',
        last_name: `Agent${stamp}`,
        email: agentEmail,
        roles: [roleName],
        enabled: true,
        new_password: agentPassword
      })
    })
    cy.api('POST', '/api/v1/inboxes', {
      name: `Email HTML Inbox ${stamp}`,
      channel: 'email',
      enabled: true,
      from: `Email HTML <email-html+${stamp}@cypress.test>`,
      config: {
        auth_type: 'password',
        imap: [],
        smtp: [
          {
            host: smtpHost,
            port: smtpPort,
            auth_protocol: 'none',
            max_conns: 2,
            idle_timeout: '5s',
            pool_wait_timeout: '5s',
            max_msg_retries: 1,
            tls_type: 'none'
          }
        ]
      }
    }).then(({ body }) => {
      inboxId = body.data.id
    })
    loginAsAgent()
    cy.then(() => createConversation(`Formatted ${stamp}`, [formatted, crashing, quoted, picture])).then((uuid) => {
      formattedConversation = uuid
    })
    cy.then(() =>
      createConversation(`Hostile ${stamp}`, [...Object.values(hostile), `<p>${lastText}</p>`])
    ).then((uuid) => {
      hostileConversation = uuid
    })
  })

  // Conversations have no delete endpoint, so they stay. A failed cleanup must not hide the real failure.
  after(() => {
    cy.login()
    const drop = (path) => cy.api('DELETE', path, null, { failOnStatusCode: false })
    if (inboxId) drop(`/api/v1/inboxes/${inboxId}`)
    if (agentId) drop(`/api/v1/agents/${agentId}`)
    if (roleId) drop(`/api/v1/roles/${roleId}`)
  })

  beforeEach(() => {
    cy.viewport(1440, 900)
    loginAsAgent()
  })

  it('keeps the email styles and opens links in a new tab', () => {
    openConversation(formattedConversation)
    emailBody(`Formatted ${stamp}`).within(() => {
      cy.contains('p', `Formatted ${stamp}`).should('have.css', 'color', 'rgb(200, 0, 0)')
      cy.contains('p', 'Styled').should('have.css', 'color', 'rgb(0, 128, 0)')
      cy.get('ul').should('have.css', 'list-style-type', 'disc')
      cy.contains('a', 'a link').should('have.attr', 'href', 'https://example.com/doc').and('have.attr', 'target', '_blank')
      cy.contains('a', 'bad link').should('have.attr', 'href', '')
    })
  })

  it('shows an email the sanitizer cannot parse without its styles', () => {
    openConversation(formattedConversation)
    cy.incomingEmail(`Kept text ${stamp}`).find('iframe').should('be.visible')
  })

  it('sizes the frame to the email and folds quoted text', () => {
    openConversation(formattedConversation)
    cy.incomingEmail(`Reply ${stamp}`).as('email')
    const frameHeight = () => cy.get('@email').find('iframe').invoke('height')
    emailBody(`Reply ${stamp}`).find('blockquote').should('have.css', 'display', 'none')
    frameHeight().then((folded) => {
      cy.get('@email').contains('Show quoted text').click()
      emailBody(`Reply ${stamp}`).find('blockquote').should('have.css', 'display', 'block')
      frameHeight().should('be.greaterThan', folded)
      cy.get('@email').contains('Hide quoted text').click()
      frameHeight().should('eq', folded)
    })
  })

  it('opens an image in the viewer without following its link', () => {
    openConversation(formattedConversation)
    emailBody(`Picture ${stamp}`).find('img').click()
    cy.get('.vel-modal img').should('have.attr', 'src', imageUrl)
    cy.url().should('include', `/conversation/${formattedConversation}`)
  })

  it('keeps hostile emails away from the page', () => {
    cy.intercept('https://attacker.invalid/**', cy.spy().as('leak'))
    openConversation(hostileConversation)
    cy.incomingEmail(lastText).find('iframe').should('be.visible')
    cy.get('[data-message-uuid] iframe').should('have.length', Object.keys(hostile).length + 1)
    pageIsIntact()
    cy.get('@leak').should('not.have.been.called')
  })

  it('keeps a hostile email inside its own bubble', () => {
    openConversation(hostileConversation)
    cy.incomingEmail(`coversPage ${stamp}`).find('.message-bubble').scrollIntoView()
    cy.incomingEmail(`coversPage ${stamp}`).find('.message-bubble').then(($bubble) => {
      const bubble = $bubble[0]
      const doc = bubble.ownerDocument
      const { left, right, top, bottom } = bubble.getBoundingClientRect()
      const covered = []
      for (let x = 10; x < 1440; x += 60) {
        for (let y = 10; y < 900; y += 45) {
          const inside = x >= left && x <= right && y >= top && y <= bottom
          if (!inside && bubble.contains(doc.elementFromPoint(x, y))) covered.push(`${x},${y}`)
        }
      }
      expect(covered, 'points outside the bubble covered by the email').to.deep.eq([])
    })
  })

  it('runs no script even when the sanitizer is bypassed', () => {
    openConversation(hostileConversation)
    cy.incomingEmail(lastText).find('iframe').then(($frame) => {
      const sandbox = $frame.attr('sandbox').split(' ')
      expect(sandbox).to.have.members(['allow-same-origin', 'allow-popups', 'allow-popups-to-escape-sandbox'])
      const doc = $frame[0].contentDocument
      doc.body.innerHTML = Object.values(hostile).join('')
      doc.body.append(Object.assign(doc.createElement('script'), { textContent: runScript }))
    })
    // eslint-disable-next-line cypress/no-unnecessary-waiting -- a script that does not run has no event to wait for
    cy.wait(500)
    pageIsIntact()
  })
})
