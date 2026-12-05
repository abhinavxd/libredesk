import { statusLabel, priorityLabel } from '@main/utils/default-names'

const KEYS = {
  assigned_user_change: 'conversation.activity.assignedUserChange',
  assigned_team_change: 'conversation.activity.assignedTeamChange',
  assignee_user_removed: 'conversation.activity.assigneeUserRemoved',
  self_assign: 'conversation.activity.selfAssign',
  self_unassign: 'conversation.activity.selfUnassign',
  priority_change: 'conversation.activity.priorityChange',
  status_change: 'conversation.activity.statusChange',
  tag_added: 'conversation.activity.tagAdded',
  tag_removed: 'conversation.activity.tagRemoved',
  sla_set: 'conversation.activity.slaSet',
  participant_added: 'conversation.activity.participantAdded'
}

// Activities stored before they carried their actor and value were written in
// English. These patterns, tried in order, recover the parts so they can be
// shown in the current language.
const LEGACY_PATTERNS = [
  ['assigned_team_change', /^Assigned to (?<value>.+) team by (?<actor>.+)$/],
  ['assigned_user_change', /^Assigned to (?<value>.+) by (?<actor>.+)$/],
  ['assignee_user_removed', /^(?<actor>.+) removed (?<value>.+) as assignee$/],
  ['self_assign', /^(?<actor>.+) self-assigned this conversation$/],
  ['self_unassign', /^(?<actor>.+) unassigned themselves$/],
  ['priority_change', /^(?<actor>.+) set priority to (?<value>.+)$/],
  ['status_change', /^(?<actor>.+) marked the conversation as (?<value>.+)$/],
  ['tag_added', /^(?<actor>.+) added tag (?<value>.+)$/],
  ['tag_removed', /^(?<actor>.+) removed tag (?<value>.+)$/],
  ['sla_set', /^(?<actor>.+) set (?<value>.+) SLA policy$/],
  ['participant_added', /^(?<value>.+) joined the conversation$/]
]

const SYSTEM_USER_NAME = 'System'

function parseMeta (meta) {
  if (!meta) return {}
  if (typeof meta === 'string') {
    try {
      return JSON.parse(meta) || {}
    } catch {
      return {}
    }
  }
  return meta
}

function render (t, type, actor, value, actorIsSystem) {
  let shownValue = value || ''
  if (type === 'status_change') shownValue = statusLabel(shownValue, t)
  if (type === 'priority_change') shownValue = priorityLabel(shownValue, t)
  const shownActor = actorIsSystem ? t('globals.terms.system') : actor || ''
  return t(KEYS[type], { actor: shownActor, value: shownValue })
}

// activityMessageText returns an activity message in the current UI language,
// falling back to the stored text when it cannot be recognised.
export function activityMessageText (message, t) {
  const content = message?.content || ''
  const meta = parseMeta(message?.meta)
  const type = meta.activity_type

  if (KEYS[type] && typeof meta.activity_actor === 'string') {
    return render(t, type, meta.activity_actor, meta.activity_value, meta.activity_actor_system === 'true')
  }

  for (const [legacyType, pattern] of LEGACY_PATTERNS) {
    if (type && KEYS[type] && type !== legacyType) continue
    const match = content.match(pattern)
    if (!match) continue
    const { actor = '', value = '' } = match.groups
    return render(t, legacyType, actor, value, actor === SYSTEM_USER_NAME)
  }
  return content
}
