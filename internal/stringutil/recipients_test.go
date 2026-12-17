package stringutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestComputeRecipients(t *testing.T) {
	t.Run("last message incoming carries its to and cc into cc", func(t *testing.T) {
		to, cc, bcc := ComputeRecipients(
			[]string{"contact@example.com"}, []string{"manager@example.com"}, []string{"other@example.com"}, nil,
			"contact@example.com", "support@libredesk.io", "",
			true,
		)
		assert.Equal(t, []string{"contact@example.com"}, to)
		assert.ElementsMatch(t, []string{"manager@example.com", "other@example.com"}, cc)
		assert.Empty(t, bcc)
	})

	t.Run("last message outgoing keeps its to and cc", func(t *testing.T) {
		to, cc, _ := ComputeRecipients(
			nil, []string{"contact@example.com"}, []string{"manager@example.com"}, nil,
			"contact@example.com", "support@libredesk.io", "",
			false,
		)
		assert.Equal(t, []string{"contact@example.com"}, to)
		assert.Equal(t, []string{"manager@example.com"}, cc)
	})

	t.Run("incoming from another address falls back to contact and re-adds contact to cc", func(t *testing.T) {
		to, cc, _ := ComputeRecipients(
			[]string{"teammate@example.com"}, []string{}, []string{}, nil,
			"contact@example.com", "support@libredesk.io", "",
			true,
		)
		assert.Equal(t, []string{"teammate@example.com"}, to)
		assert.Contains(t, cc, "contact@example.com")
	})

	t.Run("outgoing to a third party still reaches the contact", func(t *testing.T) {
		to, cc, _ := ComputeRecipients(
			nil, []string{"teammate@example.com"}, nil, nil,
			"contact@example.com", "support@libredesk.io", "",
			false,
		)
		assert.Equal(t, []string{"teammate@example.com", "contact@example.com"}, to)
		assert.Empty(t, cc)
	})

	t.Run("empty to falls back to contact email", func(t *testing.T) {
		to, _, _ := ComputeRecipients(
			nil, nil, nil, nil,
			"contact@example.com", "support@libredesk.io", "",
			false,
		)
		assert.Equal(t, []string{"contact@example.com"}, to)
	})

	t.Run("inbox addresses and their plus variants are excluded", func(t *testing.T) {
		to, cc, _ := ComputeRecipients(
			[]string{"contact@example.com"},
			[]string{"contact@example.com", "support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@libredesk.io"},
			[]string{"support@libredesk.io", "manager@example.com"}, nil,
			"contact@example.com", "support@libredesk.io", "noreply@libredesk.io",
			true,
		)
		assert.Equal(t, []string{"contact@example.com"}, to)
		assert.Equal(t, []string{"manager@example.com", "contact@example.com"}, cc)
	})

	t.Run("duplicates are removed", func(t *testing.T) {
		_, cc, _ := ComputeRecipients(
			[]string{"contact@example.com"},
			[]string{"manager@example.com"},
			[]string{"manager@example.com", "manager@example.com"}, nil,
			"contact@example.com", "support@libredesk.io", "",
			true,
		)
		assert.Equal(t, []string{"manager@example.com"}, cc)
	})
}

func TestDedupAndExcludePlusVariants(t *testing.T) {
	tests := []struct {
		name      string
		list      []string
		baseEmail string
		expected  []string
	}{
		{
			name:      "removes exact match",
			list:      []string{"other@domain.com", "support@domain.com"},
			baseEmail: "support@domain.com",
			expected:  []string{"other@domain.com"},
		},
		{
			name:      "removes valid UUID v4 plus-addressed variant",
			list:      []string{"other@domain.com", "support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@domain.com"},
			baseEmail: "support@domain.com",
			expected:  []string{"other@domain.com"},
		},
		{
			name:      "removes both exact and UUID v4 plus variant",
			list:      []string{"support@domain.com", "other@domain.com", "support+conv-a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d@domain.com"},
			baseEmail: "support@domain.com",
			expected:  []string{"other@domain.com"},
		},
		{
			name:      "keeps non-conv plus addresses",
			list:      []string{"support+other@domain.com", "other@domain.com"},
			baseEmail: "support@domain.com",
			expected:  []string{"support+other@domain.com", "other@domain.com"},
		},
		{
			name:      "keeps non-UUID conv addresses (user email)",
			list:      []string{"support+conv-21321@domain.com", "other@domain.com"},
			baseEmail: "support@domain.com",
			expected:  []string{"support+conv-21321@domain.com", "other@domain.com"},
		},
		{
			name:      "deduplicates",
			list:      []string{"other@domain.com", "other@domain.com", "another@domain.com"},
			baseEmail: "support@domain.com",
			expected:  []string{"other@domain.com", "another@domain.com"},
		},
		{
			name:      "removes empty strings",
			list:      []string{"", "other@domain.com", ""},
			baseEmail: "support@domain.com",
			expected:  []string{"other@domain.com"},
		},
		{
			name:      "case insensitive base email match",
			list:      []string{"SUPPORT@domain.com", "other@domain.com"},
			baseEmail: "support@domain.com",
			expected:  []string{"other@domain.com"},
		},
		{
			name:      "empty list",
			list:      []string{},
			baseEmail: "support@domain.com",
			expected:  []string{},
		},
		{
			name:      "empty inboxEmail preserves all non-empty emails",
			list:      []string{"user@example.com", "other@domain.com"},
			baseEmail: "",
			expected:  []string{"user@example.com", "other@domain.com"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := DedupAndExcludePlusVariants(tt.list, tt.baseEmail)
			if len(result) != len(tt.expected) {
				t.Errorf("got len %d, want %d", len(result), len(tt.expected))
				return
			}
			for i := range result {
				if result[i] != tt.expected[i] {
					t.Errorf("at index %d got %s, want %s", i, result[i], tt.expected[i])
				}
			}
		})
	}
}

func TestExtractAddress(t *testing.T) {
	t.Run("extracts an exact match and preserves order of the rest", func(t *testing.T) {
		found, rest, ok := ExtractAddress(
			[]string{"manager@example.com", "contact@example.com", "other@example.com"},
			"contact@example.com",
		)
		assert.True(t, ok)
		assert.Equal(t, "contact@example.com", found)
		assert.Equal(t, []string{"manager@example.com", "other@example.com"}, rest)
	})

	t.Run("matches case-insensitively across conv plus variants", func(t *testing.T) {
		found, rest, ok := ExtractAddress(
			[]string{"manager@example.com", "Contact+conv-3f2504e0-4f89-41d3-9a0c-0305e82c3301@Example.com"},
			"contact@example.com",
		)
		assert.True(t, ok)
		assert.Equal(t, "Contact+conv-3f2504e0-4f89-41d3-9a0c-0305e82c3301@Example.com", found)
		assert.Equal(t, []string{"manager@example.com"}, rest)
	})

	t.Run("returns the list unchanged when nothing matches", func(t *testing.T) {
		found, rest, ok := ExtractAddress([]string{"manager@example.com"}, "contact@example.com")
		assert.False(t, ok)
		assert.Empty(t, found)
		assert.Equal(t, []string{"manager@example.com"}, rest)
	})
}
