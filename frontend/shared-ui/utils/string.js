// Adds titleCase property to string.
String.prototype.titleCase = function () {
  return this.toLowerCase()
    .split(' ')
    .map(function (word) {
      return word.charAt(0).toUpperCase() + word.slice(1)
    })
    .join(' ')
}

export function convertTextToHtml (text) {
    const div = document.createElement('div')
    div.innerText = text
    return div.innerHTML.replace(/\n/g, '<br>')
}

export function parseJWT (token) {
    const base64Url = token.split('.')[1]
    const base64 = base64Url.replace(/-/g, '+').replace(/_/g, '/')
    return JSON.parse(atob(base64))
}

export function validateEmail (email) {
  const emailRegex = /^[^\s@]+@[^\s@]+\.[^\s@]+$/
  return emailRegex.test(email)
}

export const isGoDuration = (value) => {
  if (value === '') return false
  const regex = /^(\d+h)?(\d+m)?(\d+s)?$/
  return regex.test(value)
}

// Accepts a negative duration as well, for time past a deadline.
export const isSignedGoDuration = (value) => isGoDuration(value.replace(/^-/, ''))

// Converts a plain number of hours to a duration, 1.5 becomes 1h30m. Any other value is returned unchanged.
export const hoursToGoDuration = (value) => {
  const hours = Number(value)
  if (String(value).trim() === '' || !Number.isFinite(hours)) return value
  const totalMinutes = Math.round(Math.abs(hours) * 60)
  const minutes = totalMinutes % 60
  const sign = hours < 0 ? '-' : ''
  return `${sign}${Math.floor(totalMinutes / 60)}h${minutes ? `${minutes}m` : ''}`
}

export const isGoHourMinuteDuration = (value) => {
  const regex = /^([0-9]+h|[0-9]+m)$/
  return regex.test(value)
}

const template = document.createElement('template')
export function getTextFromHTML (htmlString) {
  try {
    template.innerHTML = htmlString
    const text = template.content.textContent || template.content.innerText || ''
    template.innerHTML = ''
    return text.trim()
  } catch (error) {
    console.error('Error converting HTML to text:', error)
    return ''
  }
}

export function getInitials (firstName = '', lastName = '') {
  const firstInitial = firstName.charAt(0).toUpperCase() || ''
  const lastInitial = lastName.charAt(0).toUpperCase() || ''
  return `${firstInitial}${lastInitial}`
}

export const getFullName = (person) =>
  [person?.first_name, person?.last_name].filter(Boolean).join(' ')

/**
 * Replaces {{.Key}} or {{.Key | fallback}} placeholders with values from data.
 * Keys are case-insensitive. e.g. Hi {{.FirstName | there}}
 */
export function renderTemplate(text, data) {
  if (!text || !data) return text

  return text.replace(/\{\{\s*\.(\w+)(?:\s*\|\s*([^}]*))?\s*\}\}/gi, (_, key, fallback) =>
    data[Object.keys(data).find(k => k.toLowerCase() === key.toLowerCase())] || fallback?.trim() || ''
  )
}

// Takes field paths without braces, e.g. '.Contact.FirstName'.
export function formatTemplateVariables (vars) {
  return vars.map((v) => `{{ ${v} }}`).join(', ')
}

export function isValidTemplate (text, allowedVars = []) {
  if (!text) return true
  // Strip valid variable tokens; any leftover brace means bad syntax or an unknown variable.
  const leftover = text.replace(/\{\{\s*(.*?)\s*\}\}/g, (m, v) =>
    allowedVars.includes(v.trim()) ? '' : m
  )
  return !leftover.includes('{') && !leftover.includes('}')
}
