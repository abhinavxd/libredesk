export const joinAgentNames = (agents, locale) =>
  new Intl.ListFormat(locale, { type: 'conjunction' }).format(
    agents.map(({ first_name, last_name }) => `${first_name || ''} ${last_name || ''}`.trim())
  )
