package web

import (
	_ "embed"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/auth"
)

const deviceCookie = "__Host-steamauto-device"

//go:embed authorize.html
var invitationPage string

// Registered exclusively on the local management socket.
func (s *Server) issueInvitation(w http.ResponseWriter, r *http.Request) {
	minutes, err := strconv.Atoi(r.PostFormValue("ttl"))
	if err != nil || minutes < 1 || int64(minutes) > (1<<63-1)/int64(time.Minute) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "授权链接有效分钟数无效"})
		return
	}
	token, expires, err := s.authMgr.Issue(r.PostFormValue("note"), time.Duration(minutes)*time.Minute)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"url":        s.baseURL + "/authorize#" + token,
		"expires_at": expires.Format(time.RFC3339),
	})
}

func (s *Server) showInvitation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	io.WriteString(w, invitationPage)
}

func credential(r *http.Request) string {
	c, err := r.Cookie(deviceCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func rememberDevice(w http.ResponseWriter, secret string) {
	const lifetime = 365 * 24 * time.Hour
	http.SetCookie(w, &http.Cookie{
		Name: deviceCookie, Value: secret, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(lifetime.Seconds()), Expires: time.Now().Add(lifetime),
	})
}

func (s *Server) redeemInvitation(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Steamauto-Authorize") != "1" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	token, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
	if err != nil || len(token) == 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	secret, err := s.authMgr.Redeem(string(token), credential(r))
	if errors.Is(err, auth.ErrInvalidLink) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err != nil {
		s.log.Error("Auth", "保存设备授权失败: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	rememberDevice(w, secret)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requireDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secret := credential(r)
		if _, ok := s.authMgr.Lookup(secret); !ok {
			const message = "此浏览器尚未授权。请在服务器上运行 ./steamauto auth-link，然后用此浏览器打开生成的一次性链接。"
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": message})
			} else {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>访问未授权 · Steamauto</title>
<body style="background:#101114;color:#e8eaed;font:16px/1.7 system-ui;margin:12vh auto;padding:24px;max-width:440px">
<h2>403 · 访问未授权</h2><p>`+message+`</p></body></html>`)
			}
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			rememberDevice(w, secret)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	current, ok := s.authMgr.Lookup(credential(r))
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"current_id": current.ID, "devices": s.authMgr.Devices()})
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if err := s.authMgr.Revoke(id); errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "设备不存在"})
			return
		} else if err != nil {
			s.log.Error("Auth", "撤销设备授权失败: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "撤销失败，请查看服务日志"})
			return
		}
		if id == current.ID {
			http.SetCookie(w, &http.Cookie{Name: deviceCookie, Path: "/", Secure: true, HttpOnly: true, MaxAge: -1})
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
