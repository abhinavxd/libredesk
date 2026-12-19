import { describe, test, expect } from 'vitest'
import { stripConvUUID, computeRecipientsFromMessage } from './email-recipients'

describe('stripConvUUID', () => {
    test('returns email unchanged when no plus addressing', () => {
        expect(stripConvUUID('support@domain.com')).toBe('support@domain.com')
    })

    test('strips valid UUID v4 from email', () => {
        expect(stripConvUUID('support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@domain.com'))
            .toBe('support@domain.com')
    })

    test('preserves non-UUID conv pattern (user email)', () => {
        expect(stripConvUUID('support+conv-21321@domain.com')).toBe('support+conv-21321@domain.com')
    })

    test('preserves invalid UUID format', () => {
        expect(stripConvUUID('support+conv-abc123-def456@domain.com')).toBe('support+conv-abc123-def456@domain.com')
    })

    test('keeps non-conv plus addressing unchanged', () => {
        expect(stripConvUUID('support+other@domain.com')).toBe('support+other@domain.com')
    })

    test('handles empty string', () => {
        expect(stripConvUUID('')).toBe('')
    })

    test('handles null/undefined', () => {
        expect(stripConvUUID(null)).toBe(null)
        expect(stripConvUUID(undefined)).toBe(undefined)
    })

    test('handles uppercase UUID v4', () => {
        expect(stripConvUUID('support+conv-13216CF7-6626-4B0D-A938-46CE65A20701@domain.com'))
            .toBe('support@domain.com')
    })

    test('preserves UUID missing the 4 version marker', () => {
        expect(stripConvUUID('support+conv-13216cf7-6626-ab0d-a938-46ce65a20701@domain.com'))
            .toBe('support+conv-13216cf7-6626-ab0d-a938-46ce65a20701@domain.com')
    })
})

