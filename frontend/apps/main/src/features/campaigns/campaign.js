import { extractPlaceholders, supportsWhatsAppTemplateContent } from '@/features/conversation/whatsappTemplate.js'

// Contact variables a template parameter may hold, as {{first_name}} or {{first_name|fallback}}.
export const VARIABLES = ['first_name', 'last_name', 'full_name', 'email', 'phone', 'country']

export const STATES = ['pending', 'queued', 'sent', 'delivered', 'read', 'failed', 'skipped']

export const DEFAULT_RATE = 60
export const MAX_RATE = 600

const VARIABLE_PATTERN = /\{\{\s*([a-zA-Z0-9_.-]+)\s*(?:\|([^{}]*))?\}\}/g

// Templates a campaign can send: approved, with content the app can render, never the CSAT one.
export const sendableTemplates = (templates) =>
  (templates || []).filter(
    (tmpl) =>
      tmpl.status === 'APPROVED' &&
      !tmpl.name.startsWith('libredesk_csat_') &&
      supportsWhatsAppTemplateContent(tmpl)
  )

// The parameters a template needs, in the order the server lists them.
export const templateParams = (template) => {
  if (!template) return []
  const out = []
  if ((template.header_type || '').toUpperCase() === 'TEXT') {
    for (const name of extractPlaceholders([template.header_content])) {
      out.push({ key: `header:${name}`, part: 'header', name })
    }
  }
  for (const name of extractPlaceholders([template.body_content])) {
    out.push({ key: `body:${name}`, part: 'body', name })
  }
  ;(template.buttons || []).forEach((btn, i) => {
    if ((btn.type || '').toUpperCase() === 'URL' && extractPlaceholders([btn.url]).length) {
      out.push({ key: `button_url_${i}`, part: 'button', name: btn.text || btn.url })
    }
  })
  return out
}

export const knownVariable = (name) =>
  VARIABLES.includes(name) || (name.startsWith('attr.') && name.length > 5)

// Unknown variables in a value, to flag them before the server does.
export const unknownVariables = (value) => {
  const out = []
  for (const m of (value || '').matchAll(VARIABLE_PATTERN)) {
    if (!knownVariable(m[1])) out.push(m[1])
  }
  return out
}

// Fills the variables of a value for a sample contact, with fallbacks when it lacks one.
export const renderValue = (value, contact = {}) =>
  (value || '').replace(VARIABLE_PATTERN, (_, name, fallback) => {
    let v = ''
    if (name === 'full_name') v = [contact.first_name, contact.last_name].filter(Boolean).join(' ')
    else if (name.startsWith('attr.')) v = contact.attributes?.[name.slice(5)] ?? ''
    else v = contact[name] ?? ''
    v = String(v).trim()
    return v || (fallback || '').trim()
  })

// The template body as one contact would read it.
export const previewBody = (template, params, contact) => {
  if (!template) return ''
  return (template.body_content || '').replace(/\{\{([A-Za-z0-9_]+)\}\}/g, (match, name) => {
    const v = renderValue(params[`body:${name}`], contact)
    return v || match
  })
}

export const paramsComplete = (template, params) =>
  templateParams(template).every(
    (p) => (params[p.key] || '').trim() !== '' && !unknownVariables(params[p.key]).length
  )

export const isEditable = (status) => status === 'draft'
export const canDelete = (status) => ['draft', 'completed', 'cancelled'].includes(status)
export const canCancel = (status) => ['scheduled', 'running', 'paused'].includes(status)
export const isActive = (status) => ['scheduled', 'running'].includes(status)

// Reasons the server stores as codes; anything else is an error message shown as is.
const REASONS = ['no_whatsapp', 'no_consent', 'revoked', 'cancelled', 'interrupted', 'contact_unavailable']

export const reasonText = (reason, t) => {
  if (!reason) return ''
  if (REASONS.includes(reason)) return t(`campaign.reason.${reason}`)
  if (reason.startsWith('missing_value:')) {
    return t('campaign.reason.missing_value', { param: reason.slice('missing_value:'.length) })
  }
  return reason
}

// Share of a part over a total, as a whole percentage.
export const percent = (part, total) => (total > 0 ? Math.round((part / total) * 100) : 0)

// The payload the API takes.
export const toPayload = (form) => ({
  name: form.name.trim(),
  inbox_id: Number(form.inbox_id) || 0,
  segment_id: Number(form.segment_id) || 0,
  template_id: Number(form.template_id) || 0,
  template_params: { ...form.template_params },
  consent_mode: form.consent_mode,
  rate_per_minute: Number(form.rate_per_minute) || DEFAULT_RATE
})

export const emptyForm = () => ({
  name: '',
  inbox_id: '',
  segment_id: '',
  template_id: '',
  template_params: {},
  consent_mode: 'granted',
  rate_per_minute: DEFAULT_RATE
})

export const fromCampaign = (c) => ({
  name: c.name,
  inbox_id: c.inbox_id ? String(c.inbox_id) : '',
  segment_id: c.segment_id ? String(c.segment_id) : '',
  template_id: c.template_id ? String(c.template_id) : '',
  template_params: { ...(c.template_params || {}) },
  consent_mode: c.consent_mode || 'granted',
  rate_per_minute: c.rate_per_minute || DEFAULT_RATE
})

// Minutes a campaign takes at its pace, rounded up.
export const durationMinutes = (recipients, rate) =>
  recipients > 0 && rate > 0 ? Math.ceil(recipients / rate) : 0
