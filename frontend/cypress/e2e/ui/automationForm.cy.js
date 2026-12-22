// The first runner keeps the shared rule lifecycle together. The others split the saved conditions.
const shard = Number(Cypress.env('AUTOMATION_SHARD') ?? 1)
const shardCount = Number(Cypress.env('AUTOMATION_SHARDS') ?? 1)
if (!Number.isInteger(shard) || !Number.isInteger(shardCount) || shard < 1 || shard > shardCount) {
  throw new Error(`Invalid automation shard ${shard} of ${shardCount}`)
}

const describeOnFirstShard = (title, tests) => {
  if (shard === 1) describe(title, tests)
}

const itOnFirstShard = (title, test) => {
  if (shard === 1) it(title, test)
}

const stamp = Date.now()
const ruleName = `Cypress Rule ${stamp}`
const renamedRule = `Cypress Rule ${stamp} edited`
const ruleDescription = `Rule from the automation form spec ${stamp}`
const conditionValue = `cypress subject ${stamp}`
const noteBody = `Private note from the automation form spec ${stamp}`
const newPath = '/admin/automations/new'
const listPath = '/admin/automations'

// Condition and action rows are not vee-validate fields, so they have no name attribute.
const conditionRows = () => cy.get('[data-cy="automation-condition"]')
const actionRows = () => cy.get('div.flex.items-start.justify-between.gap-5')

const pickOption = (trigger, optionText) => {
  cy.contains('button[role="combobox"]', trigger).click()
  cy.contains('[role="option"]', optionText).click()
}

const openRule = (id) => {
  cy.intercept('GET', `**/api/v1/automations/rules/${id}`).as('readRule')
  cy.visit(`${listPath}/${id}/edit`)
  return cy.wait('@readRule').its('response.body.data')
}

const pickType = (label) => {
  cy.get('select[name="type"]').siblings('button[role="combobox"]').click()
  cy.contains('[role="option"]', label).click()
  cy.get('[role="option"]').should('not.exist')
}

const openFieldList = () => conditionRows().eq(0).find('button[role="combobox"]').eq(0).click()

const closeList = () => {
  cy.get('[role="listbox"]').type('{esc}')
  cy.get('[role="option"]').should('not.exist')
}

const switchField = (label) => {
  openFieldList()
  cy.contains('[role="option"]', label).click()
  cy.get('[role="option"]').should('not.exist')
}

const caseSensitiveBox = () => conditionRows().eq(0).parent().find('button[role="checkbox"]')

const addPrivateNoteAction = () => {
  cy.contains('button', 'Add action').click()
  pickOption('Select action', 'Add private note')
  cy.get('.tiptap.ProseMirror').click()
  cy.get('.tiptap.ProseMirror').type(noteBody)
}

