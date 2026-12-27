// ***********************************************************
// This example support/index.js is processed and
// loaded automatically before your test files.
//
// This is a great place to put global configuration and
// behavior that modifies Cypress.
//
// You can change the location of this file or turn off
// automatically serving support files with the
// 'supportFile' configuration option.
//
// You can read more here:
// https://on.cypress.io/configuration
// ***********************************************************

// Import commands.js using ES2015 syntax:
import './commands'
import './livechat'
import './whatsapp'

Cypress.on('uncaught:exception', (err) => {
  const firstFrame = err.stack?.split('\n').find((line) => /^\s*at /.test(line))
  const isRadixFocusError =
    err.message.includes("reading 'focus'") && firstFrame?.includes('radix')
  // The browser reports this when a resize spills into the next frame. Nothing in the page fails.
  const isResizeNotice = err.message.includes('ResizeObserver loop')
  return !isRadixFocusError && !isResizeNotice
})

// Alternatively you can use CommonJS syntax:
// require('./commands')
