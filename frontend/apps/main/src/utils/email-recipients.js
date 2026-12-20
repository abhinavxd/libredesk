// Strip +conv-{uuid-v4} from email if present.
// Only matches strict UUID v4 format (36 chars)
// e.g., support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@domain.com -> support@domain.com
export function stripConvUUID (email) {
    if (!email) return email
    return email.replace(/\+conv-[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[a-f0-9]{4}-[a-f0-9]{12}@/i, '@')
}

export function computeRecipientsFromMessage (message, contactEmail, ownedAddresses = []) {
    const meta = message?.meta || {}
    const isIncoming = message.type === 'incoming'

    // Build TO field
    const toList = isIncoming
        ? meta.contact_address
            ? [meta.contact_address]
            : meta.from && meta.from.length
            ? meta.from
            : contactEmail
                ? [contactEmail]
                : []
        : meta.to && meta.to.length
            ? meta.to
            : contactEmail
                ? [contactEmail]
                : []

    // Build CC field
    let ccList = meta.cc || []

    if (isIncoming) {
        // Include original 'to' recipients in CC to preserve full thread context (e.g. other participants)
        if (Array.isArray(meta.to))
            ccList = ccList.concat(meta.to)

        // If someone else replies (not the original contact), re-add original contact to CC to keep them in the loop.
        if (
            contactEmail &&
            !toList.includes(contactEmail) &&
            !ccList.includes(contactEmail)
        ) {
            ccList.push(contactEmail)
        }
    }

    const inboxAddresses = (Array.isArray(ownedAddresses) ? ownedAddresses : [ownedAddresses])
        .filter(Boolean)
        .map(e => e.toLowerCase())
    // Drops inbox addresses and duplicates, comparing addresses without case. The first spelling wins.
    const clean = (list, taken = new Set()) => list.filter(email => {
        if (!email) return false
        const key = email.toLowerCase()
        if (taken.has(key) || inboxAddresses.includes(stripConvUUID(key))) return false
        taken.add(key)
        return true
    })

    const taken = new Set()
    const to = clean(toList, taken)
    return {
        to,
        cc: clean(ccList, taken),
        // BCC stays empty user is supposed to add it manually.
        bcc: [],
    }
}