describeOnFirstShard('Automation form', () => {
  let ruleId

  beforeEach(() => {
    cy.viewport(1280, 900)
    cy.login()
  })

  it('creates a rule with a condition and an action', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)

    cy.get('input[name="name"]').type(ruleName)
    cy.get('input[name="description"]').type(ruleDescription)
    cy.get('select[name="type"]').siblings('button[role="combobox"]').click()
    cy.contains('[role="option"]', 'New conversation').click()

    cy.contains('button', 'Add condition').first().click()
    conditionRows().should('have.length', 1)
    pickOption('Select field', 'Subject')
    pickOption('Select operator', /^equals$/)
    conditionRows().eq(0).find('input[type="text"]').type(conditionValue)

    cy.contains('button', 'Add action').click()
    actionRows().should('have.length', 1)
    pickOption('Select action', 'Add private note')
    cy.get('.tiptap.ProseMirror').click().type(noteBody)

    cy.get('button[type="submit"]').click()
    cy.wait('@createRule').then(({ response }) => {
      expect(response.statusCode).to.eq(200)
      ruleId = response.body.data.id
    })

    cy.location('pathname').should('eq', listPath)
    cy.contains(ruleName).should('exist')
  })

  it('loads the saved condition and action back into the edit form', () => {
    expect(ruleId, 'rule from the create step').to.be.a('number')

    openRule(ruleId)

    cy.get('input[name="name"]').should('have.value', ruleName)
    cy.get('input[name="description"]').should('have.value', ruleDescription)
    cy.get('select[name="type"]').should('have.value', 'new_conversation')

    conditionRows().should('have.length', 1)
    conditionRows().eq(0).find('button[role="combobox"]').eq(0).should('contain.text', 'Subject')
    conditionRows().eq(0).find('button[role="combobox"]').eq(1).should('contain.text', 'equals')
    conditionRows().eq(0).find('input[type="text"]').should('have.value', conditionValue)

    actionRows().should('have.length', 1)
    actionRows().eq(0).find('button[role="combobox"]').should('contain.text', 'Add private note')
    cy.get('.tiptap.ProseMirror').should('contain.text', noteBody)
  })

  it('adds and removes a condition row without submitting the form', () => {
    cy.intercept('PUT', `**/api/v1/automations/rules/${ruleId}`).as('updateRule')

    openRule(ruleId)
    conditionRows().should('have.length', 1)

    cy.contains('button', 'Add condition').first().click()
    conditionRows().should('have.length', 2)

    conditionRows().eq(1).find('button[aria-label="Close"]').click()
    cy.get('@updateRule.all').should('have.length', 0)

    conditionRows().should('have.length', 1)
    conditionRows().eq(0).find('input[type="text"]').should('have.value', conditionValue)
    cy.location('pathname').should('eq', `${listPath}/${ruleId}/edit`)
  })

  it('persists a changed name', () => {
    cy.intercept('PUT', `**/api/v1/automations/rules/${ruleId}`).as('updateRule')

    openRule(ruleId)
    cy.get('input[name="name"]').should('have.value', ruleName).clear().type(renamedRule)
    cy.get('button[type="submit"]').click()
    cy.wait('@updateRule').its('response.statusCode').should('eq', 200)

    openRule(ruleId)
    cy.get('input[name="name"]').should('have.value', renamedRule)
    conditionRows().eq(0).find('input[type="text"]').should('have.value', conditionValue)
  })

  it('rejects a submit with no name', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)
    cy.get('button[type="submit"]').click()

    cy.contains(/required/i).should('exist')
    cy.get('input[name="name"]').should('have.attr', 'aria-invalid', 'true')
    cy.get('@createRule.all').should('have.length', 0)
    cy.location('pathname').should('eq', newPath)
  })

  it('rejects a rule with no condition', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)
    cy.get('input[name="name"]').type(`${ruleName} no condition`)
    cy.get('select[name="type"]').siblings('button[role="combobox"]').click()
    cy.contains('[role="option"]', 'New conversation').click()
    cy.get('button[type="submit"]').click()

    cy.contains('Please add at least one condition.').should('exist')
    cy.get('@createRule.all').should('have.length', 0)
    cy.location('pathname').should('eq', newPath)
  })

  it('deletes the rule', () => {
    cy.intercept('DELETE', `**/api/v1/automations/rules/${ruleId}`).as('deleteRule')

    cy.visit(listPath)
    cy.contains('div.box', renamedRule).find('button[aria-haspopup="menu"]').click()
    cy.get('[role="menuitem"]').contains('Delete').click()
    cy.get('[role="alertdialog"]').contains('button', 'Delete').click()

    cy.wait('@deleteRule').its('response.statusCode').should('eq', 200)
    cy.contains(renamedRule).should('not.exist')
  })
})

