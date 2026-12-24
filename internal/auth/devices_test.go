package auth

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openStore(t *testing.T, path string) *Manager {
	t.Helper()
	m, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func issue(t *testing.T, m *Manager) string {
	t.Helper()
	key, _, err := m.Issue("phone", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestDeviceLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	m := openStore(t, path)
	link := issue(t, m)
	checkPrivate := func(secret string) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("unexpected permissions: %v, %v", info, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil || bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("expected only a digest on disk: %v", err)
		}
	}
	checkPrivate(link)
	m = openStore(t, path)
	cookie, err := m.Redeem(link, "")
	if err != nil {
		t.Fatal(err)
	}
	checkPrivate(cookie)
	m = openStore(t, path)
	if _, err := m.Redeem(link, ""); !errors.Is(err, ErrInvalidLink) {
		t.Fatal("link replay after restart")
	}
	d, ok := m.Lookup(cookie)
	if !ok || d.Note != "phone" || d.ID == "" {
		t.Fatal("missing device after restart")
	}
	for _, invalid := range []string{"", link, d.ID, digest(cookie)} {
		if _, ok := m.Lookup(invalid); ok {
			t.Fatal("accepted a non-credential")
		}
	}
	other, err := m.Redeem(issue(t, m), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Revoke(d.ID); err != nil {
		t.Fatal(err)
	}
	m = openStore(t, path)
	if _, ok := m.Lookup(cookie); ok {
		t.Fatal("revoked device allowed")
	}
	if _, ok := m.Lookup(other); !ok || len(m.Devices()) != 1 {
		t.Fatal("other device lost")
	}
}

func TestConcurrentRedemption(t *testing.T) {
	m := openStore(t, filepath.Join(t.TempDir(), "devices.json"))
	link := issue(t, m)
	var wg sync.WaitGroup
	success := make(chan string, 20)
	for range cap(success) {
		wg.Go(func() {
			if secret, err := m.Redeem(link, ""); err == nil {
				success <- secret
			} else if !errors.Is(err, ErrInvalidLink) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(success) != 1 || len(m.Devices()) != 1 {
		t.Fatal("expected exactly one successful exchange")
	}
}

func TestFailedWriteDoesNotChangeAuthorization(t *testing.T) {
	m := openStore(t, filepath.Join(t.TempDir(), "devices.json"))
	link := issue(t, m)
	path := m.path
	m.path = filepath.Dir(path) // renaming a file over a directory must fail
	if key, _, err := m.Issue("", time.Minute); err == nil || key != "" {
		t.Fatal("issued an unpersisted link")
	}
	if secret, err := m.Redeem(link, ""); err == nil || secret != "" || len(m.Devices()) != 0 {
		t.Fatal("returned an unpersisted device")
	}
	m.path = path
	secret, err := m.Redeem(link, "")
	if err != nil {
		t.Fatal("failed write consumed the link", err)
	}
	m.path = filepath.Dir(path)
	if err := m.Revoke(m.Devices()[0].ID); err == nil {
		t.Fatal("unpersisted revocation reported success")
	}
	if _, ok := m.Lookup(secret); !ok {
		t.Fatal("revocation applied only in memory")
	}
}

func TestExpiredLinkAndCorruptStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	m := openStore(t, path)
	m.current.Links[digest("expired")] = invitation{ExpiresAt: time.Now().Add(-time.Minute)}
	if _, err := m.Redeem("expired", ""); !errors.Is(err, ErrInvalidLink) {
		t.Fatal("accepted expired invitation")
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("ignored invalid authorization file")
	}
}
