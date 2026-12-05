package media

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/antivirus"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

type fakeScanner struct {
	res     antivirus.Result
	err     error
	scanned []string
}

func (f *fakeScanner) Scan(_ context.Context, r io.Reader) (antivirus.Result, error) {
	b, _ := io.ReadAll(r)
	f.scanned = append(f.scanned, string(b))
	return f.res, f.err
}

type memStore struct{ put map[string]string }

func (s *memStore) Put(name, _ string, content io.ReadSeeker) (string, error) {
	b, err := io.ReadAll(content)
	s.put[name] = string(b)
	return name, err
}
func (s *memStore) Delete(string) error                                  { return nil }
func (s *memStore) GetURL(string, string, string) string                 { return "" }
func (s *memStore) GetBlob(string) ([]byte, error)                       { return nil, nil }
func (s *memStore) Name() string                                         { return "mem" }
func (s *memStore) SignedURLValidator() func(string, string, int64) bool { return nil }

func TestUploadScansFiles(t *testing.T) {
	lo := logf.New(logf.Opts{})
	newManager := func(sc Scanner, failClosed bool) (*Manager, *memStore) {
		store := &memStore{put: map[string]string{}}
		return &Manager{store: store, lo: &lo, i18n: testutil.NewI18n(t), scanner: sc, failClosed: failClosed}, store
	}

	// A clean file is stored whole: the scan rewinds it.
	clean := &fakeScanner{}
	m, store := newManager(clean, false)
	if _, _, err := m.Upload("a", "text/plain", strings.NewReader("hola")); err != nil {
		t.Fatal(err)
	}
	if store.put["a"] != "hola" || len(clean.scanned) != 1 || clean.scanned[0] != "hola" {
		t.Fatalf("clean file: stored %q, scanned %q", store.put["a"], clean.scanned)
	}
	// Thumbnails are made from scanned images and are not scanned again.
	if _, _, err := m.Upload("thumb_a", "text/plain", strings.NewReader("hola")); err != nil || len(clean.scanned) != 1 {
		t.Fatalf("thumbnail: %v, scanned %d", err, len(clean.scanned))
	}

	// A file with a virus is refused with a 400 that says what was found.
	m, store = newManager(&fakeScanner{res: antivirus.Result{Infected: true, Signature: "Eicar"}}, false)
	_, _, err := m.Upload("b", "text/plain", strings.NewReader("virus"))
	var env envelope.Error
	if !errors.As(err, &env) || env.ErrorType != envelope.InputError || !IsInfected(err) || len(store.put) != 0 {
		t.Fatalf("infected file: %v, stored %v", err, store.put)
	}

	// With the antivirus down, files are stored unless fail_closed is on.
	down := &fakeScanner{err: errors.New("connection refused")}
	m, store = newManager(down, false)
	if _, _, err := m.Upload("c", "text/plain", strings.NewReader("x")); err != nil || store.put["c"] != "x" {
		t.Fatalf("fail open: %v", err)
	}
	m, store = newManager(down, true)
	_, _, err = m.Upload("d", "text/plain", strings.NewReader("x"))
	if err == nil || IsInfected(err) || len(store.put) != 0 {
		t.Fatalf("fail closed: %v, stored %v", err, store.put)
	}

	// Without an antivirus nothing changes.
	m, store = newManager(nil, true)
	if _, _, err := m.Upload("e", "text/plain", strings.NewReader("x")); err != nil || store.put["e"] != "x" {
		t.Fatalf("no scanner: %v", err)
	}
	if IsInfected(errors.New("other")) {
		t.Fatal("IsInfected on an unrelated error")
	}
}
