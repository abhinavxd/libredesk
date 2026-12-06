import { describe, expect, it } from 'vitest'
import { categoryLabelKey, chatLinkURL, dayBars, formatCost, normalizeRates, validateRates } from './whatsappCosts.js'

describe('whatsappCosts', () => {
  it('names known categories only', () => {
    expect(categoryLabelKey('marketing_lite')).toBe('report.whatsappCosts.category.marketing_lite')
    expect(categoryLabelKey('something_new')).toBe('')
  })

  it('keeps fractions of a cent', () => {
    expect(formatCost(0.0509, 'USD', 'en-US')).toBe('$0.0509')
    expect(formatCost(12.5, 'USD', 'en-US')).toBe('$12.50')
    expect(formatCost(0, 'EUR', 'en-US')).toBe('€0.00')
    expect(formatCost(1, 'NOPE', 'en-US')).toContain('1')
  })

  it('sizes day bars by cost, or by billed messages when nothing has a price', () => {
    expect(dayBars([{ cost: 1, billable: 9 }, { cost: 4, billable: 1 }]).map((d) => d.percent)).toEqual([25, 100])
    expect(dayBars([{ cost: 0, billable: 2 }, { cost: 0, billable: 4 }]).map((d) => d.percent)).toEqual([50, 100])
    expect(dayBars([{ cost: 0, billable: 0 }])[0].percent).toBe(0)
    expect(dayBars(null)).toEqual([])
  })

  it('validates rates', () => {
    const ok = { currency: 'eur', marketing: '0.05', utility: 0, authentication: 0.03, service: 0 }
    expect(validateRates(ok)).toBe('')
    expect(validateRates({ ...ok, currency: 'EURO' })).toBe('currency')
    expect(validateRates({ ...ok, utility: -1 })).toBe('utility')
    expect(validateRates({ ...ok, service: '' })).toBe('service')
    expect(validateRates({ ...ok, marketing: 101 })).toBe('marketing')
    expect(normalizeRates(ok)).toEqual({ currency: 'EUR', marketing: 0.05, utility: 0, authentication: 0.03, service: 0 })
  })

  it('builds wa.me links', () => {
    expect(chatLinkURL('+34 900 000 000', '')).toBe('https://wa.me/34900000000')
    expect(chatLinkURL('34900000000', ' Hola, quiero info & precios ')).toBe(
      'https://wa.me/34900000000?text=Hola%2C%20quiero%20info%20%26%20precios'
    )
    expect(chatLinkURL('', 'x')).toBe('')
  })
})
