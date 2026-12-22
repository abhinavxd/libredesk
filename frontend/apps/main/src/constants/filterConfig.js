export const LOGIC = {
    AND: 'AND',
    OR: 'OR'
}

// Mirrors dbutil.MaxFilterGroups on the backend.
export const MAX_FILTER_GROUPS = 10

export const AUTOMATION_ACTIONS_WITHOUT_VALUE = ['send_csat', 'unassign_user', 'unassign_team', 'clear_tags']

export const FIELD_TYPE = {
    SELECT: 'select',
    TAG: 'tag',
    MULTI_SELECT: 'multi-select',
    TEXT: 'text',
    NUMBER: 'number',
    DURATION: 'duration',
    RICHTEXT: 'richtext',
    BOOLEAN: 'boolean',
    DATE: 'date',
    WEBHOOK: 'webhook',
    RECIPIENTS: 'recipients',
}

export const OPERATOR = {
    EQUALS: 'equals',
    NOT_EQUALS: 'not equals',
    SET: 'set',
    NOT_SET: 'not set',
    CONTAINS: 'contains',
    NOT_CONTAINS: 'not contains',
    GREATER_THAN: 'greater than',
    LESS_THAN: 'less than',
    BETWEEN: 'between',
    OLDER_THAN: 'older than',
    WITHIN_LAST: 'within the last',
    WITHIN_NEXT: 'within the next',
    STARTS_WITH: 'starts with'
}

export const DURATION_OPERATORS = [OPERATOR.OLDER_THAN, OPERATOR.WITHIN_LAST, OPERATOR.WITHIN_NEXT]

const OPERATOR_LABEL_KEYS = {
    [OPERATOR.EQUALS]: 'filter.equals',
    [OPERATOR.NOT_EQUALS]: 'filter.notEquals',
    [OPERATOR.SET]: 'filter.set',
    [OPERATOR.NOT_SET]: 'filter.notSet',
    [OPERATOR.CONTAINS]: 'filter.contains',
    [OPERATOR.NOT_CONTAINS]: 'filter.notContains',
    [OPERATOR.GREATER_THAN]: 'filter.greaterThan',
    [OPERATOR.LESS_THAN]: 'filter.lessThan',
    [OPERATOR.BETWEEN]: 'filter.between',
    [OPERATOR.OLDER_THAN]: 'filter.olderThan',
    [OPERATOR.WITHIN_LAST]: 'filter.withinTheLast',
    [OPERATOR.WITHIN_NEXT]: 'filter.withinTheNext',
    [OPERATOR.STARTS_WITH]: 'filter.startsWith'
}

// Multiple values match when any one is present, or none for a negative condition.
export const operatorLabel = (op, t, { multiple = false } = {}) => {
    if (multiple && op === OPERATOR.CONTAINS) return t('filter.containsAnyOf')
    if (multiple && op === OPERATOR.NOT_CONTAINS) return t('filter.containsNoneOf')
    const key = OPERATOR_LABEL_KEYS[op]
    return key ? t(key) : op
}

export const FIELD_OPERATORS = {
    SELECT: [OPERATOR.EQUALS, OPERATOR.NOT_EQUALS, OPERATOR.SET, OPERATOR.NOT_SET],
    BOOLEAN: [OPERATOR.EQUALS, OPERATOR.NOT_EQUALS],
    TEXT: [
        OPERATOR.EQUALS,
        OPERATOR.NOT_EQUALS,
        OPERATOR.SET,
        OPERATOR.NOT_SET,
        OPERATOR.CONTAINS,
        OPERATOR.NOT_CONTAINS
    ],
    // "starts with" is only implemented by the automation evaluator, not the SQL filter builder.
    TEXT_AUTOMATION: [
        OPERATOR.EQUALS,
        OPERATOR.NOT_EQUALS,
        OPERATOR.SET,
        OPERATOR.NOT_SET,
        OPERATOR.CONTAINS,
        OPERATOR.NOT_CONTAINS,
        OPERATOR.STARTS_WITH
    ],
    // For text columns that do not support partial matching, only allow exact match operators.
    TEXT_EXACT: [OPERATOR.EQUALS, OPERATOR.NOT_EQUALS, OPERATOR.SET, OPERATOR.NOT_SET],
    DATE: [
        OPERATOR.EQUALS,
        OPERATOR.NOT_EQUALS,
        OPERATOR.SET,
        OPERATOR.NOT_SET,
        OPERATOR.GREATER_THAN,
        OPERATOR.LESS_THAN,
        OPERATOR.BETWEEN,
        ...DURATION_OPERATORS
    ],
    // "between" is only implemented by the SQL filter builder, not the automation evaluator.
    DATE_AUTOMATION: [
        OPERATOR.EQUALS,
        OPERATOR.NOT_EQUALS,
        OPERATOR.SET,
        OPERATOR.NOT_SET,
        OPERATOR.GREATER_THAN,
        OPERATOR.LESS_THAN
    ],
    NUMBER: [OPERATOR.EQUALS, OPERATOR.NOT_EQUALS, OPERATOR.GREATER_THAN, OPERATOR.LESS_THAN],
    NUMBER_OPTIONAL: [OPERATOR.EQUALS, OPERATOR.NOT_EQUALS, OPERATOR.GREATER_THAN, OPERATOR.LESS_THAN, OPERATOR.SET, OPERATOR.NOT_SET],
    MULTI_SELECT: [OPERATOR.CONTAINS, OPERATOR.NOT_CONTAINS, OPERATOR.SET, OPERATOR.NOT_SET]
}
