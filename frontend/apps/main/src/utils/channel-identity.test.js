import { describe, it, expect } from 'vitest'
import { formatChannelIdentity } from './channel-identity.js'

describe('formatChannelIdentity', () => {
  it('shows each channel identity the way agents know it', () => {
    expect(formatChannelIdentity({ channel: 'whatsapp', identifier: '34600000000' })).toBe('+34600000000')
    expect(formatChannelIdentity({ channel: 'api', identifier: '5:cust:42' })).toBe('cust:42')
    expect(formatChannelIdentity({ channel: 'telegram', identifier: '123' })).toBe('123')
    expect(formatChannelIdentity(null)).toBe('')
  })
})