describeOnFirstShard('Automation form case sensitive match', () => {
  const caseRuleName = `Cypress case rule ${stamp}`
  const savedRuleName = `Cypress saved case rule ${stamp}`
  const created = []

  beforeEach(() => {
    cy.viewport(1280, 900)
    cy.login()
  })

  after(() => {
    cy.login()
    created.forEach((id) => {
      cy.api('DELETE', `/api/v1/automations/rules/${id}`, null, { failOnStatusCode: false })
    })
  })

  it('clears the tick when the field changes', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)
    cy.get('input[name="name"]').type(caseRuleName)
    pickType('New conversation')

    cy.contains('button', 'Add condition').first().click()
    pickOption('Select field', 'Subject')
    caseSensitiveBox().click().should('have.attr', 'data-state', 'checked')

    switchField(/^Content$/)
    caseSensitiveBox().should('have.attr', 'data-state', 'unchecked')

    caseSensitiveBox().click().should('have.attr', 'data-state', 'checked')
    switchField(/^Email$/)
    caseSensitiveBox().should('not.exist')

    switchField(/^To email address$/)
    caseSensitiveBox().should('not.exist')

    switchField(/^Subject$/)
    caseSensitiveBox().should('have.attr', 'data-state', 'unchecked')

    caseSensitiveBox().click().should('have.attr', 'data-state', 'checked')
    switchField(/^Email$/)
    pickOption('Select operator', /^equals$/)
    conditionRows().eq(0).find('input[type="text"]').type('Customer@Example.com')
    addPrivateNoteAction()

    cy.get('button[type="submit"]').click()
    cy.wait('@createRule').then(({ request, response }) => {
      expect(response.statusCode).to.eq(200)
      created.push(response.body.data.id)
      const condition = request.body.rules[0].groups[0].rules[0]
      expect(condition.field).to.eq('contact_email')
      expect(condition.case_sensitive_match).to.eq(false)
    })
  })

  it('saves a ticked subject condition as case sensitive', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)
    cy.get('input[name="name"]').type(`${caseRuleName} ticked`)
    pickType('New conversation')

    cy.contains('button', 'Add condition').first().click()
    pickOption('Select field', 'Subject')
    pickOption('Select operator', /^equals$/)
    conditionRows().eq(0).find('input[type="text"]').type('Exact Subject')
    caseSensitiveBox().click()
    caseSensitiveBox().should('have.attr', 'data-state', 'checked')
    addPrivateNoteAction()

    cy.get('button[type="submit"]').click()
    cy.wait('@createRule').then(({ request, response }) => {
      expect(response.statusCode).to.eq(200)
      created.push(response.body.data.id)
      const condition = request.body.rules[0].groups[0].rules[0]
      expect(condition.field).to.eq('subject')
      expect(condition.case_sensitive_match).to.eq(true)
    })
  })

  it('shows a saved tick when editing and clears it on a field change', () => {
    cy.api('POST', '/api/v1/automations/rules', {
      name: savedRuleName,
      description: 'created by the case sensitive spec',
      type: 'new_conversation',
      enabled: false,
      events: [],
      rules: [
        {
          group_operator: 'OR',
          groups: [
            {
              logical_op: 'OR',
              rules: [
                {
                  field: 'subject',
                  field_type: 'conversation',
                  operator: 'equals',
                  value: `Cypress subject ${stamp}`,
                  case_sensitive_match: true
                }
              ]
            },
            { logical_op: 'OR', rules: [] }
          ],
          actions: [{ type: 'send_private_note', value: [noteBody] }]
        }
      ]
    }).then(({ body }) => {
      const id = body.data.id
      created.push(id)
      cy.intercept('PUT', `**/api/v1/automations/rules/${id}`).as('updateRule')

      openRule(id)
      caseSensitiveBox().should('have.attr', 'data-state', 'checked')

      switchField(/^Email$/)
      caseSensitiveBox().should('not.exist')
      switchField(/^Subject$/)
      caseSensitiveBox().should('have.attr', 'data-state', 'unchecked')

      pickOption('Select operator', /^equals$/)
      conditionRows().eq(0).find('input[type="text"]').type(`Cypress subject ${stamp}`)
      cy.get('button[type="submit"]').click()
      cy.wait('@updateRule').then(({ request, response }) => {
        expect(response.statusCode).to.eq(200)
        const condition = request.body.rules[0].groups[0].rules[0]
        expect(condition.field).to.eq('subject')
        expect(condition.case_sensitive_match).to.eq(false)
      })
    })
  })
})

