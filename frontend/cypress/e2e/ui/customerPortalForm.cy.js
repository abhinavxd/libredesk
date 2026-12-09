const name = `Portal form ${Date.now()}`
const path = '/admin/customer-portal'
const dialog = () => cy.get('[role="dialog"]')
const openForms = () => {
  cy.visit(path)
  cy.contains('[role="tab"]', 'Ticket forms').click()
}
const editForm = () => {
  openForms()
  cy.contains('button', name).click()
  dialog().should('be.visible')
}
const fieldInput = (suffix) => dialog().find(`input[id$="-${suffix}"]`)

describe('Customer portal forms', () => {
  let id
  let initialSettings

  // The table settles on the next resize delivery after the tab becomes visible.
  Cypress.on('uncaught:exception', (error) => {
    if (error.message.includes('ResizeObserver loop completed with undelivered notifications.')) {
      return false
    }
  })

  before(() => {
    cy.login()
    cy.api('GET', '/api/v1/settings/portal').then(({ body }) => {
      initialSettings = body.data
    })
  })

  beforeEach(() => {
    cy.viewport(1280, 900)
    cy.login()
  })

  after(() => {
    cy.login()
    if (initialSettings) cy.api('PUT', '/api/v1/settings/portal', initialSettings)
    if (id) cy.api('DELETE', `/api/v1/portal-forms/${id}`, null, { failOnStatusCode: false })
  })

  it('keeps an empty form open without writing incomplete data', () => {
    cy.intercept('POST', '**/api/v1/portal-forms').as('create')
    openForms()
    cy.contains('button', 'New ticket form').click()
    dialog().find('button[type="submit"]').click()
    fieldInput('name').should(($input) => {
      expect($input[0].validity.valueMissing).to.eq(true)
    })
    cy.get('@create.all').should('have.length', 0)
    dialog().should('be.visible')
  })

  it('creates choices with Enter without submitting before Create', () => {
    cy.intercept('POST', '**/api/v1/portal-forms').as('create')
    openForms()
    cy.contains('button', 'New ticket form').click()
    fieldInput('name').type(name)
    dialog().contains('button', 'Add field').click()
    fieldInput('label').type('Category')
    dialog().find('button[role="combobox"]').click()
    cy.contains('[role="option"]', /^select$/).click()
    cy.get('[role="option"]').should('not.exist')
    fieldInput('options').type('Account access')
    cy.press(Cypress.Keyboard.Keys.ENTER)
    fieldInput('options').type(' Billing ')
    cy.press(Cypress.Keyboard.Keys.ENTER)
    fieldInput('options').type('Billing ')
    cy.press(Cypress.Keyboard.Keys.ENTER)
    cy.press(Cypress.Keyboard.Keys.ENTER)
    cy.get('@create.all').should('have.length', 0)
    dialog()
      .should('be.visible')
      .and('contain.text', 'Account access')
      .and('contain.text', 'Billing')
    dialog().find('button[role="checkbox"]').click()
    dialog().contains('button', 'Add field').click()
    fieldInput('label').last().type('Order number')
    dialog().find('button[type="submit"]').click()
    cy.wait('@create').then(({ response }) => {
      expect(response.statusCode).to.eq(200)
      id = response.body.data.id
      expect(response.body.data.fields[0]).to.include({ label: 'Category', required: true })
      expect(response.body.data.fields[0].options).to.deep.eq(['Account access', 'Billing'])
      expect(response.body.data.fields[1].label).to.eq('Order number')
    })
    cy.contains('button', name).should('be.visible')
  })

  it('persists reordered fields through the named keyboard controls', () => {
    cy.intercept('PUT', `**/api/v1/portal-forms/${id}`).as('save')
    editForm()
    dialog().find('button[aria-label="Move up"]').last().focus().type('{enter}')
    fieldInput('label').first().should('have.value', 'Order number')
    dialog().find('button[type="submit"]').click()
    cy.wait('@save').its('response.statusCode').should('eq', 200)
    editForm()
    fieldInput('label').first().should('have.value', 'Order number')
    fieldInput('label').last().should('have.value', 'Category')
  })

  it('discards edits when the dialog closes and saves subject settings explicitly', () => {
    editForm()
    fieldInput('name').clear().type('Unsaved name')
    dialog().contains('button', 'Close').click()
    cy.contains('button', name).should('be.visible')
    cy.contains('button', 'Unsaved name').should('not.exist')
    editForm()
    fieldInput('name').should('have.value', name)
    dialog().find('button[role="switch"]').click()
    dialog().find('button[type="submit"]').click()
    cy.api('GET', `/api/v1/portal-forms/${id}`).its('body.data.ask_subject').should('eq', false)
  })

  it('selects the saved form as the portal default', () => {
    cy.intercept('PUT', '**/api/v1/settings/portal').as('saveSettings')
    cy.visit(path)
    cy.contains('label', 'Default ticket form').parent().find('button[role="combobox"]').click()
    cy.contains('[role="option"]', name).click()
    cy.get('[role="option"]').should('not.exist')
    cy.get('form').find('button[type="submit"]').click()
    cy.wait('@saveSettings').its('response.statusCode').should('eq', 200)
    cy.visit(path)
    cy.contains('label', 'Default ticket form').parent().should('contain.text', name)
    cy.api('GET', '/api/v1/settings/portal').then(({ body }) => {
      expect(body.data['portal.form_id']).to.eq(id)
    })
  })

  it('deletes its form through the confirmation dialog', () => {
    cy.intercept('DELETE', `**/api/v1/portal-forms/${id}`).as('delete')
    openForms()
    cy.contains('button', name)
      .closest('[role="row"], tr')
      .find('button[aria-haspopup="menu"]')
      .click()
    cy.contains('[role="menuitem"]', 'Delete').click()
    cy.get('[role="alertdialog"]').contains('button', 'Delete').click()
    cy.wait('@delete').its('response.statusCode').should('eq', 200)
    cy.contains('button', name).should('not.exist')
    id = undefined
  })
})
