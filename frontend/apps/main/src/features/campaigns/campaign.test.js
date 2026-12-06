import { describe, expect, it } from 'vitest'
import {
  durationMinutes,
  fromCampaign,
  paramsComplete,
  percent,
  previewBody,
  reasonText,
  renderValue,
  sendableTemplates,
  templateParams,
  toPayload,
  unknownVariables
} from './campaign.js'

const template = {
  name: 'promo',
  status: 'APPROVED',
  category: 'MARKETING',
  component_types: ['HEADER', 'BODY', 'BUTTONS'],
  header_type: 'TEXT',
  header_content: 'Oferta {{1}}',
  body_content: 'Hola {{1}}, usa {{2}}.',
  buttons: [
    { type: 'URL', text: 'Ver', url: 'https://x.es/{{1}}' },
    { type: 'QUICK_REPLY', text: 'No' }
  ]
}

describe('campaign helpers', () => {
  it('lists the parameters in server order', () => {
    expect(templateParams(template).map((p) => p.key)).toEqual(['header:1', 'body:1', 'body:2', 'button_url_0'])
    expect(templateParams(null)).toEqual([])
  })

  it('keeps only sendable templates', () => {
    const list = [
      template,
      { ...template, status: 'PENDING' },
      { ...template, name: 'libredesk_csat_3' },
      { ...template, header_type: 'IMAGE' }
    ]
    expect(sendableTemplates(list)).toEqual([template])
  })

  it('renders variables with fallbacks', () => {
    const c = { first_name: 'Ana', last_name: 'Ruiz', attributes: { code: 'A1' } }
    expect(renderValue('{{full_name}} {{ attr.code }}', c)).toBe('Ana Ruiz A1')
    expect(renderValue('{{email|sin email}}', c)).toBe('sin email')
    expect(previewBody(template, { 'body:1': '{{first_name}}', 'body:2': '' }, c)).toBe('Hola Ana, usa {{2}}.')
  })

  it('flags unknown variables and incomplete params', () => {
    expect(unknownVariables('{{nombre}} {{first_name}} {{attr.x}} {{attr.}}')).toEqual(['nombre', 'attr.'])
    const full = { 'header:1': 'x', 'body:1': '{{first_name}}', 'body:2': 'y', button_url_0: 'z' }
    expect(paramsComplete(template, full)).toBe(true)
    expect(paramsComplete(template, { ...full, 'body:2': ' ' })).toBe(false)
    expect(paramsComplete(template, { ...full, 'body:1': '{{nombre}}' })).toBe(false)
  })

  it('translates reason codes', () => {
    const t = (k, p) => (p ? `${k}:${p.param}` : k)
    expect(reasonText('no_consent', t)).toBe('campaign.reason.no_consent')
    expect(reasonText('missing_value:body:1', t)).toBe('campaign.reason.missing_value:body:1')
    expect(reasonText('(#131026) Message undeliverable', t)).toBe('(#131026) Message undeliverable')
    expect(reasonText('', t)).toBe('')
  })

  it('round-trips the form', () => {
    const c = { name: ' Rebajas ', inbox_id: 2, segment_id: 3, template_id: 4, template_params: { 'body:1': 'x' }, consent_mode: 'not_revoked', rate_per_minute: 30 }
    expect(toPayload(fromCampaign(c))).toEqual({ ...c, name: 'Rebajas' })
    expect(toPayload({ ...fromCampaign(c), rate_per_minute: '' }).rate_per_minute).toBe(60)
  })

  it('computes percentages and duration', () => {
    expect(percent(1, 3)).toBe(33)
    expect(percent(1, 0)).toBe(0)
    expect(durationMinutes(121, 60)).toBe(3)
    expect(durationMinutes(0, 60)).toBe(0)
  })
})
