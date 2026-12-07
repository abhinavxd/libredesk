export const DEFAULT_OUTGOING_TEMPLATE_BODY = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <style>
    img { max-width: 100%; height: auto; }
    a { color: #0055d4; }
    pre { white-space: pre-wrap; overflow-wrap: anywhere; background-color: #f4f4f4; padding: 12px; }
    @media screen and (max-width: 600px) {
      .email-container { padding: 16px 8px !important; }
      .email-card { padding: 24px 20px !important; }
    }
  </style>
</head>
<body style="margin: 0; background-color: #f0f1f3; font-family: 'Helvetica Neue', 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 15px; line-height: 26px; color: #444;">
  <div class="email-container" style="padding: 32px 16px;">
    <div class="email-card" style="max-width: 525px; margin: 0 auto; padding: 32px; background-color: #fff; border-radius: 5px; overflow-wrap: anywhere;">
      {{/* Optional logo. Replace the image URL and alt text, or remove this div. */}}
      <div style="margin-bottom: 28px;">
        <img src="https://libredesk.io/logo.png" alt="libredesk" width="150" style="display: block; width: 150px; max-width: 100%; height: auto; border: 0;">
      </div>

      {{/* Greets the recipient by first name when available. The texts follow the app language. */}}
      <p style="margin: 0 0 20px;">{{ if .Recipient.FirstName }}{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}{{ else }}{{ L.T "email.greetingNoName" }}{{ end }}</p>

      {{/* Required reply content. Keep the following template call exactly once. */}}
      {{ template "content" . }}

      {{/* Displays the signature when the author's first name is available. */}}
      {{ if .Author.FirstName }}
      <p style="margin: 24px 0 0;">
        {{ L.T "email.regards" }}<br>
        {{ .Author.FirstName }}
      </p>
      {{ end }}

    </div>
  </div>
</body>
</html>`

export const BUILT_IN_TEMPLATE_BODIES = {
  'Conversation assigned': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.T "email.assigned.intro" }}</p>

<div>
    {{ L.T "email.referenceNumber" }}: {{ .Conversation.ReferenceNumber }} <br>
    {{ L.T "email.subject" }}: {{ .Conversation.Subject }}
</div>

<p>
    <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>

<div>
    {{ L.T "email.regards" }}<br>
    {{ or SiteName "Libredesk" }}
</div>`,
  'New reply from contact': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.Ts "email.newReply.intro" "name" .Author.FullName }}</p>

<div>
    {{ L.T "email.referenceNumber" }}: {{ .Conversation.ReferenceNumber }} <br>
    {{ L.T "email.subject" }}: {{ .Conversation.Subject }}
</div>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
    <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>

<div>
    {{ L.T "email.regards" }}<br>
    {{ or SiteName "Libredesk" }}
</div>`,
  'New reply on participating conversation': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.Ts "email.newReplyParticipating.intro" "name" .Author.FullName }}</p>

<div>
    {{ L.T "email.referenceNumber" }}: {{ .Conversation.ReferenceNumber }} <br>
    {{ L.T "email.subject" }}: {{ .Conversation.Subject }}
</div>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
    <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>

<div>
    {{ L.T "email.regards" }}<br>
    {{ or SiteName "Libredesk" }}
</div>`,
  'Conversation reopened': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.Ts "email.reopened.intro" "name" .Author.FullName }}</p>

<div>
    {{ L.T "email.referenceNumber" }}: {{ .Conversation.ReferenceNumber }} <br>
    {{ L.T "email.subject" }}: {{ .Conversation.Subject }}
</div>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
    <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>

<div>
    {{ L.T "email.regards" }}<br>
    {{ or SiteName "Libredesk" }}
</div>`,
  'New message on unassigned conversation': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.Ts "email.unassignedMessage.intro" "name" .Author.FullName }}</p>

<div>
    {{ L.T "email.referenceNumber" }}: {{ .Conversation.ReferenceNumber }} <br>
    {{ L.T "email.subject" }}: {{ .Conversation.Subject }}
</div>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
    <a href="{{ RootURL }}/inboxes/unassigned/conversation/{{ .Conversation.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>

<div>
    {{ L.T "email.regards" }}<br>
    {{ or SiteName "Libredesk" }}
</div>`,
  'SLA breach warning': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.Ts "email.sla.warning.intro" "referenceNumber" .Conversation.ReferenceNumber "metric" .SLA.Metric }}</p>

