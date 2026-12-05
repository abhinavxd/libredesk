package crypto

import "testing"

func TestReencrypt(t *testing.T) {
	oldKey := "0123456789abcdef0123456789abcdef"
	newKey := "fedcba9876543210fedcba9876543210"
	enc, err := Encrypt("s3cret", oldKey)
	if err != nil {
		t.Fatal(err)
	}

	out, changed, err := Reencrypt(enc, oldKey, newKey)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if got, err := Decrypt(out, newKey); err != nil || got != "s3cret" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := Decrypt(out, oldKey); err == nil {
		t.Fatal("the old key still decrypts the value")
	}

	// Running again finds it already rotated.
	if again, changed, err := Reencrypt(out, oldKey, newKey); err != nil || changed || again != out {
		t.Fatalf("second run: changed=%v err=%v", changed, err)
	}
	// Plain values are left alone.
	if v, changed, err := Reencrypt("plain", oldKey, newKey); err != nil || changed || v != "plain" {
		t.Fatalf("plain value: %q %v %v", v, changed, err)
	}
	// A value under some third key is an error, not silently kept.
	other, _ := Encrypt("x", "abcdefabcdefabcdefabcdefabcdefab")
	if _, _, err := Reencrypt(other, oldKey, newKey); err != ErrNotOldKey {
		t.Fatalf("third key: %v", err)
	}
}
