describe('General settings form', () => {
  const stamp = Date.now()
  const siteName = `Cypress Desk ${stamp}`
  const path = '/admin/general'

  // The PUT replaces the whole record, so the restore has to send every key.
  const generalKeys = [
    'app.site_name',
    'app.lang',
    'app.max_file_upload_size',
    'app.favicon_url',
    'app.logo_url',
    'app.root_url',
    'app.allowed_file_upload_extensions',
    'app.timezone',
    'app.business_hours_id',
    'app.show_conversation_subject'
  ]

  let original

  const timezoneField = () =>
    cy.contains('label', /^Timezone$/).parent().find('button[role="combobox"]')

  before(() => {
    cy.login()
    cy.api('GET', '/api/v1/settings/general').then(({ body }) => {
      original = Object.fromEntries(generalKeys.map((key) => [key, body.data[key]]))
      expect(original['app.site_name'], 'captured site name').to.be.a('string')
    })
  })

  after(() => {
    cy.login()
    cy.api('PUT', '/api/v1/settings/general', original)
    cy.api('GET', '/api/v1/settings/general').then(({ body }) => {
      expect(body.data['app.site_name']).to.eq(original['app.site_name'])
    })
  })

  beforeEach(() => {
    cy.viewport(1280, 800)
    cy.login()
  })

  it('loads the stored values into the form', () => {
    cy.visit(path)

    cy.get('input[name="site_name"]').should('have.value', original['app.site_name'])
    cy.get('input[name="root_url"]').should('have.value', original['app.root_url'])
    cy.checkImageURL('Favicon', original['app.favicon_url'])
    timezoneField().should('contain.text', `${original['app.timezone'].replaceAll('_', ' ')} (`)
  })

  it('saves a changed site name and reloads it', () => {
    cy.intercept('PUT', '**/api/v1/settings/general').as('saveGeneral')

    cy.visit(path)
    cy.get('input[name="site_name"]')
      .should('have.value', original['app.site_name'])
      .clear()
      .type(siteName)
    cy.get('button[type="submit"]').click()

    cy.wait('@saveGeneral').its('response.statusCode').should('eq', 200)
    cy.contains('Changes saved').should('exist')

    cy.visit(path)
    cy.get('input[name="site_name"]').should('have.value', siteName)
    cy.api('GET', '/api/v1/settings/general').then(({ body }) => {
      expect(body.data['app.site_name']).to.eq(siteName)
    })
  })

  it('saves a changed timezone and reloads it', () => {
    cy.intercept('PUT', '**/api/v1/settings/general').as('saveGeneral')

    cy.visit(path)
    timezoneField().should('contain.text', `${original['app.timezone'].replaceAll('_', ' ')} (`).click()
    cy.get('[role="option"]').should('have.length.lessThan', 50)
    cy.get('input[role="combobox"]').type('Amsterdam', { delay: 0 }).should('have.value', 'Amsterdam')
    cy.contains('[role="option"]', 'Europe/Amsterdam').click()
    cy.get('[role="option"]').should('not.exist')
    cy.get('button[type="submit"]').click()

    cy.wait('@saveGeneral').its('response.statusCode').should('eq', 200)

    cy.visit(path)
    timezoneField().should('contain.text', 'Europe/Amsterdam')
    cy.api('GET', '/api/v1/settings/general').then(({ body }) => {
      expect(body.data['app.timezone']).to.eq('Europe/Amsterdam')
    })
  })

  it('rejects a malformed root URL', () => {
    cy.intercept('PUT', '**/api/v1/settings/general').as('saveGeneral')

    cy.visit(path)
    cy.get('input[name="root_url"]')
      .should('not.have.value', '')
      .clear()
      .type('definitely not a url')
    cy.get('button[type="submit"]').click()

    cy.contains('Root URL should be a valid URL').should('exist')
    cy.get('@saveGeneral.all').should('have.length', 0)
  })

  it('rejects an empty site name', () => {
    cy.intercept('PUT', '**/api/v1/settings/general').as('saveGeneral')

    cy.visit(path)
    cy.get('input[name="site_name"]').should('not.have.value', '').clear()
    cy.get('button[type="submit"]').click()

    cy.contains('Site name should be at least 1 character').should('exist')
    cy.get('@saveGeneral.all').should('have.length', 0)
  })

  it('keeps a private upload out of the logo field', () => {
    cy.intercept('POST', '**/api/v1/media', { data: { uuid: 'private-logo', private: true } })
    cy.visit(path)
    cy.openImagePicker('Logo')
    cy.get('[role="dialog"] input[type="file"]').selectFile('public/images/logo.png', { force: true })
    cy.get('[role="alert"]').should('contain.text', 'Visitors cannot view this upload')
    cy.contains('[role="dialog"] button', 'Cancel').click()
    cy.checkImageURL('Logo', original['app.logo_url'])
  })

  it('uploads, replaces and removes an image without submitting the form', () => {
    cy.intercept('POST', '**/api/v1/media').as('uploadImage')
    cy.intercept('PUT', '**/api/v1/settings/general').as('saveGeneral')
    cy.visit(path)
    cy.openImagePicker('Logo')
    cy.get('[role="dialog"] input[type="file"]').selectFile({
      contents: Cypress.Buffer.from('iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAAFklEQVR4nGOw6LhLEmIY1TCqYfhqAADrCZ0Q5A00UwAAAABJRU5ErkJggg==', 'base64'),
      fileName: 'logo.png', mimeType: 'image/png'
    }, { force: true })
    cy.wait('@uploadImage').then(({ response }) => {
      expect(response.statusCode).to.eq(200)
      expect(response.body.data.private).to.eq(false)
      const imagePath = `/uploads/${response.body.data.uuid}`
      cy.get('[role="dialog"]').should('not.exist')
      cy.get('img[alt="Logo"]').should('have.attr', 'src', imagePath)
      cy.get('@saveGeneral.all').should('have.length', 0)
      cy.get('button[type="submit"]').click()
      cy.wait('@saveGeneral').its('response.statusCode').should('eq', 200)
      cy.reload()
      cy.get('img[alt="Logo"]').should('have.attr', 'src', imagePath)
      cy.checkImageURL('Logo', imagePath)
      cy.setImageURL('Logo', 'https://example.com/replacement.png')
      cy.checkImageURL('Logo', 'https://example.com/replacement.png')
      cy.contains('label', /^Logo$/).parent().contains('button', 'Remove').click()
      cy.get('button[type="submit"]').click()
      cy.wait('@saveGeneral').its('response.statusCode').should('eq', 200)
      cy.api('GET', '/api/v1/settings/general').then(({ body }) => {
        expect(body.data['app.logo_url']).to.eq('')
      })
    })
  })

  it('validates pasted URLs on submit and leaves the image unchanged on cancel', () => {
    cy.visit(path)
    cy.openImagePicker('Favicon')
    cy.contains('[role="dialog"] [role="tab"]', 'Paste URL').click()
    cy.get('[role="dialog"] input[type="text"]').clear()
    cy.get('[role="dialog"] input[type="text"]').type('invalid')
    cy.get('[role="alert"]').should('not.exist')
    cy.get('[role="dialog"] input[type="text"]').type('{enter}')
    cy.get('[role="alert"]').should('contain.text', 'This image URL is invalid')
    cy.contains('[role="dialog"] button', 'Cancel').click()
    cy.checkImageURL('Favicon', original['app.favicon_url'])
  })

})