describeOnFirstShard('Automation form To email address field', () => {
  const toRuleName = `Cypress to rule ${stamp}`
  const created = []

  beforeEach(() => {
    cy.viewport(1280, 900)
    cy.login()
  })

  after(() => {
    cy.login()
    created.forEach((id) => {
      cy.api('DELETE', `/api/v1/automations/rules/${id}`, null, { failOnStatusCode: false })
    })
  })

  it('is offered only on new conversation rules', () => {
    cy.visit(newPath)

    pickType('New conversation')
    cy.contains('button', 'Add condition').first().click()
    openFieldList()
    cy.contains('[role="option"]', /^To email address$/).should('exist')
    closeList()

    pickType('Conversation update')
    cy.contains('button', 'Add condition').first().click()
    openFieldList()
    cy.contains('[role="option"]', /^Status$/).should('exist')
    cy.contains('[role="option"]', /^To email address$/).should('not.exist')
    closeList()

    pickType('Time triggers')
    cy.contains('button', 'Add condition').first().click()
    openFieldList()
    cy.contains('[role="option"]', /^Status$/).should('exist')
    cy.contains('[role="option"]', /^To email address$/).should('not.exist')
    closeList()
  })

  it('saves a To email address condition and loads it back', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)
    cy.get('input[name="name"]').type(toRuleName)
    pickType('New conversation')

    cy.contains('button', 'Add condition').first().click()
    pickOption('Select field', 'To email address')
    caseSensitiveBox().should('not.exist')
    pickOption('Select operator', /^equals$/)
    conditionRows().eq(0).find('input[type="text"]').type('sales@example.com')
    addPrivateNoteAction()

    cy.get('button[type="submit"]').click()
    cy.wait('@createRule').then(({ request, response }) => {
      expect(response.statusCode).to.eq(200)
      created.push(response.body.data.id)
      const condition = request.body.rules[0].groups[0].rules[0]
      expect(condition.field).to.eq('to')
      expect(condition.field_type).to.eq('conversation')
      expect(condition.operator).to.eq('equals')
      expect(condition.value).to.eq('sales@example.com')

      cy.location('pathname').should('eq', listPath)
      openRule(response.body.data.id).its('rules.0.groups.0.rules.0').should('deep.equal', condition)
      conditionRows().eq(0).find('button[role="combobox"]').eq(0).should('contain.text', 'To email address')
      conditionRows().eq(0).find('button[role="combobox"]').eq(1).should('contain.text', 'equals')
      conditionRows().eq(0).find('input[type="text"]').should('have.value', 'sales@example.com')
      caseSensitiveBox().should('not.exist')
    })
  })
})

