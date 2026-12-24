package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/auth"
)

func TestDeviceAuthorization(t *testing.T) {
	dir := t.TempDir()
	const base = "https://example.com"
	for name, value := range map[string]string{
		"auth_ips.json": `{"ips":[{"ip":"127.0.0.1"}]}`,
		"access.sha256": strings.Repeat("a", 64),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	start := func() *Server {
		mgr, err := auth.Open(filepath.Join(dir, "devices.json"))
		if err != nil {
			t.Fatal(err)
		}
		return NewServer(ServerOptions{BaseURL: base, AuthMgr: mgr})
	}
	s := start()
	ip := "127.0.0.1:12345"
	var cookie *http.Cookie
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, base+path, strings.NewReader(body))
		req.RemoteAddr = ip
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		req.Header.Set("X-Steamauto-Authorize", "1")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(rec, req)
		if rec.Code != want || (want != 404 && rec.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("%s %s: got %d, want %d, headers %v", method, path, rec.Code, want, rec.Header())
		}
		return rec
	}
	for _, path := range []string{"/", "/api/config", "/api/status", "/api/auth/devices", "/app.js", "/styles.css", "/favicon.svg", "/site.webmanifest", "/access", "/auth/old"} {
		request("GET", path, "", 403)
	}
	request("POST", "/auth-link", "", 403)
	request("POST", "/authorize", "bogus", 403)
	if _, err := os.Stat(filepath.Join(dir, "devices.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected initial authorization state")
	}

	// Exercise the handler used exclusively by the local socket.
	form := url.Values{"note": {"my phone"}, "ttl": {"15"}}
	r := httptest.NewRequest("POST", "http://unix/auth-link", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.issueInvitation(w, r)
	var invitation struct {
		URL     string
		Expires time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &invitation); err != nil || !invitation.Expires.After(time.Now()) {
		t.Fatalf("invalid invitation: %v", err)
	}
	token, ok := strings.CutPrefix(invitation.URL, base+"/authorize#")
	if !ok || token == "" {
		t.Fatal("missing fragment token")
	}
	s = start()
	request("GET", "/authorize", "", 200)
	request("GET", "/", "", 403)
	rec := request("POST", "/authorize", token, 204)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected one cookie")
	}
	device := cookies[0]
	if device.Name != deviceCookie || device.Value == token || device.Path != "/" || device.Domain != "" ||
		!device.Secure || !device.HttpOnly || device.SameSite != http.SameSiteLaxMode || device.MaxAge < 86400 || !device.Expires.After(time.Now()) {
		t.Fatal("invalid persistent cookie")
	}
	request("GET", "/", "", 403) // anonymous device on the same network
	request("POST", "/authorize", token, 403)
	cookie = device
	ip = "192.0.2.123:5678"
	s = start()
	request("GET", "/", "", 200)
	request("GET", "/app.js", "", 200)
	request("POST", "/api/auth/link", "", 404)
	request("POST", "/api/auth/ips", "", 404)
	request("POST", "/auth-link", "", 404)
	devices := request("GET", "/api/auth/devices", "", 200)
	if strings.Contains(devices.Body.String(), cookie.Value) || !strings.Contains(devices.Body.String(), "my phone") {
		t.Fatal("device metadata missing or credential exposed")
	}
	id := s.authMgr.Devices()[0].ID
	path := "/api/auth/devices?id=" + id
	cross := httptest.NewRequest("DELETE", base+path, nil)
	cross.AddCookie(cookie)
	cross.Header.Set("Origin", "https://other.example.com")
	w = httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, cross)
	if w.Code != 403 {
		t.Fatal("accepted cross-origin revocation")
	}
	request("DELETE", path, "", 204)
	request("GET", "/", "", 403)
	s = start()
	request("GET", "/", "", 403)
	request("POST", "/authorize", token, 403)
}
