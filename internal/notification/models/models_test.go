package models

import "testing"

func TestDefaultEnabled(t *testing.T) {
	tests := []struct {
		name    string
		nType   NotificationType
		channel NotificationChannel
		want    bool
	}{
		{"assignment in-app", NotificationTypeAssignment, NotificationChannelInApp, true},
		{"assignment email", NotificationTypeAssignment, NotificationChannelEmail, true},
		{"mention push", NotificationTypeMention, NotificationChannelPush, true},
		{"new reply in-app", NotificationTypeNewReply, NotificationChannelInApp, false},
		{"new reply email", NotificationTypeNewReply, NotificationChannelEmail, false},
		{"new reply push", NotificationTypeNewReply, NotificationChannelPush, true},
		{"new reply participating email", NotificationTypeNewReplyParticipating, NotificationChannelEmail, false},
		{"new reply participating push", NotificationTypeNewReplyParticipating, NotificationChannelPush, true},
		{"unassigned message in-app", NotificationTypeUnassignedMessage, NotificationChannelInApp, true},
		{"unassigned message email", NotificationTypeUnassignedMessage, NotificationChannelEmail, false},
		{"unassigned message push", NotificationTypeUnassignedMessage, NotificationChannelPush, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DefaultEnabled(tt.nType, tt.channel); got != tt.want {
				t.Fatalf("DefaultEnabled(%q, %q) = %v, want %v", tt.nType, tt.channel, got, tt.want)
			}
		})
	}
}

func TestUnassignedMessageIsReplyType(t *testing.T) {
	if !IsReply(NotificationTypeUnassignedMessage) {
		t.Fatal("unassigned message must use the reply delivery rules")
	}
}