describe('Additional automation conditions and actions', () => {
  const createdRules = []
  const attributes = {}
  let rules, tagId, tagName, inbox, teamId, agentId

  before(() => {
    cy.createLivechatInbox({}, { csat_enabled: true }).then((created) => { inbox = created })
    cy.api('GET', '/api/v1/agents/me').then(({ body }) => { agentId = body.data.id })
    cy.api('POST', '/api/v1/teams', {
      name: `Automation team ${stamp}`, conversation_assignment_type: 'Manual', timezone: 'UTC'
    }).then(({ body }) => { teamId = body.data.id })
    cy.readFile('../internal/automation/testdata/rules.json').then((data) => {
      rules = data
      const tags = rules.tags.rules[0].groups[0].rules[0]
      tagName = `${JSON.parse(tags.value)[0]} ${stamp}`
      tags.value = JSON.stringify([tagName])
      cy.api('POST', '/api/v1/tags', { name: tagName }).then(({ body }) => { tagId = body.data.id })
    })
    for (const [id, scope, name, type] of [
      ['101', 'contact', 'Automation contact flag', 'checkbox'],
      ['102', 'conversation', 'Automation conversation flag', 'checkbox'],
      ['103', 'conversation', 'Automation amount', 'number']
    ]) {
      cy.api('POST', '/api/v1/custom-attributes', {
        name, description: 'Automation test field', applies_to: scope,
        key: `automation_${type === 'number' ? 'amount' : scope}_${stamp}`, data_type: type, values: []
      }).then(({ body }) => { attributes[id] = body.data })
    }
  })

  beforeEach(() => {
    cy.viewport(1280, 900)
    cy.login()
  })

  afterEach(() => {
    createdRules.splice(0).forEach((id) => cy.api('DELETE', `/api/v1/automations/rules/${id}`))
  })

  after(() => {
    cy.login()
    if (teamId) cy.api('DELETE', `/api/v1/teams/${teamId}`)
    if (tagId) cy.api('DELETE', `/api/v1/tags/${tagId}`)
    Object.values(attributes).forEach(({ id }) => cy.api('DELETE', `/api/v1/custom-attributes/${id}`))
  })

  const startRule = (rule, eventLabel) => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')
    cy.visit(newPath)
    cy.get('input[name="name"]').type(`${rule.name} ${stamp}`, { delay: 0 })
    pickType({ new_conversation: 'New conversation', conversation_update: 'Conversation update', time_trigger: 'Time triggers' }[rule.type])
    if (eventLabel) {
      cy.get('input[placeholder="Select events"]').click()
      cy.contains('[role="option"]', eventLabel).click()
      cy.get('body').type('{esc}')
    }
    cy.contains('button', 'Add condition').first().click()
  }

  const addAction = (label) => {
    cy.contains('button', 'Add action').click()
    pickOption('Select action', label)
  }

  const selectAttribute = (name) => {
    actionRows().last().find('button[role="combobox"]').eq(1).click()
    cy.contains('[role="option"]', name).click()
  }

  // Compare the edit form's GET response with the Go fixture using this database's attribute IDs and keys.
  const saveAndReload = (rule, eventLabel) => {
    const expected = Cypress._.cloneDeep(rule.rules)
    const condition = expected[0].groups[0].rules[0]
    if (condition.field_type !== 'conversation') condition.field += `_${stamp}`
    for (const action of expected[0].actions) {
      if (action.type.endsWith('_custom_attribute')) {
        action.value[0] = String(attributes[action.value[0]].id)
      }
    }
    cy.get('button[type="submit"]').click()
    cy.wait('@createRule').then(({ response }) => {
      expect(response.statusCode).to.eq(200)
      const id = response.body.data.id
      createdRules.push(id)
      cy.location('pathname').should('eq', listPath)
      openRule(id).should('deep.include', {
        name: `${rule.name} ${stamp}`, type: rule.type, enabled: true, events: rule.events, rules: expected
      })
      if (eventLabel) cy.contains('form', eventLabel).should('be.visible')
      actionRows().should('have.length', expected[0].actions.length)
    })
  }

  // The automation worker saves its changes after the request that triggered the rule.
  const checkConversation = (uuid, check) => {
    cy.wrap(null, { timeout: 10000, log: false }).should(() => {
      const response = Cypress.$.ajax({ url: `/api/v1/conversations/${uuid}`, async: false })
      check(JSON.parse(response.responseText).data)
    })
  }

  itOnFirstShard('matches a tag containing a comma, changes the subject and clears the tags', () => {
    startRule(rules.tags, 'Tags changed')
    pickOption('Select field', /^Tags$/)
    pickOption('Select operator', /^contains any of$/)
    conditionRows().first().find('input[role="combobox"]').click()
    cy.contains('[role="option"]', tagName).click()
    cy.get('body').type('{esc}')
    addAction('Set subject')
    actionRows().first().find('input').type('Refund requested')
    addAction('Clear tags')
    saveAndReload(rules.tags, 'Tags changed')
    conditionRows().first().should('contain.text', tagName)
    actionRows().first().find('input').should('have.value', 'Refund requested')
    actionRows().last().should('contain.text', 'Clear tags')
    cy.widgetInit(inbox.uuid).then(({ conversationUuid }) => {
      cy.api('POST', `/api/v1/conversations/${conversationUuid}/tags`, { tags: [tagName], action: 'add_tags' })
      checkConversation(conversationUuid, (conversation) => {
        expect(conversation.subject).to.eq('Refund requested')
        expect(conversation.tags).to.deep.eq([])
      })
    })
  })

  itOnFirstShard('moves a false conversation flag to the contact and unassigns the agent', () => {
    const event = 'Conversation custom attributes changed'
    startRule(rules.conversation, event)
    pickOption('Select field', 'Automation conversation flag')
    pickOption('Select operator', /^equals$/)
    conditionRows().first().find('button[role="combobox"]').eq(2).click()
    cy.contains('[role="option"]', /^False$/).click()
    addAction('Set contact custom attribute')
    selectAttribute('Automation contact flag')
    actionRows().last().find('button[role="combobox"]').eq(2).click()
    cy.contains('[role="option"]', /^False$/).click()
    addAction('Remove conversation custom attribute')
    selectAttribute('Automation conversation flag')
    addAction('Unassign agent')
    saveAndReload(rules.conversation, event)
    conditionRows().first().should('contain.text', 'Automation conversation flag').and('contain.text', 'False')
    actionRows().first().should('contain.text', 'Automation contact flag').and('contain.text', 'False')
    cy.widgetInit(inbox.uuid).then(({ conversationUuid }) => {
      const url = `/api/v1/conversations/${conversationUuid}`
      cy.api('PUT', `${url}/assignee/user`, { assignee_id: agentId })
      cy.api('GET', url).its('body.data.assigned_user_id').should('eq', agentId)
      cy.api('PUT', `${url}/custom-attributes`, { [attributes[102].key]: false })
      checkConversation(conversationUuid, (conversation) => {
        expect(conversation.assigned_user_id).to.eq(null)
        expect(conversation.contact.custom_attributes[attributes[101].key]).to.eq(false)
        expect(conversation.custom_attributes).not.to.have.property(attributes[102].key)
      })
    })
  })

  itOnFirstShard('sets the amount to zero, removes the contact flag and unassigns the team', () => {
    const event = 'Contact custom attributes changed'
    startRule(rules.contact, event)
    pickOption('Select field', 'Automation contact flag')
    pickOption('Select operator', /^equals$/)
    conditionRows().first().find('button[role="combobox"]').eq(2).click()
    cy.contains('[role="option"]', /^False$/).click()
    addAction('Set conversation custom attribute')
    selectAttribute('Automation amount')
    actionRows().last().find('input[type="number"]').type('0')
    addAction('Remove contact custom attribute')
    selectAttribute('Automation contact flag')
    addAction('Unassign team')
    saveAndReload(rules.contact, event)
    actionRows().first().find('input[type="number"]').should('have.value', '0')
    cy.widgetInit(inbox.uuid).then(({ conversationUuid }) => {
      const url = `/api/v1/conversations/${conversationUuid}`
      cy.api('PUT', `${url}/assignee/team`, { assignee_id: teamId })
      cy.api('GET', url).its('body.data.assigned_team_id').should('eq', teamId)
      cy.api('PUT', `${url}/contacts/custom-attributes`, { [attributes[101].key]: false })
      checkConversation(conversationUuid, (conversation) => {
        expect(conversation.assigned_team_id).to.eq(null)
        expect(conversation.custom_attributes[attributes[103].key]).to.eq(0)
        expect(conversation.contact.custom_attributes).not.to.have.property(attributes[101].key)
      })
    })
  })

  itOnFirstShard('changes the subject when submitted CSAT feedback contains help', () => {
    const event = 'CSAT submitted'
    startRule(rules.csat, event)
    pickOption('Select field', 'CSAT feedback')
    pickOption('Select operator', /^contains any of$/)
    conditionRows().first().find('input').type('help{enter}')
    addAction('Set subject')
    actionRows().first().find('input').type('Customer needs help')
    saveAndReload(rules.csat, event)
    conditionRows().first().should('contain.text', 'help')
    cy.widgetInit(inbox.uuid).then(({ conversationUuid, sessionToken }) => {
      cy.api('PUT', `/api/v1/conversations/${conversationUuid}/status`, { status: 'Resolved' })
      cy.widgetApi('GET', `/api/v1/widget/chat/conversations/${conversationUuid}`, sessionToken, inbox.uuid)
        .then(({ body }) => {
          const survey = body.data.messages.find((message) => message.meta?.is_csat)
          expect(survey?.meta.csat_uuid).to.be.a('string')
          cy.request('POST', `/api/v1/csat/${survey.meta.csat_uuid}/response`, { rating: 0, feedback: 'Need help' })
        })
      checkConversation(conversationUuid, (conversation) => {
        expect(conversation.subject).to.eq('Customer needs help')
      })
    })
  })

  itOnFirstShard('rejects an invalid waiting time, then saves minutes and a decimal action value', () => {
    startRule(rules.waiting)
    pickOption('Select field', 'Time waiting for an agent reply')
    pickOption('Select operator', /^greater than$/)
    conditionRows().first().find('input[type="text"]').type('soon')
    addAction('Set conversation custom attribute')
    selectAttribute('Automation amount')
    actionRows().first().find('input[type="number"]').type('1.5')
    cy.get('button[type="submit"]').click()
    cy.contains('Invalid duration format').should('be.visible')
    conditionRows().first().find('input[type="text"]').clear().type('30m')
    saveAndReload(rules.waiting)
    conditionRows().first().find('input[type="text"]').should('have.value', '30m')
    actionRows().first().find('input[type="number"]').should('have.value', '1.5')
  })

  itOnFirstShard('shows hours saved by older rules as durations', () => {
    const rule = Cypress._.cloneDeep(rules.waiting)
    rule.name = `Old waiting rule ${stamp}`
    rule.enabled = true
    rule.rules[0].groups[0].rules[0].value = '1.5'
    rule.rules[0].actions = [{ type: 'clear_tags', value: [] }]
    cy.api('POST', '/api/v1/automations/rules', rule).then(({ body }) => {
      const { id } = body.data
      createdRules.push(id)
      openRule(id)
      conditionRows().first().find('input[type="text"]').should('have.value', '1h30m')
      cy.intercept('PUT', `**/api/v1/automations/rules/${id}`).as('updateRule')
      cy.get('button[type="submit"]').click()
      cy.wait('@updateRule').its('request.body.rules.0.groups.0.rules.0.value').should('eq', '1h30m')
    })
  })

  if (shardCount > 1 && shard === 1) return

  const common = [
    { field: 'contact_email', label: 'Email', value: 'customer@example.com' },
    { field: 'content', label: 'Content', value: 'Refund requested' },
    { field: 'subject', label: 'Subject', value: 'Billing question' },
    { field: 'status', label: 'Status', lookup: 'status' },
    { field: 'priority', label: 'Priority', lookup: 'priority' },
    { field: 'assigned_team', label: 'Assign team', lookup: 'team' },
    { field: 'assigned_user', label: 'Assign agent', lookup: 'agent' },
    { field: 'inbox', label: 'Inbox', lookup: 'inbox' },
    { field: 'channel', label: 'Channel', option: 'WhatsApp' },
    { field: 'tags', label: 'Tags' },
    { field: 'status_category', label: 'Status category', option: 'Open' },
    { field: 'contact_country', label: 'Country', option: 'Japan' },
    { field: 'contact_external_id', label: 'Contact external ID' },
    { field: 'contact_phone', label: 'Phone number' },
    { field: 'contact_type', label: 'Contact type', option: 'Contact' },
    { field: 'within_business_hours', label: 'Within business hours', option: 'False' }
  ]

  const updateAndTime = [
    { field: 'hours_since_created', label: 'Time since created', value: '1h30m' },
    { field: 'hours_since_first_reply', label: 'Time since first reply', value: '3h' },
    { field: 'hours_since_last_reply', label: 'Time since last reply', value: '2h' },
    { field: 'hours_since_resolved', label: 'Time since resolved', value: '24h' },
    { field: 'hours_since_last_resolved', label: 'Time since last resolved', value: '4h' },
    { field: 'hours_waiting', label: 'Time waiting for an agent reply' },
    { field: 'hours_since_last_message', label: 'Time since last public message' },
    { field: 'hours_since_last_incoming', label: 'Time since last customer message' },
    { field: 'hours_since_last_activity', label: 'Time since last activity' },
    { field: 'last_message_sender', label: 'Last public message by', option: 'Contact' },
    { field: 'sla_policy', label: 'SLA policy', lookup: 'sla' },
    { field: 'sla_breached', label: 'SLA breached', option: 'True' },
    { field: 'hours_until_sla_deadline', label: 'Time until next SLA deadline' },
    { field: 'csat_rating', label: 'CSAT rating' },
    { field: 'csat_feedback', label: 'CSAT feedback' }
  ]

  const updateOnly = [
    { field: 'previous_status', label: 'Previous status', lookup: 'status' },
    { field: 'previous_priority', label: 'Previous priority', lookup: 'priority' },
    { field: 'previous_assigned_team', label: 'Previous assigned team', lookup: 'team' },
    { field: 'previous_assigned_user', label: 'Previous assigned user', lookup: 'agent' }
  ]

  const custom = ['contact', 'conversation'].flatMap((scope) => [
    { type: 'text', value: 'Billing' },
    { type: 'number', value: '1.5' },
    { type: 'checkbox', value: 'false', option: 'False' },
    { type: 'date', value: '2026-10-25' },
    { type: 'link', value: 'https://example.com/help' },
    { type: 'list', value: 'Premium', option: 'Premium' }
  ].map((item) => ({
    ...item, scope, field: `automation_${item.type}`, label: `Test ${scope} ${item.type}`
  })))

  describe('Saved conditions', () => {
    const lookups = {}
    let samples

    before(() => {
      cy.login()
      cy.readFile('../internal/automation/testdata/conditions.json').then((data) => {
        samples = Cypress._.keyBy(data, 'field')
      })
      lookups.inbox = { id: inbox.id, name: inbox.payload.name }
      lookups.team = { id: teamId, name: `Automation team ${stamp}` }
      cy.api('GET', '/api/v1/statuses').then(({ body }) => {
        lookups.status = body.data.find((status) => status.name === 'Open')
      })
      cy.api('GET', '/api/v1/priorities').then(({ body }) => {
        lookups.priority = body.data.find((priority) => priority.name === 'High')
      })
      cy.api('POST', '/api/v1/agents', {
        first_name: `Automation${stamp}`, last_name: 'Agent', email: `automation${stamp}@example.com`,
        enabled: true, roles: ['Agent'], send_welcome_email: false
      }).then(({ body }) => {
        lookups.agent = { id: body.data.id, name: `${body.data.first_name} ${body.data.last_name}` }
      })
      cy.api('POST', '/api/v1/sla', {
        name: `Automation SLA ${stamp}`, first_response_time: '30m', resolution_time: '2h'
      }).then(({ body }) => { lookups.sla = body.data })
      for (const { field, scope, label, type } of custom) {
        cy.api('POST', '/api/v1/custom-attributes', {
          name: label, description: 'Automation condition', applies_to: scope,
          key: `${field}_${stamp}`, data_type: type, values: type === 'list' ? ['Standard', 'Premium'] : []
        }).then(({ body }) => { attributes[body.data.name] = body.data })
      }
    })

    after(() => {
      cy.login()
      if (lookups.agent) cy.api('DELETE', `/api/v1/agents/${lookups.agent.id}`)
      if (lookups.sla) cy.api('DELETE', `/api/v1/sla/${lookups.sla.id}`)
    })

    // Each case submits one condition so another field cannot hide a missing or malformed value.
    let conditionIndex = 0
    for (const [type, fields] of [
      ['new_conversation', [...common, ...custom]],
      ['conversation_update', [...common, ...updateAndTime, ...updateOnly, ...custom]],
      ['time_trigger', [...common, ...updateAndTime, ...custom]]
    ]) {
      for (const item of fields) {
        // Dedicated cases already save and execute these combinations.
        if (type === 'conversation_update' && ['tags', 'csat_feedback'].includes(item.field)) continue
        if (type === 'time_trigger' && item.field === 'hours_waiting') continue

        // Assign the remaining cases in order, starting with runner 2.
        if (shardCount > 1 && 2 + conditionIndex++ % (shardCount - 1) !== shard) continue

        it(`${type} saves and reloads ${item.label}`, () => {
          const { field, label, scope } = item
          const lookup = lookups[item.lookup]
          const option = lookup?.name ?? item.option
          const operator = field === 'tags' ? 'contains' : samples[field]?.operator ?? 'equals'
          const operatorText = operator === 'contains' ? 'contains any of' : operator
          const value = field === 'tags' ? JSON.stringify([tagName])
            : lookup ? String(lookup.id) : samples[field]?.value ?? item.value
          const event = type === 'conversation_update' ? 'Status change' : undefined
          const rule = {
            name: `${type} ${label}`, type, events: event ? ['conversation.status.change'] : [],
            rules: [{
              group_operator: 'OR',
              groups: [
                { logical_op: 'OR', rules: [{
                  field, field_type: scope ? `${scope}_custom_attribute` : 'conversation',
                  operator, value, case_sensitive_match: false
                }] },
                { logical_op: 'OR', rules: [] }
              ],
              actions: [{ type: 'clear_tags', value: [] }]
            }]
          }
          startRule(rule, event)
          pickOption('Select field', new RegExp(`^${label}$`))
          pickOption('Select operator', new RegExp(`^${operatorText}$`))
          if (field === 'tags') {
            conditionRows().find('input[role="combobox"]').click()
            cy.contains('[role="option"]', tagName).click()
            cy.get('body').type('{esc}')
          } else if (option) {
            conditionRows().find('button[role="combobox"]').eq(2).click()
            cy.contains('[role="option"]', option).click()
          } else {
            conditionRows().find('input').type(operator === 'contains' ? `${value}{enter}` : value, { delay: 0 })
          }
          addAction('Clear tags')
          saveAndReload(rule, event)
          conditionRows().should('have.length', 1)
          conditionRows().find('button[role="combobox"]').eq(0).should('contain.text', label)
          conditionRows().find('button[role="combobox"]').eq(1).should('contain.text', operatorText)
          if (option) {
            conditionRows().find('button[role="combobox"]').eq(2).should('contain.text', option)
          } else if (operator === 'contains') {
            conditionRows().should('contain.text', field === 'tags' ? tagName : value)
          } else {
            conditionRows().find('input').should('have.value', value)
          }
        })
      }
    }
  })
})
