// formatChannelIdentity returns how a contact's channel identity is shown to agents.
// API inbox identities are stored as "<inbox id>:<identifier>" and shown without the prefix.
export function formatChannelIdentity(identity) {
  if (!identity) return ''
  const id = identity.identifier || ''
  if (identity.channel === 'whatsapp') return '+' + id
  if (identity.channel === 'api') return id.slice(id.indexOf(':') + 1)
  return id
}
