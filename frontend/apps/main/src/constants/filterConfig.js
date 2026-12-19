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

// operatorLabel returns a clearer display label for operators whose meaning is ambiguous with
// multiple values (contains = matches ANY of the values). Other operators display as-is.
const OPERATOR_LABEL_KEYS = {
    [OPERATOR.CONTAINS]: 'filter.containsAnyOf',
    [OPERATOR.NOT_CONTAINS]: 'filter.containsNoneOf'
}
export const operatorLabel = (op, t) => {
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
