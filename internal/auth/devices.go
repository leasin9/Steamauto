package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrInvalidLink = errors.New("授权链接无效、已使用或已过期")

type Device struct {
	ID        string    `json:"id"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

type invitation struct {
	Note      string    `json:"note"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Both maps are keyed by digests. Neither the file nor a public device ID
// contains a credential that can be presented to the console.
type state struct {
	Links   map[string]invitation `json:"links"`
	Devices map[string]Device     `json:"devices"`
}

type Manager struct {
	mu      sync.RWMutex
	path    string
	current state
}

func Open(path string) (*Manager, error) {
	m := &Manager{path: path}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		m.current = state{Links: make(map[string]invitation), Devices: make(map[string]Device)}
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &m.current); err != nil {
		return nil, err
	}
	if m.current.Links == nil || m.current.Devices == nil {
		return nil, errors.New("设备授权文件格式错误")
	}
	return m, nil
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// The running server is the sole writer. Publish a new snapshot only after
// both link consumption and device registration have committed together.
func (m *Manager) commitLocked(next state) error {
	f, err := os.CreateTemp(filepath.Dir(m.path), ".devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(next)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), m.path); err != nil {
		return err
	}
	m.current = next
	return nil
}

func (m *Manager) Issue(note string, ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		return "", time.Time{}, errors.New("授权链接有效期必须大于零")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	next := m.current
	next.Links = maps.Clone(next.Links)
	maps.DeleteFunc(next.Links, func(_ string, link invitation) bool {
		return !now.Before(link.ExpiresAt)
	})
	secret := rand.Text()
	expires := now.Add(ttl)
	next.Links[digest(secret)] = invitation{Note: strings.TrimSpace(note), ExpiresAt: expires}
	if err := m.commitLocked(next); err != nil {
		return "", time.Time{}, err
	}
	return secret, expires, nil
}

func (m *Manager) Redeem(secret, previousCookie string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := digest(secret)
	link, ok := m.current.Links[key]
	now := time.Now()
	if !ok || !now.Before(link.ExpiresAt) {
		return "", ErrInvalidLink
	}

	next := state{Links: maps.Clone(m.current.Links), Devices: maps.Clone(m.current.Devices)}
	delete(next.Links, key)
	// Opening another invitation in this browser replaces its old credential.
	delete(next.Devices, digest(previousCookie))
	cookie := rand.Text()
	next.Devices[digest(cookie)] = Device{ID: rand.Text(), Note: link.Note, CreatedAt: now}
	if err := m.commitLocked(next); err != nil {
		return "", err
	}
	return cookie, nil
}

func (m *Manager) Lookup(cookie string) (Device, bool) {
	if cookie == "" {
		return Device{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	device, ok := m.current.Devices[digest(cookie)]
	return device, ok
}

func (m *Manager) Devices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()
	devices := make([]Device, 0, len(m.current.Devices))
	for _, d := range m.current.Devices {
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool {
		return devices[i].CreatedAt.After(devices[j].CreatedAt)
	})
	return devices
}

func (m *Manager) Revoke(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, d := range m.current.Devices {
		if d.ID == id {
			next := m.current
			next.Devices = maps.Clone(next.Devices)
			delete(next.Devices, key)
			return m.commitLocked(next)
		}
	}
	return os.ErrNotExist
}
