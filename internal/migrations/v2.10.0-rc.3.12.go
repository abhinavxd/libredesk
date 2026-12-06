package migrations

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// localizedTemplate is a built-in notification template whose text now comes from the i18n
// files, so the emails follow the app language.
type localizedTemplate struct {
	name    string
	body    string
	subject string
	// The English subject and the SHA-256 of every English body Libredesk has shipped, with
	// whitespace removed: only a template still equal to one of them is replaced.
	oldSubject string
	oldBodies  []string
}

var localizedTemplates = []localizedTemplate{
	{
		name: "Conversation assigned",
		body: `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</div>

`,
		subject:    `{{ L.T "email.assigned.subject" }}`,
		oldSubject: "New conversation assigned to you",
		oldBodies:  []string{"2d97887ce59d601da7588b3bbf4e0e7582db172df0aa8316bc6109f5a5cd5fb3"},
	},
	{
		name: "New reply from contact",
		body: `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</div>

`,
		subject:    `{{ L.Ts "email.newReply.subject" "referenceNumber" .Conversation.ReferenceNumber }}`,
		oldSubject: "New reply on conversation #{{ .Conversation.ReferenceNumber }}",
		oldBodies:  []string{"9ed6f0d6f10a443fa3b96f50339a02a7499628940713e195e849995754fb6c9c"},
	},
	{
		name: "New reply on participating conversation",
		body: `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</div>

`,
		subject:    `{{ L.Ts "email.newReply.subject" "referenceNumber" .Conversation.ReferenceNumber }}`,
		oldSubject: "New reply on conversation #{{ .Conversation.ReferenceNumber }}",
		oldBodies:  []string{"5edfa6ad1dd2942917dd57b0eb895df3e18ba6f77886b7033bdee832ff95e634"},
	},
	{
		name: "Conversation reopened",
		body: `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</div>

`,
		subject:    `{{ L.Ts "email.reopened.subject" "referenceNumber" .Conversation.ReferenceNumber }}`,
		oldSubject: "Conversation #{{ .Conversation.ReferenceNumber }} reopened",
		oldBodies:  []string{"b545361cbd6eecaa5c1640f2975dbdb27e1eb2dda058a99ee5a2643a4a83d351"},
	},
	{
		name: "SLA breach warning",
		body: `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</p>

`,
		subject:    `{{ L.Ts "email.sla.warning.subject" "referenceNumber" .Conversation.ReferenceNumber "metric" .SLA.Metric }}`,
		oldSubject: "SLA Alert: Conversation {{ .Conversation.ReferenceNumber }} is approaching SLA deadline for {{ .SLA.Metric }}",
		oldBodies:  []string{"1b75f0b0096dddc1dbc6a97c605bc3afa9aa5dd1ada13d31c43291929930a87b", "b1da2dd635eb1bb79e676b40d9f1ff8408ec2974c2ba32e8ce797325ab841409"},
	},
	{
		name: "SLA breached",
		body: `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</p>

`,
		subject:    `{{ L.Ts "email.sla.breached.subject" "referenceNumber" .Conversation.ReferenceNumber "metric" .SLA.Metric }}`,
		oldSubject: "Urgent: SLA Breach for Conversation {{ .Conversation.ReferenceNumber }} for {{ .SLA.Metric }}",
		oldBodies:  []string{"788d742d5b2e42ff1d4629ad76093602dd3e2207ab838717243718f1685f2400", "c17eea5f92faeb233d3a024e1cbdc7176b0481365a4db045a4319c397f528c92"},
	},
	{
		name: "Mentioned in conversation",
		body: `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</p>
`,
		subject:    `{{ L.Ts "email.mentioned.subject" "name" .MentionedBy.FullName "referenceNumber" .Conversation.ReferenceNumber }}`,
		oldSubject: "{{ .MentionedBy.FullName }} mentioned you in conversation #{{ .Conversation.ReferenceNumber }}",
		oldBodies:  []string{"a62b6f41da4f4ca9be3141a35fd32c99872adc4542483e9c53356e41cd2a1c6c", "e3ea25df3dfd193975b83d159b5a5855878b6f2a1273235688054ebfd34cf77c"},
	},
	{
		name: "CSAT request",
		body: `
<p style="margin: 0 0 4px; font-size: 15px; color: #374151; text-align: center; line-height: 1.5;">
  {{ L.Ts "email.csat.resolved" "referenceNumber" (printf "<strong style=\"color: #111827;\">#%s</strong>" .Conversation.ReferenceNumber) }}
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
</div>
`,
		subject:    ``,
		oldSubject: "",
		oldBodies:  []string{"6e5b3f501f8c933b4a05dec95a65ee5270c3a85e4b18e8c12b5572cb7ff664c6"},
	},
}

// textHash is the hex SHA-256 of s with all whitespace removed.
func textHash(s string) string {
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(s), "")))
	return hex.EncodeToString(sum[:])
}

// V2_10_0_RC3_12 switches the built-in notification templates to translated text. A body or
// subject an admin has changed is kept as it is.
func V2_10_0_RC3_12(tx *sqlx.Tx, _ stuffbin.FileSystem, _ *koanf.Koanf) error {
	for _, tpl := range localizedTemplates {
		var rows []struct {
			ID      int    `db:"id"`
			Body    string `db:"body"`
			Subject string `db:"subject"`
		}
		if err := tx.Select(&rows, `SELECT id, body, COALESCE(subject, '') AS subject FROM templates
			WHERE type = 'email_notification' AND is_builtin AND name = $1`, tpl.name); err != nil {
			return err
		}
		for _, row := range rows {
			body, subject := row.Body, row.Subject
			for _, h := range tpl.oldBodies {
				if textHash(body) == h {
					body = tpl.body
					break
				}
			}
			if subject == tpl.oldSubject {
				subject = tpl.subject
			}
			if body != row.Body {
				if _, err := tx.Exec(`UPDATE templates SET body = $1, updated_at = NOW() WHERE id = $2`, body, row.ID); err != nil {
					return err
				}
			}
			if subject != row.Subject {
				if _, err := tx.Exec(`UPDATE templates SET subject = $1, updated_at = NOW() WHERE id = $2`, subject, row.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
