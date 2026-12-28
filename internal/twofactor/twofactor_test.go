package twofactor

import (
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

func TestLockFor(t *testing.T) {
	for attempts, want := range map[int]time.Duration{
		0:               5 * time.Minute,
		maxAttempts:     5 * time.Minute,
		maxAttempts + 1: 10 * time.Minute,
		maxAttempts + 2: 20 * time.Minute,
		maxAttempts + 3: 40 * time.Minute,
		maxAttempts + 4: time.Hour,
		maxAttempts + 5: time.Hour,
		1000:            time.Hour,
	} {
		require.Equal(t, want, lockFor(attempts), "attempts=%d", attempts)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := newRecoveryCodes()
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
	require.NoError(t, m.VerifyLogin(id, codes[0]))
	status, err := m.Status(id)
	require.NoError(t, err)
	require.Equal(t, recoveryCodeCount-1, status.RecoveryCodesRemaining)

	var rejected envelope.Error
	for range maxAttempts - 1 {
		require.ErrorAs(t, m.VerifyLogin(id, codes[0]), &rejected)
		require.Equal(t, envelope.InputError, rejected.ErrorType)
	}
	require.ErrorAs(t, m.VerifyLogin(id, "invalid"), &rejected)
	require.Equal(t, envelope.RateLimitError, rejected.ErrorType)
	require.ErrorAs(t, m.VerifyLogin(id, codes[1]), &rejected)
	require.Equal(t, envelope.RateLimitError, rejected.ErrorType)
}
