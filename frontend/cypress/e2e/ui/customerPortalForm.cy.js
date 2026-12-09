const name = `Portal form ${Date.now()}`
const path = '/admin/customer-portal'
const dialog = () => cy.get('[role="dialog"]')
const openForms = () => {
  cy.visit(path)
  cy.contains('[role="tab"]', 'Ticket forms').click()
}
const fieldInput = (suffix) => dialog().find(`input[id$="-${suffix}"]`)

describe('Customer portal forms', () => {
  let id

  // The table settles on the next resize delivery after the tab becomes visible.
  Cypress.on('uncaught:exception', (error) => {
    if (error.message.includes('ResizeObserver loop completed with undelivered notifications.')) {
      return false
    }
  })

  beforeEach(() => {
    cy.viewport(1280, 900)
    cy.login()
  })

  after(() => {
    cy.login()
    if (id) cy.api('DELETE', `/api/v1/portal-forms/${id}`, null, { failOnStatusCode: false })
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
    dialog().find('button[type="submit"]').click()
    cy.wait('@create').then(({ response }) => {
      expect(response.statusCode).to.eq(200)
      id = response.body.data.id
      expect(response.body.data.fields[0].options).to.deep.eq(['Account access', 'Billing'])
    })
    cy.contains('button', name).click()
    dialog().should('contain.text', 'Account access').and('contain.text', 'Billing')
    fieldInput('options').should('have.value', '')
  })
})