<p>
  {{ L.T "email.sla.details" }}<br>
  - {{ L.T "email.sla.referenceNumber" }}: {{ .Conversation.ReferenceNumber }}<br>
  - {{ L.T "email.sla.metric" }}: {{ .SLA.Metric }}<br>
  - {{ L.T "email.sla.dueIn" }}: {{ .SLA.DueIn }}
</p>

<p>
    <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>


<p>
  {{ L.T "email.regards" }}<br>
  {{ or SiteName "Libredesk" }}
</p>`,
  'SLA breached': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.Ts "email.sla.breached.intro" "referenceNumber" .Conversation.ReferenceNumber "metric" .SLA.Metric }}</p>

<p>
  {{ L.T "email.sla.details" }}<br>
  - {{ L.T "email.sla.referenceNumber" }}: {{ .Conversation.ReferenceNumber }}<br>
  - {{ L.T "email.sla.metric" }}: {{ .SLA.Metric }}<br>
  - {{ L.T "email.sla.overdueBy" }}: {{ .SLA.OverdueBy }}
</p>

<p>
    <a href="{{ RootURL }}/inboxes/assigned/conversation/{{ .Conversation.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>


<p>
  {{ L.T "email.regards" }}<br>
  {{ or SiteName "Libredesk" }}
</p>`,
  'Mentioned in conversation': `<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

<p>{{ L.Ts "email.mentioned.intro" "name" .MentionedBy.FullName "referenceNumber" .Conversation.ReferenceNumber }}</p>

<blockquote style="background-color: #f5f5f5; padding: 12px; margin: 16px 0; border-left: 4px solid #ddd;">
{{ .Message.Content }}
</blockquote>

<p>
<a href="{{ RootURL }}/inboxes/mentioned/conversation/{{ .Conversation.UUID }}?scrollTo={{ .Message.UUID }}">{{ L.T "email.viewConversation" }}</a>
</p>

<p>
{{ L.T "email.regards" }}<br>
{{ or SiteName "Libredesk" }}
</p>`,
  'CSAT request': `<p style="margin: 0 0 4px; font-size: 15px; color: #374151; text-align: center; line-height: 1.5;">
  {{ L.Ts "email.csat.resolved" "referenceNumber" (printf "<strong style=\\"color: #111827;\\">#%s</strong>" .Conversation.ReferenceNumber) }}
</p>
<p style="margin: 0 0 28px; font-size: 13px; color: #9ca3af; text-align: center;">
  {{ L.T "email.csat.feedback" }}
</p>
<p style="margin: 0 0 20px; font-size: 14px; font-weight: 600; color: #374151; text-align: center;">
  {{ L.T "email.csat.question" }}
</p>
<!-- Variable CSATUUID is also available -->
<div style="text-align: center; margin: 0 auto; max-width: 400px; font-size: 0;">
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=1" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128546;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; text-transform: uppercase; letter-spacing: 0.05em; margin-top: 4px;">{{ L.T "globals.terms.poor" }}</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=2" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128533;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; text-transform: uppercase; letter-spacing: 0.05em; margin-top: 4px;">{{ L.T "globals.terms.fair" }}</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=3" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128522;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; text-transform: uppercase; letter-spacing: 0.05em; margin-top: 4px;">{{ L.T "globals.terms.good" }}</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=4" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#128515;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; text-transform: uppercase; letter-spacing: 0.05em; margin-top: 4px;">{{ L.T "globals.terms.great" }}</span>
    </a>
  </div>
  <div style="display: inline-block; width: 72px; text-align: center; vertical-align: top; padding: 4px 0;">
    <a href="{{ .CSATLink }}?rating=5" style="text-decoration: none; display: block;">
      <span style="font-size: 34px; display: block; line-height: 1.4;">&#129321;</span>
      <span style="font-size: 10px; display: block; font-weight: 600; color: #b0b5bd; text-transform: uppercase; letter-spacing: 0.05em; margin-top: 4px;">{{ L.T "globals.terms.excellent" }}</span>
    </a>
  </div>
</div>`
}
