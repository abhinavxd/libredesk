// Every test changes conversations over the API, the way another agent would, while the view stays open in the browser.
describe('Conversations leaving a view', () => {
  const stamp = Date.now()
  const PAGE_SIZE = 25
  const smtpHost = Cypress.env('SMTP_HOST') || '127.0.0.1'
  const smtpPort = Number(Cypress.env('SMTP_PORT') || 1025)

  const agents = {}
  const teams = {}
  const statuses = {}
  const priorities = {}
  const inboxes = {}
  const views = []
  const tagName = `view-live-${stamp}`
  let tagId

  // Leaves the view, stays after an unrelated change, and is never touched.
  let leaving, edited, untouched

  const rule = (field, operator, value) => ({ model: 'conversations', field, operator, value: String(value ?? '') })

  const createInbox = (key) =>
    cy.api('POST', '/api/v1/inboxes', {
      name: `View Live ${key} ${stamp}`,
      channel: 'email',
      enabled: true,
      from: `View Live <view-live-${key}+${stamp}@cypress.test>`,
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
      inboxes[key] = body.data.id
    })

  const createConversation = (inboxKey, name) =>
    cy
      .api('POST', '/api/v1/conversations', {
        inbox_id: inboxes[inboxKey],
        contact_email: `view-live-${inboxKey}-${name}-${stamp}@example.com`.toLowerCase(),
        first_name: name,
        last_name: `${stamp}`,
        subject: `View live ${name} ${stamp}`,
        content: '<p>Please help.</p>',
        initiator: 'contact'
      })
      .its('body.data.uuid')

  const change = (uuid, { status, priority, agent, team, tags }) => {
    const url = `/api/v1/conversations/${uuid}`
    // Changing the team removes the assigned agent, so the team goes first.
    if (team) cy.api('PUT', `${url}/assignee/team`, { assignee_id: teams[team] })
    if (agent !== undefined) {
      if (agent) cy.api('PUT', `${url}/assignee/user`, { assignee_id: agents[agent] })
      else cy.api('PUT', `${url}/assignee/user/remove`)
    }
    if (status) cy.api('PUT', `${url}/status`, { status })
    if (priority) cy.api('PUT', `${url}/priority`, { priority })
    if (tags) cy.api('POST', `${url}/tags`, { tags })
  }

  // The inbox condition keeps other conversations out. The browser cannot check it, so it must never hide a row.
  const openView = (inboxKey, rules, { shared = false } = {}) => {
    const body = {
      name: `View live ${views.length} ${stamp}`,
      filters: { logic: 'AND', rules: [rule('inbox_id', 'equals', inboxes[inboxKey]), ...rules] }
    }
    const path = shared ? '/api/v1/shared-views' : '/api/v1/views/me'
    return cy.api('POST', path, shared ? { ...body, visibility: 'all' } : body).then((res) => {
      const id = res.body.data.id
      views.push(`${path}/${id}`)
      cy.intercept('GET', `**/api/v1/views/${id}/conversations*`).as('loadView')
      // The browser needs these to check a view's filters.
      cy.intercept('GET', '**/api/v1/statuses').as('loadStatuses')
      cy.intercept('GET', '**/api/v1/priorities').as('loadPriorities')
      cy.intercept('GET', '**/api/v1/views/me').as('loadViews')
      cy.intercept('GET', '**/api/v1/views/shared').as('loadSharedViews')
      cy.visit(`/inboxes/views/${id}`)
      cy.wait(['@loadView', '@loadStatuses', '@loadPriorities', '@loadViews', '@loadSharedViews'])
      return cy.wrap(id, { log: false })
    })
  }

  // The sidebar of an open conversation also links to conversations. Only list rows have a heading.
  const ROWS = 'a[href*="/conversation/"]:has(h3)'
  const row = (uuid) => cy.get(`a[href*="${uuid}"]:has(h3)`)
  const listedUUIDs = ($rows) => [...$rows].map((el) => el.getAttribute('href').split('/conversation/')[1].split('?')[0])

  // Compares the list and its total with the rows that must be there, so a row dropped by mistake fails the test.
  const expectListed = (uuids) => {
    cy.get(ROWS).should(($rows) => {
      expect(listedUUIDs($rows).sort(), 'listed conversations').to.deep.eq([...uuids].sort())
    })
    cy.get('button > .contents > span.tabular-nums').should('have.text', String(uuids.length))
  }

  const expectServerReturns = (viewID, uuids) =>
    cy.api('GET', `/api/v1/views/${viewID}/conversations?page=1&page_size=100`).then(({ body }) => {
      expect(body.data.results.map((c) => c.uuid).sort(), 'conversations on the server').to.deep.eq([...uuids].sort())
    })

  const expectLoads = (count) => cy.get('@loadView.all').should('have.length', count)

  // Coming back to the tab starts the same refresh that runs every two minutes.
  const refreshInBackground = () => {
    for (const state of ['hidden', 'visible']) {
      cy.document().then((doc) => {
        Object.defineProperty(doc, 'visibilityState', { configurable: true, get: () => state })
        doc.dispatchEvent(new Event('visibilitychange'))
      })
    }
    cy.wait('@loadView').its('response.statusCode').should('eq', 200)
  }

  before(() => {
    cy.login()
    cy.api('GET', '/api/v1/statuses').then(({ body }) => {
      for (const { id, name } of body.data) statuses[name] = id
    })
    cy.api('GET', '/api/v1/priorities').then(({ body }) => {
      for (const { id, name } of body.data) priorities[name] = id
    })
    for (const key of ['One', 'Two']) {
      cy.api('POST', '/api/v1/agents', {
        first_name: 'Viewlive',
        last_name: `${key}${stamp}`,
        email: `view-live-${key}-${stamp}@example.com`.toLowerCase(),
        roles: ['Agent'],
        enabled: true,
        send_welcome_email: false
      }).then(({ body }) => {
        agents[key] = body.data.id
      })
      cy.api('POST', '/api/v1/teams', {
        name: `View Live ${key} ${stamp}`,
        emoji: '🐝',
        conversation_assignment_type: 'Manual',
        timezone: 'UTC'
      }).then(({ body }) => {
        teams[key] = body.data.id
      })
    }
    cy.api('POST', '/api/v1/tags', { name: tagName }).then(({ body }) => {
      tagId = body.data.id
    })
    createInbox('few')
    createInbox('many')
    cy.then(() => {
      createConversation('few', 'Leaving').then((uuid) => { leaving = uuid })
      createConversation('few', 'Edited').then((uuid) => { edited = uuid })
      createConversation('few', 'Untouched').then((uuid) => { untouched = uuid })
    })
  })

  // Conversations have no delete endpoint. A failed cleanup must not hide the real failure.
  after(() => {
    cy.login()
    const drop = (path) => cy.api('DELETE', path, null, { failOnStatusCode: false })
    views.forEach(drop)
    if (tagId) drop(`/api/v1/tags/${tagId}`)
    Object.values(agents).forEach((id) => drop(`/api/v1/agents/${id}`))
    Object.values(teams).forEach((id) => drop(`/api/v1/teams/${id}`))
    Object.values(inboxes).forEach((id) => drop(`/api/v1/inboxes/${id}`))
  })

  beforeEach(() => {
    cy.viewport(1440, 900)
    cy.login()
    cy.then(() => {
      for (const uuid of [leaving, edited, untouched]) {
        change(uuid, { status: 'Open', priority: 'High', agent: 'One', team: 'One', tags: [tagName] })
      }
    })
  })

  const cases = [
    { name: 'status equals', rules: () => [rule('status_id', 'equals', statuses.Open)], leave: { status: 'Resolved' }, back: { status: 'Open' }, edit: { priority: 'Low' } },
    { name: 'status not equals', rules: () => [rule('status_id', 'not equals', statuses.Resolved)], leave: { status: 'Resolved' }, back: { status: 'Open' }, edit: { priority: 'Low' } },
    { name: 'priority equals', rules: () => [rule('priority_id', 'equals', priorities.High)], leave: { priority: 'Low' }, back: { priority: 'High' }, edit: { agent: 'Two' } },
    { name: 'agent equals', rules: () => [rule('assigned_user_id', 'equals', agents.One)], leave: { agent: 'Two' }, back: { agent: 'One' }, edit: { priority: 'Low' } },
    { name: 'agent set', rules: () => [rule('assigned_user_id', 'set')], leave: { agent: null }, back: { agent: 'One' }, edit: { agent: 'Two' } },
    { name: 'team equals, in a shared view', shared: true, rules: () => [rule('assigned_team_id', 'equals', teams.One)], leave: { team: 'Two' }, back: { team: 'One' }, edit: { priority: 'Low' } }
  ]

  for (const { name, shared, rules, leave, back, edit } of cases) {
    it(`removes only the conversation that stopped matching: ${name}`, () => {
      cy.then(() => openView('few', rules(), { shared })).then((viewID) => {
        expectListed([leaving, edited, untouched])

        // Updates arrive in order, so the edited one was already processed when the other one leaves.
        change(edited, edit)
        change(leaving, leave)
        expectListed([edited, untouched])
        expectServerReturns(viewID, [edited, untouched])

        change(leaving, back)
        expectListed([leaving, edited, untouched])
        expectServerReturns(viewID, [leaving, edited, untouched])
        expectLoads(1)
      })
    })
  }

  it('keeps a conversation that still matches the other side of an OR', () => {
    change(leaving, { priority: 'Low' })
    cy.then(() =>
      openView('few', [
        { logic: 'OR', rules: [rule('status_id', 'equals', statuses.Open), rule('priority_id', 'equals', priorities.High)] }
      ])
    ).then((viewID) => {
      expectListed([leaving, edited, untouched])

      change(edited, { status: 'Resolved' })
      change(leaving, { status: 'Resolved' })
      expectListed([edited, untouched])
      expectServerReturns(viewID, [edited, untouched])
      expectLoads(1)
    })
  })

  it('leaves conditions the browser cannot check to the background refresh', () => {
    change(leaving, { tags: [] })
    cy.then(() =>
      openView('few', [
        { logic: 'OR', rules: [rule('status_id', 'equals', statuses.Open), rule('tags', 'contains', JSON.stringify([tagId]))] }
      ])
    ).then((viewID) => {
      expectListed([leaving, edited, untouched])

      // Only one of these still has the tag. The priority changes last, so seeing it means the status update arrived too.
      for (const uuid of [edited, leaving]) {
        change(uuid, { status: 'Resolved', priority: 'Low' })
        row(uuid).find('[aria-label*="Low"]').should('exist')
      }
      expectListed([leaving, edited, untouched])
      expectLoads(1)

      refreshInBackground()
      expectListed([edited, untouched])
      expectServerReturns(viewID, [edited, untouched])
    })
  })

  it('updates the open conversation after it leaves the view', () => {
    const statusBadge = () => cy.get('span.bg-primary.rounded-md')

    cy.then(() => openView('few', [rule('status_id', 'equals', statuses.Open)])).then(() => {
      row(leaving).click()
      cy.location('pathname').should('include', leaving)

      statusBadge().click()
      cy.contains('[role="menuitem"]', 'Resolved').click()
      expectListed([edited, untouched])
      cy.location('pathname').should('include', leaving)
      statusBadge().should('contain.text', 'Resolved')

      change(leaving, { status: 'Open' })
      expectListed([leaving, edited, untouched])
      statusBadge().should('contain.text', 'Open')
    })
  })

  it('keeps every other conversation when more than one page is loaded', () => {
    const uuids = []
    for (let i = 1; i <= PAGE_SIZE + 3; i++) {
      createConversation('many', `Many${i}`).then((uuid) => uuids.push(uuid))
    }
    cy.then(() => openView('many', [rule('status_id', 'equals', statuses.Open)])).then((viewID) => {
      cy.get(ROWS).should('have.length', PAGE_SIZE)
      cy.contains('button', 'Load more').click()
      cy.wait('@loadView')
      expectListed(uuids)

      // One conversation from each page.
      cy.get(ROWS).then(($rows) => {
        const listed = listedUUIDs($rows)
        const gone = [listed[0], listed[listed.length - 1]]
        const remaining = uuids.filter((uuid) => !gone.includes(uuid))

        gone.forEach((uuid) => change(uuid, { status: 'Resolved' }))
        expectListed(remaining)

        refreshInBackground()
        expectListed(remaining)
        expectServerReturns(viewID, remaining)
      })
    })
  })
})
