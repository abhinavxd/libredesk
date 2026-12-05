package user

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/totp"
	"github.com/zerodha/logf"
)

func newTwoFactorManager(t *testing.T) (*Manager, int) {
	t.Helper()
	db := testutil.NewDB(t, "user_two_factor")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	mgr, err := New(testutil.NewI18n(t), Opts{DB: db, Lo: &lo, EncryptionKey: "0123456789abcdef0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	var id int
	if err := db.Get(&id, `INSERT INTO users (type, email, first_name) VALUES ('agent', 'ana@example.com', 'Ana') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	return mgr, id
}

func setClock(t *testing.T, at time.Time) {
	t.Helper()
	prev := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = prev })
}

func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, err := totp.CodeAt(secret, totp.Step(at))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTwoFactorLifecycle(t *testing.T) {
	m, id := newTwoFactorManager(t)
	t0 := time.Unix(1_800_000_000, 0)
	setClock(t, t0)

	if on, err := m.TwoFactorEnabled(id); err != nil || on {
		t.Fatalf("enabled before setup: %v %v", on, err)
	}
	setup, err := m.BeginTwoFactorSetup(id, "Libredesk", "ana@example.com")
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	_ = m.db.Get(&stored, `SELECT secret FROM user_two_factor WHERE user_id = $1`, id)
	if strings.Contains(stored, setup.Secret) {
		t.Fatal("the secret is stored in clear")
	}
	if on, _ := m.TwoFactorEnabled(id); on {
		t.Fatal("two-factor enforced before the user confirmed a code")
	}
	if _, err := m.EnableTwoFactor(id, "000000"); err == nil {
		t.Fatal("a wrong code enabled two-factor")
	}
	codes, err := m.EnableTwoFactor(id, codeAt(t, setup.Secret, t0))
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != RecoveryCodeCount {
		t.Fatalf("%d recovery codes", len(codes))
	}
	if _, err := m.BeginTwoFactorSetup(id, "Libredesk", "ana@example.com"); err == nil {
		t.Fatal("setup replaced the secret of an enabled account")
	}

	// The code used to enable cannot sign in; the next one can, once.
	if err := m.VerifyTwoFactor(id, codeAt(t, setup.Secret, t0)); err == nil {
		t.Fatal("the enabling code was accepted again")
	}
	t1 := t0.Add(totp.Period)
	setClock(t, t1)
	next := codeAt(t, setup.Secret, t1)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for range 5 {
		wg.Go(func() {
			if m.VerifyTwoFactor(id, next) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("one code signed in %d times", ok)
	}

	// Recovery codes work once each, typed in any case.
	if err := m.VerifyTwoFactor(id, strings.ToUpper(codes[0])); err != nil {
		t.Fatalf("recovery code refused: %v", err)
	}
	if err := m.VerifyTwoFactor(id, codes[0]); err == nil {
		t.Fatal("a recovery code worked twice")
	}
	if st, _ := m.GetTwoFactorStatus(id); !st.Enabled || st.RecoveryCodesLeft != RecoveryCodeCount-1 {
		t.Fatalf("status %+v", st)
	}

	t2 := t1.Add(totp.Period)
	setClock(t, t2)
	fresh, err := m.RegenerateRecoveryCodes(id, codeAt(t, setup.Secret, t2))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.VerifyTwoFactor(id, codes[1]); err == nil {
		t.Fatal("an old recovery code survived regeneration")
	}
	if err := m.VerifyTwoFactor(id, fresh[0]); err != nil {
		t.Fatal(err)
	}

	if err := m.DisableTwoFactor(id); err != nil {
		t.Fatal(err)
	}
	if st, _ := m.GetTwoFactorStatus(id); st.Enabled || st.RecoveryCodesLeft != 0 {
		t.Fatalf("status after disabling %+v", st)
	}
}
