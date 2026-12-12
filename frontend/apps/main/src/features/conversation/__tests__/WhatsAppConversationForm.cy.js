import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import WhatsAppConversationForm from '@main/features/conversation/WhatsAppConversationForm.vue'

describe('WhatsAppConversationForm', () => {
  const mountContact = (contact) => {
    const pinia = createPinia()
    pinia.state.value.inbox = {
      inboxes: ['A', 'B', 'C'].map((name, index) => ({
        id: index + 1, name, channel: 'whatsapp', config: { waba_id: name }
      }))
    }
    cy.intercept('GET', '**/whatsapp/templates*', { data: [] })
    cy.intercept('GET', '**/whatsapp/contacts/*/open-conversation*', { data: { exists: false } })
    const i18n = createI18n({ legacy: false, missingWarn: false, fallbackWarn: false })
    cy.mount(WhatsAppConversationForm, {
      props: { initialContact: contact },
      global: {
        plugins: [pinia, i18n],
        config: { globalProperties: { emitter: { emit: cy.stub() } } },
        stubs: {
          ComboBox: true,
          SelectAgentCombobox: true,
          SelectTeamCombobox: true,
          WhatsAppTemplatePicker: true
        }
      }
    })
  }

  const chooseInbox = (name) => {
    cy.get('[role="combobox"]').first().click()
    cy.contains('[role="option"]', name).trigger('keydown', { key: 'Enter' })
  }

  it('shows only addresses available to the selected inbox and rechecks them on switch', () => {
    const alice = {
      id: 44,
      first_name: 'Alice',
      channel_identities: [
        { channel: 'whatsapp', identifier: 'US.A', channel_account_ids: ['A'] },
        { channel: 'whatsapp', identifier: 'US.B', channel_account_ids: ['B'] }
      ]
    }
    const other = {
      id: 45,
      first_name: 'Alison',
      phone_number: '5551234',
      channel_identities: [{ channel: 'whatsapp', identifier: 'US.C', channel_account_ids: ['C'] }]
    }
    cy.intercept('GET', '**/contacts/search*', { data: [alice, other] })
    mountContact(null)
    chooseInbox('B')
    cy.get('input[type="tel"]').type('Ali')
    cy.get('[role="option"]').should('have.length', 1).and('contain', 'US.B').click()
    chooseInbox('A')
    cy.get('input[type="tel"]').should('have.value', 'US.A')
    chooseInbox('C')
    cy.get('input[type="tel"]').should('have.value', '')
    cy.get('input[type="text"]').first().should('have.value', '').and('be.enabled')
  })

  it('starts with the supplied contact selected', () => {
    mountContact({
      id: 42,
      first_name: 'E2E',
      last_name: 'Contact',
      phone_number: '9912345678',
      phone_number_country_code: 'IN'
    })
    cy.get('input[type="tel"]').should('have.value', '9912345678')
    cy.get('input[type="text"]').eq(0).should('have.value', 'E2E').and('be.disabled')
    cy.get('input[type="text"]').eq(1).should('have.value', 'Contact').and('be.disabled')
  })

  it('selects a WhatsApp contact without a phone and clears the selection on edit', () => {
    mountContact({
      id: 43,
      first_name: 'Jane',
      channel_identities: [{ channel: 'whatsapp', identifier: 'US.123' }]
    })
    cy.get('input[type="tel"]').should('have.value', 'US.123')
    cy.get('input[type="text"]').first().should('have.value', 'Jane').and('be.disabled')
    cy.get('input[type="tel"]').clear()
    cy.get('input[type="text"]').first().should('have.value', '').and('be.enabled')
  })
})
