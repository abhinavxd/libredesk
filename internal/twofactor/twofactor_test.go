package twofactor

import (
	"errors"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/logf"
)

func TestMatchStep(t *testing.T) {
	now := time.Unix(59, 0)
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	step, ok := matchStep(secret, "287082", now, -1)
	if !ok || step != 1 {
		t.Fatalf("RFC code rejected: %d %v", step, ok)
	}
	if _, ok := matchStep(secret, "287082", now, 1); ok {
		t.Fatal("accepted reused code")
	}
	for _, code := range []string{"", "0", "000000", "-287082", "2870820", "abcdef", "28708 "} {
		if _, ok := matchStep(secret, code, now, -1); ok {
			t.Errorf("accepted invalid code %q", code)
		}
	}
	if _, ok := matchStep(secret, "287082", now.Add(2*time.Minute), -1); ok {
		t.Fatal("accepted expired code")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 10 || len(hashes) != 10 {
		t.Fatal("expected ten codes")
	}
	seen := map[string]bool{}
	for i, code := range codes {
		if len(code) != 35 || seen[code] {
			t.Fatal("invalid or duplicate recovery code")
		}
		seen[code] = true
		if recoveryHash(code) != hashes[i] || code == hashes[i] {
			t.Fatal("recovery hash mismatch")
		}
	}
}

func TestRecoveryAfterKeyRotation(t *testing.T) {
	db := testutil.NewDB(t, "twofactor_key_rotation")
	lo := logf.New(logf.Opts{})
	m, err := New(db, "01234567890123456789012345678901", testutil.NewI18n(t), &lo)
	require.NoError(t, err)
	var id int
	require.NoError(t, db.Get(&id, `INSERT INTO users (type, first_name, last_name, email)
		VALUES ('agent', 'Test', 'Agent', 'agent@example.com') RETURNING id`))
	setup, err := m.BeginSetup(id, "agent@example.com")
	require.NoError(t, err)
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	require.NoError(t, err)
	codes, err := m.ConfirmSetup(id, code)
	require.NoError(t, err)

	m.key = "12345678901234567890123456789012"
	require.NoError(t, m.VerifyLogin(id, codes[0], acceptLogin))
	status, err := m.Status(id)
	require.NoError(t, err)
	require.Equal(t, recoveryCodeCount-1, status.RecoveryCodesRemaining)

	var rejected envelope.Error
	for range maxAttempts - 1 {
		require.ErrorAs(t, m.VerifyLogin(id, codes[0], acceptLogin), &rejected)
		require.Equal(t, envelope.InputError, rejected.ErrorType)
	}
	require.ErrorAs(t, m.VerifyLogin(id, "invalid", acceptLogin), &rejected)
	require.Equal(t, envelope.RateLimitError, rejected.ErrorType)
	require.ErrorAs(t, m.VerifyLogin(id, codes[1], acceptLogin), &rejected)
	require.Equal(t, envelope.RateLimitError, rejected.ErrorType)
}

func TestRecoveryCodeSurvivesPendingLoginFailure(t *testing.T) {
	m, _, id := newTestManager(t, "twofactor_pending_login")
	codes := enroll(t, m, id)
	for _, code := range codes[:len(codes)-1] {
		require.NoError(t, m.VerifyLogin(id, code, acceptLogin))
	}

	last := codes[len(codes)-1]
	expired := errors.New("pending login expired")
	require.ErrorIs(t, m.VerifyLogin(id, last, func() error { return expired }), expired)
	require.NoError(t, m.VerifyLogin(id, last, acceptLogin))
	require.Error(t, m.VerifyLogin(id, last, func() error {
		t.Fatal("a reused code consumed the pending login")
		return nil
	}))
}

func acceptLogin() error { return nil }
