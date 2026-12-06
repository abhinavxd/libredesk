// Helpers for the WhatsApp cost report.

// Meta pricing categories with a translated name. Others are shown as Meta sends them.
export const KNOWN_CATEGORIES = [
  'marketing',
  'marketing_lite',
  'utility',
  'authentication',
  'authentication_international',
  'service',
  'referral_conversion'
]

// The categories an admin sets a rate for.
export const RATE_FIELDS = ['marketing', 'utility', 'authentication', 'service']

export const categoryLabelKey = (category) =>
  KNOWN_CATEGORIES.includes(category) ? `report.whatsappCosts.category.${category}` : ''

// formatCost shows an amount in the report's currency. Per-message rates are fractions of a cent,
// so small amounts keep up to four decimals.
export function formatCost(amount, currency, locale) {
  const value = Number(amount) || 0
  const digits = value !== 0 && Math.abs(value) < 1 ? 4 : 2
  try {
    return new Intl.NumberFormat(locale || undefined, {
      style: 'currency',
      currency: currency || 'USD',
      minimumFractionDigits: 2,
      maximumFractionDigits: digits
    }).format(value)
  } catch {
    return `${value.toFixed(digits)} ${currency || ''}`.trim()
  }
}

// dayBars sizes each day's bar against the busiest day, by cost when there is one, else by billed messages.
export function dayBars(days) {
  const list = days || []
  const byCost = list.some((d) => d.cost > 0)
  const value = (d) => (byCost ? d.cost : d.billable)
  const max = Math.max(0, ...list.map(value))
  return list.map((d) => ({ ...d, percent: max > 0 ? Math.round((value(d) / max) * 100) : 0 }))
}

// validateRates returns the field that is wrong, or '' when the rates can be saved.
export function validateRates(rates) {
  if (!/^[A-Za-z]{3}$/.test(String(rates?.currency || '').trim())) return 'currency'
  for (const field of RATE_FIELDS) {
    const v = Number(rates?.[field])
    if (rates?.[field] === '' || rates?.[field] === null || !Number.isFinite(v) || v < 0 || v > 100) return field
  }
  return ''
}

// normalizeRates turns the form into what the API takes.
export function normalizeRates(rates) {
  const out = { currency: String(rates.currency || '').trim().toUpperCase() }
  for (const field of RATE_FIELDS) out[field] = Number(rates[field]) || 0
  return out
}

// chatLinkURL builds the wa.me link, with the text the chat opens with when there is one.
export function chatLinkURL(phone, text) {
  const digits = String(phone || '').replace(/\D/g, '')
  if (!digits) return ''
  const message = String(text || '').trim()
  return message ? `https://wa.me/${digits}?text=${encodeURIComponent(message)}` : `https://wa.me/${digits}`
}
