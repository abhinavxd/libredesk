import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import WhatsAppConversationForm from '@main/features/conversation/WhatsAppConversationForm.vue'

describe('WhatsAppConversationForm', () => {
  const mountContact = (contact) => {
    const pinia = createPinia()
    const i18n = createI18n({ legacy: false, missingWarn: false, fallbackWarn: false })
    cy.mount(WhatsAppConversationForm, {
      props: { initialContact: contact },
      global: {
        plugins: [pinia, i18n],
        config: { globalProperties: { emitter: { emit: cy.stub() } } },
        stubs: {
          ComboBox: true,
          ContactSearchResults: true,
          Select: true,
          SelectAgentCombobox: true,
          SelectTeamCombobox: true,
          WhatsAppTemplatePicker: true
        }
      }
    })
  }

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
