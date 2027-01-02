export const WS_EVENT = {
    NEW_MESSAGE: 'new_message',
    NEW_CONVERSATION: 'new_conversation',
    MESSAGE_UPDATE: 'message_update',
    CONVERSATION_UPDATE: 'conversation_update',
    CONTACT_UPDATE: 'contact_update',
    CONVERSATION_SUBSCRIBE: 'conversation_subscribe',
    CONVERSATION_LEAVE: 'conversation_leave',
    CONVERSATION_VIEWERS: 'conversation_viewers',
    LIST_SUBSCRIBE_REPLACE: 'list_subscribe_replace',
    TYPING: 'typing',
    AGENT_TYPING: 'agent_typing',
    NEW_NOTIFICATION: 'new_notification',
    CONVERSATION_READ: 'conversation_read',
    AGENT_AVAILABILITY_UPDATE: 'agent_availability_update',
}

// Message types that should not be queued because they become stale quickly
export const WS_EPHEMERAL_TYPES = [
    WS_EVENT.TYPING,
]