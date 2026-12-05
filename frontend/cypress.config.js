/* eslint-env node */
import { defineConfig } from 'cypress'
import crypto from 'node:crypto'
import { start, control } from './cypress/support/metaMock.mjs'

const metaMockPort = Number(process.env.META_MOCK_PORT) || 9099

// totp returns the authenticator code (RFC 6238: HMAC-SHA1, 6 digits, 30 s steps) for the step
// `offset` steps from now. A code is accepted once, so a second sign-in uses offset 1.
function totp({ secret, offset = 0 }) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  for (const ch of secret.toUpperCase().replace(/=+$/, '')) {
    bits += alphabet.indexOf(ch).toString(2).padStart(5, '0')
  }
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))
  const msg = Buffer.alloc(8)
  const step = Math.floor(Date.now() / 30000) + offset
  msg.writeUInt32BE(Math.floor(step / 2 ** 32), 0)
  msg.writeUInt32BE(step >>> 0, 4)
  const sum = crypto.createHmac('sha1', key).update(msg).digest()
  const off = sum[sum.length - 1] & 0x0f
  return String((sum.readUInt32BE(off) & 0x7fffffff) % 1000000).padStart(6, '0')
}

export default defineConfig({
  e2e: {
    specPattern: 'cypress/e2e/**/*.{cy,spec}.{js,jsx,ts,tsx}',
    baseUrl: 'http://localhost:9000',
    async setupNodeEvents(on) {
      // The app reaches this stand-in Graph API when whatsapp.api_url points at this port.
      await start(metaMockPort)
      on('task', {
        'metaMock:reset': control.reset,
        'metaMock:requests': control.requests,
        'metaMock:failSend': control.failSend,
        'metaMock:failValidate': control.failValidate,
        'metaMock:failHook': control.failHook,
        'metaMock:failTemplateEdit': control.failTemplateEdit,
        'metaMock:failTemplateDelete': control.failTemplateDelete,
        'metaMock:putTemplate': control.putTemplate,
        'metaMock:setTemplateStatus': control.setTemplateStatus,
        'metaMock:putMedia': control.putMedia,
        'metaMock:sign': control.sign,
        totp
      })
    }
  },
  component: {
    specPattern: 'apps/main/src/**/__tests__/*.{cy,spec}.{js,ts,jsx,tsx}',
    devServer: {
      framework: 'vue',
      bundler: 'vite'
    }
  }
})