describe('computeRecipientsFromMessage', () => {
    const inboxEmail = 'support@domain.com'
    const contactEmail = 'customer@example.com'

    describe('filters inbox email variants', () => {
        test('removes primary and aliases from recipients', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support@domain.com', 'billing@domain.com'],
                    cc: ['sales@domain.com', 'other@example.com']
                }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, [
                'support@domain.com',
                'billing@domain.com',
                'sales@domain.com'
            ])
            expect(result.cc).toEqual(['other@example.com'])
        })
        test('removes exact inbox email from recipients', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support@domain.com', 'other@domain.com']
                }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
            expect(result.cc).not.toContain('support@domain.com')
            expect(result.cc).toContain('other@domain.com')
        })

        test('removes UUID v4 plus-addressed variant', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@domain.com', 'other@domain.com']
                }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
            expect(result.cc).not.toContain('support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@domain.com')
            expect(result.cc).toContain('other@domain.com')
        })

        test('keeps non-UUID conv addresses (user email preserved)', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support+conv-21321@domain.com']
                }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
            expect(result.cc).toContain('support+conv-21321@domain.com')
        })

        test('keeps non-conv plus addresses', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support+other@domain.com']
                }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
            expect(result.cc).toContain('support+other@domain.com')
        })

        test('preserves all emails when inboxEmail is null', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support@domain.com', 'other@domain.com']
                }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, null)
            expect(result.cc).toContain('support@domain.com')
            expect(result.cc).toContain('other@domain.com')
        })

        test('preserves all emails when inboxEmail is undefined', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support@domain.com', 'other@domain.com']
                }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, undefined)
            expect(result.cc).toContain('support@domain.com')
            expect(result.cc).toContain('other@domain.com')
        })
    })

    describe('replies without a sender header', () => {
        test('replies to From and copies the other recipients', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support@domain.com', 'teammate@example.com'],
                    cc: ['manager@example.com']
                }
            }
            expect(computeRecipientsFromMessage(message, contactEmail, inboxEmail))
                .toEqual({ to: ['customer@example.com'], cc: ['manager@example.com', 'teammate@example.com'], bcc: [] })
        })

        test('adds the contact to CC when someone else wrote in', () => {
            const message = {
                type: 'incoming',
                meta: { from: ['colleague@example.com'], to: ['support@domain.com'] }
            }
            expect(computeRecipientsFromMessage(message, contactEmail, inboxEmail))
                .toEqual({ to: ['colleague@example.com'], cc: ['customer@example.com'], bcc: [] })
        })

        test('does not add the contact to CC twice', () => {
            const message = {
                type: 'incoming',
                meta: { from: ['colleague@example.com'], to: ['support@domain.com'], cc: ['customer@example.com'] }
            }
            expect(computeRecipientsFromMessage(message, contactEmail, inboxEmail).cc)
                .toEqual(['customer@example.com'])
        })

        test('lists an address once when it is in both To and CC', () => {
            const message = {
                type: 'incoming',
                meta: {
                    from: ['customer@example.com'],
                    to: ['support@domain.com', 'teammate@example.com'],
                    cc: ['teammate@example.com']
                }
            }
            expect(computeRecipientsFromMessage(message, contactEmail, inboxEmail).cc)
                .toEqual(['teammate@example.com'])
        })

        test('keeps To and CC of an outgoing message as they were', () => {
            const message = {
                type: 'outgoing',
                meta: { to: ['customer@example.com'], cc: ['manager@example.com'] }
            }
            expect(computeRecipientsFromMessage(message, 'someone@example.com', inboxEmail))
                .toEqual({ to: ['customer@example.com'], cc: ['manager@example.com'], bcc: [] })
        })

        test('falls back to the contact for an outgoing message without To', () => {
            const message = { type: 'outgoing', meta: {} }
            expect(computeRecipientsFromMessage(message, contactEmail, inboxEmail))
                .toEqual({ to: [contactEmail], cc: [], bcc: [] })
        })

        test('does not copy the contact into CC when From differs only in case', () => {
            const message = {
                type: 'incoming',
                meta: { from: ['Customer@Example.com'], to: ['support@domain.com'] }
            }
            expect(computeRecipientsFromMessage(message, contactEmail, inboxEmail))
                .toEqual({ to: ['Customer@Example.com'], cc: [], bcc: [] })
        })
    })

    describe('incoming message handling', () => {
        test('sets from as to field for incoming', () => {
            const message = {
                type: 'incoming',
                meta: { from: ['sender@example.com'] }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
            expect(result.to).toEqual(['sender@example.com'])
        })

        test('falls back to contactEmail when no from', () => {
            const message = {
                type: 'incoming',
                meta: {}
            }
            const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
            expect(result.to).toEqual([contactEmail])
        })
    })

    describe('outgoing message handling', () => {
        test('preserves to field for outgoing', () => {
            const message = {
                type: 'outgoing',
                meta: { to: ['recipient@example.com'] }
            }
            const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
            expect(result.to).toEqual(['recipient@example.com'])
        })
    })

    describe('original sender header', () => {
        const formMessage = (meta = {}) => ({
            type: 'incoming',
            meta: {
                from: ['forms@example.com'],
                contact_address: 'customer@example.com',
                contact_header: 'Reply-To',
                to: ['support@example.com'],
                ...meta
            }
        })

        test('replies to the selected original sender while preserving the actual From', () => {
            const message = formMessage({ cc: ['colleague@example.com'] })
            expect(computeRecipientsFromMessage(message, 'customer@example.com', ['support@example.com']))
                .toEqual({ to: ['customer@example.com'], cc: ['colleague@example.com'], bcc: [] })
            expect(message.meta.from).toEqual(['forms@example.com'])
        })

        test('does not copy the selected original sender into CC', () => {
            const message = formMessage({
                to: ['support@example.com', 'customer@example.com'],
                cc: ['customer@example.com', 'colleague@example.com']
            })
            expect(computeRecipientsFromMessage(message, 'customer@example.com', ['support@example.com']))
                .toEqual({ to: ['customer@example.com'], cc: ['colleague@example.com'], bcc: [] })
        })

        test('uses the selected original sender when From is empty', () => {
            const message = formMessage({ from: [] })
            expect(computeRecipientsFromMessage(message, 'other@example.com', ['support@example.com']).to)
                .toEqual(['customer@example.com'])
        })

        test('never puts the actual From in TO or CC', () => {
            const result = computeRecipientsFromMessage(formMessage(), 'customer@example.com', ['support@example.com'])
            expect(result.to).not.toContain('forms@example.com')
            expect(result.cc).not.toContain('forms@example.com')
        })

        test('keeps the conversation contact in CC when the header names someone else', () => {
            const result = computeRecipientsFromMessage(formMessage(), 'earlier@example.com', ['support@example.com'])
            expect(result).toEqual({ to: ['customer@example.com'], cc: ['earlier@example.com'], bcc: [] })
        })

        test('treats addresses that differ only in case as one recipient', () => {
            const message = formMessage({
                contact_address: 'Customer@Example.com',
                cc: ['customer@example.com', 'Colleague@example.com', 'colleague@EXAMPLE.com']
            })
            expect(computeRecipientsFromMessage(message, 'customer@example.com', ['support@example.com']))
                .toEqual({ to: ['Customer@Example.com'], cc: ['Colleague@example.com'], bcc: [] })
        })

        test('ignores the selected original sender on outgoing messages', () => {
            const message = {
                type: 'outgoing',
                meta: { to: ['recipient@example.com'], contact_address: 'customer@example.com' }
            }
            expect(computeRecipientsFromMessage(message, 'customer@example.com', ['support@example.com']).to)
                .toEqual(['recipient@example.com'])
        })
    })
})
