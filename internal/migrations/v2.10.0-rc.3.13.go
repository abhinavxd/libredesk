package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// unassignedMessageTemplateBody is the built-in email for a message in a conversation no agent has taken.
const unassignedMessageTemplateBody = `
<p>{{ L.Ts "email.greeting" "name" .Recipient.FirstName }}</p>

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
</div>

`

const unassignedMessageTemplateSubject = `{{ L.Ts "email.unassignedMessage.subject" "referenceNumber" .Conversation.ReferenceNumber }}`

// V2_10_0_RC3_13 adds the notification for messages in conversations no agent has taken yet.
func V2_10_0_RC3_13(tx *sqlx.Tx, _ stuffbin.FileSystem, _ *koanf.Koanf) error {
	if _, err := tx.Exec(`ALTER TYPE user_notification_type ADD VALUE IF NOT EXISTS 'unassigned_message'`); err != nil {
		return err
	}
	_, err := tx.Exec(`
		INSERT INTO templates ("type", body, is_default, "name", subject, is_builtin)
		SELECT 'email_notification'::template_type, $1, false, 'New message on unassigned conversation', $2, true
		WHERE NOT EXISTS (SELECT 1 FROM templates WHERE "name" = 'New message on unassigned conversation')`,
		unassignedMessageTemplateBody, unassignedMessageTemplateSubject)
	return err
}
