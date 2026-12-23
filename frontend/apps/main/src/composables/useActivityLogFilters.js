import { computed } from 'vue'
import { FIELD_TYPE, FIELD_OPERATORS } from '@main/constants/filterConfig'
import { useI18n } from 'vue-i18n'

export function useActivityLogFilters () {
    const { t } = useI18n()
    const activityLogListFilters = computed(() => ({
        actor_id: {
            label: t('globals.terms.actor'),
            type: FIELD_TYPE.SELECT,
            operators: FIELD_OPERATORS.SELECT,
            entity: 'agent'
        },
        activity_type: {
            label: t('activityLog.entryType'),
            type: FIELD_TYPE.SELECT,
            operators: FIELD_OPERATORS.SELECT,
            options: sortByLabel([{
                label: t('activityLog.entryType.agentLogin'),
                value: 'agent_login'
            }, {
                label: t('activityLog.entryType.agentLogout'),
                value: 'agent_logout'
            }, {
                label: t('activityLog.entryType.agentAway'),
                value: 'agent_away'
            }, {
                label: t('activityLog.entryType.agentAwayReassigned'),
                value: 'agent_away_reassigned'
            }, {
                label: t('activityLog.entryType.agentOnline'),
                value: 'agent_online'
            }, {
                label: t('activityLog.entryType.agentPasswordSet'),
                value: 'agent_password_set'
            }, {
                label: t('activityLog.entryType.agentRolePermissionsChanged'),
                value: 'agent_role_permissions_changed'
            }, {
                label: t('activityLog.entryType.contactDeleted'),
                value: 'contact_deleted'
            }, {
                label: t('activityLog.entryType.contactDataExported'),
                value: 'contact_data_exported'
            }, {
                label: t('activityLog.entryType.agentCreated'),
                value: 'agent_created'
            }, {
                label: t('activityLog.entryType.agentsImported'),
                value: 'agents_imported'
            }, {
                label: t('activityLog.entryType.agentUpdated'),
                value: 'agent_updated'
            }, {
                label: t('activityLog.entryType.agentDeleted'),
                value: 'agent_deleted'
            }, {
                label: t('activityLog.entryType.agentApiKeyGenerated'),
                value: 'agent_api_key_generated'
            }, {
                label: t('activityLog.entryType.agentApiKeyRevoked'),
                value: 'agent_api_key_revoked'
            }, {
                label: t('activityLog.entryType.roleDeleted'),
                value: 'role_deleted'
            }, {
                label: t('activityLog.entryType.oidcUpdated'),
                value: 'oidc_updated'
            }, {
                label: t('activityLog.entryType.inboxUpdated'),
                value: 'inbox_updated'
            }, {
                label: t('activityLog.entryType.inboxDeleted'),
                value: 'inbox_deleted'
            }, {
                label: t('activityLog.entryType.automationRuleUpdated'),
                value: 'automation_rule_updated'
            }, {
                label: t('activityLog.entryType.automationRuleDeleted'),
                value: 'automation_rule_deleted'
            }, {
                label: t('activityLog.entryType.slaUpdated'),
                value: 'sla_updated'
            }, {
                label: t('activityLog.entryType.slaDeleted'),
                value: 'sla_deleted'
            }, {
                label: t('activityLog.entryType.businessHoursUpdated'),
                value: 'business_hours_updated'
            }, {
                label: t('activityLog.entryType.settingsUpdated'),
                value: 'settings_updated'
            }, {
                label: t('activityLog.entryType.webhookCreated'),
                value: 'webhook_created'
            }, {
                label: t('activityLog.entryType.webhookUpdated'),
                value: 'webhook_updated'
            }, {
                label: t('activityLog.entryType.aiSettingsUpdated'),
                value: 'ai_settings_updated'
            }, {
                label: t('activityLog.entryType.aiToolCreated'),
                value: 'ai_tool_created'
            }, {
                label: t('activityLog.entryType.aiToolUpdated'),
                value: 'ai_tool_updated'
            }, {
                label: t('activityLog.entryType.privateNoteDeleted'),
                value: 'private_note_deleted'
            }, {
                label: t('activityLog.entryType.contactBlocked'),
                value: 'contact_blocked'
            }])
        },
        created_at: {
            label: t('globals.terms.timestamp'),
            type: FIELD_TYPE.DATE,
            operators: FIELD_OPERATORS.DATE
        },
    }))
    return {
        activityLogListFilters
    }
}

// sortByLabel orders dropdown options alphabetically by their translated label.
function sortByLabel (options) {
    return [...options].sort((a, b) => a.label.localeCompare(b.label))
}
