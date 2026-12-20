export default class MessageCache {
    // Not reactive - see widget/store/chat.js for the reactive wrapper pattern.
    constructor(maxConvs = 30) {
        this.cache = new Map()
        this.maxConvs = maxConvs
        this.recentConvs = []
    }

    addMessages (convId, messages, page, totalPages) {
        const conv = this._getOrCreateConversation(convId)
        if (page === 1) conv.snapshot = []
        for (const message of messages) {
            const updates = conv.recoveryUpdates.get(message.uuid)
            if (!updates) continue
            const cached = this._allMessages(convId).find(item => item.uuid === message.uuid)
            if (cached) Object.assign(cached, message, updates)
            conv.recoveryUpdates.delete(message.uuid)
        }
        const uniqueMsgs = messages.filter(m => !this.hasMessage(convId, m.uuid))

        conv.lastFetchedPage = Math.max(page, conv.lastFetchedPage)
        conv.hasMore = totalPages > conv.lastFetchedPage
        conv.totalPages = totalPages
        conv.pages.set(page, [...(conv.pages.get(page) || []), ...uniqueMsgs])
    }

    // Pending sends stay live while cached history waits for a fresh first page.
    invalidate () {
        for (const [convId, conv] of this.cache) {
            const messages = this._allMessages(convId)
            const pending = messages.filter(message => message.uuid.startsWith('pending-'))
            conv.snapshot = messages.filter(message => !message.uuid.startsWith('pending-'))
            conv.pages.clear()
            conv.recoveryUpdates.clear()
            if (pending.length) conv.pages.set(1, pending)
            conv.lastFetchedPage = 0
            conv.totalPages = 1
            conv.hasMore = true
        }
    }

    purgeConversation (convId) {
        return this.cache.delete(convId)
    }

    hasMessage (convId, msgId) {
        return this._allMessages(convId).some(m => m.uuid === msgId)
    }

    addMessage (convId, message) {
        const conv = this._getOrCreateConversation(convId)
        if (this.hasMessage(convId, message.uuid)) return
        if (!conv.pages.has(1)) {
            conv.pages.set(1, [message])
        } else {
            conv.pages.get(1).push(message)
        }
    }

    getAllPagesMessages (convId) {
        return this._allMessages(convId)
            .sort((a, b) => new Date(a.created_at) - new Date(b.created_at) || (a.id || 0) - (b.id || 0))
    }

    getLatestMessage (convId, type = [], excludePrivate = false, excludeAutomated = false) {
        const filtered = this._allMessages(convId).filter(msg => {
            if (type.length > 0 && !type.includes(msg.type)) return false
            if (excludePrivate && msg.private) return false
            if (excludeAutomated && msg.meta?.is_automated) return false
            return true
        })
        filtered.sort((a, b) => new Date(b.created_at) - new Date(a.created_at) || (b.id || 0) - (a.id || 0))
        return filtered.length ? filtered[0] : null
    }

    updateMessage (convId, msgId, updates) {
        this._updateMessageBy(convId, msgId, updates)
    }

    updateMessageField (convId, msgId, field, value) {
        this._updateMessageBy(convId, msgId, { [field]: value })
    }

    removeMessage (convId, msgId) {
        const conv = this.cache.get(convId)
        if (!conv) return
        conv.recoveryUpdates.delete(msgId)
        for (const msgs of [conv.snapshot, ...conv.pages.values()]) {
            const msgIndex = msgs.findIndex(m => m.uuid === msgId)
            if (msgIndex !== -1) {
                msgs.splice(msgIndex, 1)
            }
        }
    }

    hasMore (convId) {
        return this.cache.get(convId)?.hasMore || false
    }

    getLastFetchedPage (convId) {
        return this.cache.get(convId)?.lastFetchedPage || 0
    }

    pruneOldConversations (convId) {
        this.recentConvs = [convId, ...this.recentConvs.filter(id => id !== convId)]
        if (this.recentConvs.length > this.maxConvs) {
            const removed = this.recentConvs.pop()
            this.cache.delete(removed)
        }
    }

    hasConversation (convId) {
        return this.cache.has(convId)
    }

    _getOrCreateConversation (convId) {
        if (!this.cache.has(convId)) {
            this.cache.set(convId, {
                pages: new Map(),
                snapshot: [],
                recoveryUpdates: new Map(),
                totalPages: 0,
                lastFetchedPage: 0,
                hasMore: false,
            })
            this.pruneOldConversations(convId)
        }
        return this.cache.get(convId)
    }

    _allMessages (convId) {
        const conv = this.cache.get(convId)
        if (!conv) return []
        return [...conv.snapshot, ...Array.from(conv.pages.values()).flat()]
    }

    _updateMessageBy (convId, msgId, updates) {
        const conv = this.cache.get(convId)
        if (!conv) return
        const snapshotIndex = conv.snapshot.findIndex(message => message.uuid === msgId)
        if (snapshotIndex !== -1) {
            // Updates received during a refresh must survive replacement of the snapshot.
            const [message] = conv.snapshot.splice(snapshotIndex, 1)
            this.addMessage(convId, message)
        }
        for (const msgs of conv.pages.values()) {
            const msg = msgs.find(m => m.uuid === msgId)
            if (!msg) continue
            Object.assign(msg, updates)
            const previous = conv.recoveryUpdates.get(msgId)
            if (conv.lastFetchedPage === 0 || previous) {
                conv.recoveryUpdates.delete(msgId)
                conv.recoveryUpdates.set(msg.uuid, { ...previous, ...updates })
            }
            return
        }
    }
}
