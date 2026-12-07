# Conversation template variables

Conversation email templates, staff message content, and conversation notifications use Go template syntax. SLA alerts receive the same conversation data.

Variable names are case sensitive. Optional text and timestamps are empty strings when unavailable. Optional IDs are zero, and tags and custom attributes are empty collections when absent.

Timestamps are UTC strings in RFC 3339 format, including fractional seconds when present. A timestamp can be printed directly:

```gotemplate
{{ .Conversation.NextResponseDueAt }}
```

## Conversation

These fields start with `.Conversation.`.

| Fields | Type |
| --- | --- |
| `ID`, `ContactID`, `InboxID` | Number |
| `UUID`, `ReferenceNumber`, `Subject` | Text |
| `Status`, `StatusCategory`, `Priority` | Text |
| `StatusID`, `PriorityID`, `AssignedUserID`, `AssignedTeamID` | Number |
| `Tags` | List of tag names |
| `CustomAttributes` | Map keyed by attribute key |
| `CreatedAt`, `UpdatedAt`, `ClosedAt`, `ResolvedAt`, `LastResolvedAt` | Timestamp |
| `FirstReplyAt`, `LastReplyAt`, `WaitingSince`, `SnoozedUntil` | Timestamp |
| `ContactLastSeenAt`, `LastInboundAt`, `ContactLastInboundAt` | Timestamp |
| `LastMessage`, `LastMessageSender`, `LastInteraction`, `LastInteractionSender` | Text |
| `LastMessageAt`, `LastInteractionAt` | Timestamp |
| `SLAPolicyID`, `AppliedSLAID` | Number |
| `SLAPolicyName`, `AppliedSLAStatus` | Text |
| `SLAFirstResponseTime`, `SLAResolutionTime`, `SLANextResponseTime` | Configured duration text |
| `NextSLADeadlineAt` | Next pending SLA deadline |
| `FirstResponseDueAt`, `FirstResponseMetAt`, `FirstResponseBreachedAt` | Timestamp |
| `ResolutionDueAt`, `ResolutionMetAt`, `ResolutionBreachedAt` | Timestamp |
| `NextResponseDueAt`, `NextResponseMetAt`, `NextResponseBreachedAt` | Timestamp |
| `CSATRating` | Number from 0 to 5 |
| `CSATFeedback` | Text |
| `CSATRespondedAt` | Timestamp, empty before a response |

The SLA fields describe the latest applied SLA and its latest next response event. `NextSLADeadlineAt` is the conversation's next pending deadline. Use `CSATRespondedAt` to distinguish a zero rating from an unanswered survey.

```gotemplate
{{ if .Conversation.NextResponseDueAt }}
Next response due: {{ .Conversation.NextResponseDueAt }}
{{ end }}
{{ range .Conversation.Tags }}
Tag: {{ . }}
{{ end }}
```

## Contact, recipient, and author

These fields are available under `.Contact.`, `.Recipient.`, and `.Author.`.

| Fields | Type |
| --- | --- |
| `ID` | Number |
| `FirstName`, `LastName`, `FullName`, `Email`, `Type` | Text |
| `PhoneNumber`, `PhoneNumberCountryCode`, `Country`, `ExternalUserID` | Text |
| `AvatarURL`, `AvailabilityStatus` | Text |
| `CreatedAt`, `UpdatedAt`, `LastActiveAt` | Timestamp |
| `CustomAttributes` | Map keyed by attribute key |
| `ChannelIdentities` | List with `Channel` and `Identifier` fields |

`Contact` is the conversation's customer. `Recipient` is the customer on outgoing emails and the receiving agent on notifications. `Author` is the message sender. Automated notifications have empty author details.

SLA notification templates preserve their existing `.Recipient.Email.String` and `.Recipient.Email.Valid` access. Other conversation templates expose `Email` as text.

## Inbox, assignee, and team

| Prefix | Fields |
| --- | --- |
| `.Inbox.` | `ID`, `Name`, `Channel`, `Email`, `ReplyTo`, `Aliases` |
| `.Assignee.` | `ID`, `FirstName`, `LastName`, `FullName`, `Email`, `Type`, `AvatarURL`, `AvailabilityStatus` |
| `.Team.` | `ID`, `Name`, `Emoji`, `Timezone` |

Inbox email fields are empty for channels other than email. `Aliases` is a list of email addresses. Assignee and team IDs are zero when unassigned, and their text fields are empty.

## Custom attributes

Attribute values keep their JSON types: text, numbers, booleans, lists, objects, and null. Use the attribute key, including its exact case.

```gotemplate
{{ with .Contact.CustomAttributes.language }}
Language: {{ . }}
{{ end }}

{{ if eq .Conversation.CustomAttributes.client_type "premium" }}
Priority support
{{ end }}

{{ with .Conversation.CustomAttributes.order }}
Order: {{ .number }}
{{ end }}

{{ range .Contact.CustomAttributes.products }}
Product: {{ . }}
{{ end }}
```

Outgoing email layouts render missing attributes as empty text and escape variable values for their HTML context. Reply HTML and formatted message history retain their markup.

Use `with` or `if` for optional blocks. Staff message interpolation uses Go text templates, which print `<no value>` for a missing map key referenced directly. `with` treats false, zero, null, and empty collections as empty. Print a known boolean or numeric attribute directly when those values need to appear.

For keys containing punctuation, use `index`:

```gotemplate
{{ with index .Contact.CustomAttributes "account-language" }}{{ . }}{{ end }}
```

## Context fields

| Variable | Availability |
| --- | --- |
| `.IsAIComposed` | Whether an AI assistant authored the message |
| `.IsContinuityEmail` | Whether an outgoing email continues a live chat conversation |
| `.PreviousMessages` | Up to 10 earlier messages, newest first, when referenced by an outgoing email template |
| `.SLA.Metric`, `.SLA.DueIn`, `.SLA.OverdueBy` | SLA notification templates |

Each previous message has `SenderName`, `SenderEmail`, `CreatedAt`, `IsIncoming`, and `Content`. Its `CreatedAt` retains the existing Go time value and supports `.Format`.

Outgoing email templates must include the reply content:

```gotemplate
{{ template "content" . }}
```

Passwords, API credentials, permission fields, and raw internal metadata are excluded from template data.
