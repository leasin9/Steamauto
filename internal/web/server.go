package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/auth"
	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
	"github.com/Steamauto/Steamauto-go/internal/notify"
	"github.com/Steamauto/Steamauto-go/internal/steam"
	"github.com/Steamauto/Steamauto-go/internal/store"
	"github.com/Steamauto/Steamauto-go/internal/uu"
	"github.com/Steamauto/Steamauto-go/internal/worker"
)

type Server struct {
	listenAddr string
	baseURL    string
	adminSock  string
	tlsCert    tls.Certificate

	authMgr  *auth.Manager
	cfgStore *config.Store
	log      *logger.Logger
	notifier *notify.Notifier
	steam    *steam.Client
	uu       *uu.Client
	monitor  *store.MonitorStore
	workers  *worker.Manager

	httpServer  *http.Server
	adminServer *http.Server
}

type ServerOptions struct {
	ListenAddr        string
	BaseURL           string
	AdminSock         string
	TLSCert           tls.Certificate
	CertFile, KeyFile string
	AuthMgr           *auth.Manager
	CfgStore          *config.Store
	Log               *logger.Logger
	Notifier          *notify.Notifier
	Steam             *steam.Client
	UU                *uu.Client
	Monitor           *store.MonitorStore
	Workers           *worker.Manager
}

func NewServer(opts ServerOptions) *Server {
	s := &Server{
		listenAddr: opts.ListenAddr,
		baseURL:    strings.TrimRight(opts.BaseURL, "/"),
		adminSock:  opts.AdminSock,
		tlsCert:    opts.TLSCert,
		authMgr:    opts.AuthMgr,
		cfgStore:   opts.CfgStore,
		log:        opts.Log,
		notifier:   opts.Notifier,
		steam:      opts.Steam,
		uu:         opts.UU,
		monitor:    opts.Monitor,
		workers:    opts.Workers,
	}

	mux := http.NewServeMux()
	// Protected API endpoints
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/steam/login", s.handleSteamLogin)
	mux.HandleFunc("/api/steam/refresh", s.handleSteamRefresh)
	mux.HandleFunc("/api/steam/logout", s.handleSteamLogout)
	mux.HandleFunc("/api/uu/sms/start", s.handleUUSMSStart)
	mux.HandleFunc("/api/uu/sms/complete", s.handleUUSMSComplete)
	mux.HandleFunc("/api/uu/token", s.handleUUTokenLogin)
	mux.HandleFunc("/api/uu/logout", s.handleUULogout)
	mux.HandleFunc("/api/monitor", s.handleMonitor)
	mux.HandleFunc("/api/monitor/sync", s.handleMonitorSync)
	mux.HandleFunc("/api/logs", s.handleLogs)
	mux.HandleFunc("/api/notify/test", s.handleNotifyTest)

	mux.HandleFunc("/api/auth/devices", s.handleDevices)
	mux.Handle("/api/", http.NotFoundHandler())

	subFS, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(subFS)))

	// Only the invitation landing page and exchange are public.
	public := http.NewServeMux()
	public.HandleFunc("GET /authorize", s.showInvitation)
	public.HandleFunc("POST /authorize", s.redeemInvitation)
	public.Handle("/", s.requireDevice(mux))

	s.httpServer = &http.Server{
		Addr:    s.listenAddr,
		Handler: securityHeaders(http.NewCrossOriginProtection().Handler(public)),
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{s.tlsCert},
		},
		ReadHeaderTimeout: 10 * time.Second,
	}

	if opts.CertFile != "" && opts.KeyFile != "" {
		// Refresh the certificate on demand, retaining the last working pair during renewal.
		cfg := s.httpServer.TLSConfig
		cfg.Certificates = nil
		var mu sync.Mutex
		current, nextCheck := &s.tlsCert, time.Now().Add(time.Minute)
		cfg.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			mu.Lock()
			defer mu.Unlock()
			if time.Now().After(nextCheck) {
				nextCheck = time.Now().Add(time.Minute)
				if pair, err := tls.LoadX509KeyPair(opts.CertFile, opts.KeyFile); err == nil {
					current = &pair
				} else {
					s.log.Warn("TLS", "重新加载证书失败: %v", err)
				}
			}
			return current, nil
		}
	}
	return s
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Start() error {
	ln, err := tls.Listen("tcp", s.listenAddr, s.httpServer.TLSConfig)
	if err != nil {
		return err
	}
	if s.adminSock != "" {
		if err := s.startAdminSocket(); err != nil {
			ln.Close()
			return fmt.Errorf("启动本地管理 Socket 失败: %w", err)
		}
	}
	go func() {
		if err := s.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Error("Web", "HTTPS 服务异常退出: %v", err)
		}
	}()
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	if s.adminServer != nil {
		_ = s.adminServer.Shutdown(ctx)
	}
	return s.httpServer.Shutdown(ctx)
}

func (s *Server) startAdminSocket() error {
	// A second server must not take over a running instance's socket.
	if info, err := os.Lstat(s.adminSock); err == nil && info.Mode()&os.ModeSocket != 0 {
		conn, err := net.DialTimeout("unix", s.adminSock, time.Second)
		if err == nil {
			conn.Close()
			return errors.New("已有服务使用此数据目录")
		}
		if errors.Is(err, syscall.ECONNREFUSED) {
			if err := os.Remove(s.adminSock); err != nil {
				return err
			}
		}
	}
	ln, err := net.Listen("unix", s.adminSock)
	if err != nil {
		return err
	}
	if err := os.Chmod(s.adminSock, 0o600); err != nil {
		ln.Close()
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth-link", s.issueInvitation)
	s.adminServer = &http.Server{Handler: mux, ReadTimeout: 5 * time.Second}
	go func() {
		if err := s.adminServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Error("Web", "本地管理 Socket 异常退出: %v", err)
		}
	}()
	return nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"steam":    s.steam.Status(),
		"uu":       s.uu.Status(),
		"workers":  s.workers.States(),
		"base_url": s.baseURL,
		"now":      time.Now().Unix(),
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.cfgStore.Get()
		// Mask secrets in GET response; user can leave blank on save to preserve existing values.
		resp := cfg
		resp.Steam.Password = ""
		resp.Steam.SharedSecret = ""
		resp.Steam.IdentitySecret = ""
		resp.UUToken = ""
		writeJSON(w, http.StatusOK, map[string]any{
			"config":                    resp,
			"has_steam_password":        cfg.Steam.Password != "",
			"has_steam_shared_secret":   cfg.Steam.SharedSecret != "",
			"has_steam_identity_secret": cfg.Steam.IdentitySecret != "",
			"has_uu_token":              cfg.UUToken != "",
		})
	case http.MethodPut, http.MethodPost:
		var req config.AppConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的 JSON 格式"})
			return
		}
		err := s.cfgStore.Update(func(c *config.AppConfig) {
			c.Proxy = req.Proxy
			c.Notify = req.Notify
			c.UUAutoAccept = req.UUAutoAccept
			c.UUAutoLease = req.UUAutoLease
			c.UUAutoSell = req.UUAutoSell
			c.SteamAutoAccept = req.SteamAutoAccept
			c.MonitorSync = req.MonitorSync
			c.LogLevel = req.LogLevel
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		opID := s.log.Begin("Web", "保存配置并热重载后台任务")
		s.workers.ReloadAsyncWithLog(opID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleSteamLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		MaFile         string `json:"mafile"`
		Username       string `json:"steam_username"`
		Password       string `json:"steam_password"`
		SharedSecret   string `json:"shared_secret"`
		IdentitySecret string `json:"identity_secret"`
		DeviceID       string `json:"device_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	cur := s.cfgStore.Get()
	acc := config.SteamAccountConfig{
		Username:       strings.TrimSpace(req.Username),
		Password:       req.Password,
		SharedSecret:   strings.TrimSpace(req.SharedSecret),
		IdentitySecret: strings.TrimSpace(req.IdentitySecret),
		DeviceID:       strings.TrimSpace(req.DeviceID),
	}

	if strings.TrimSpace(req.MaFile) != "" {
		mf, err := steam.ParseMaFile(req.MaFile)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if mf.Username != "" {
			acc.Username = mf.Username
		}
		acc.SharedSecret = mf.SharedSecret
		acc.IdentitySecret = mf.IdentitySecret
		if mf.DeviceID != "" {
			acc.DeviceID = mf.DeviceID
		}
		if acc.Username != "" && mf.SteamID != "" && (mf.AccessToken != "" || mf.RefreshToken != "") {
			s.steam.SeedTokenCache(acc.Username, mf.SteamID, mf.AccessToken, mf.RefreshToken)
		}
	}

	// Allow omitting unchanged secrets when re-logging in
	if acc.Username == "" {
		acc.Username = cur.Steam.Username
	}
	if acc.Password == "" && acc.Username == cur.Steam.Username {
		acc.Password = cur.Steam.Password
	}
	if acc.SharedSecret == "" {
		acc.SharedSecret = cur.Steam.SharedSecret
	}
	if acc.IdentitySecret == "" {
		acc.IdentitySecret = cur.Steam.IdentitySecret
	}
	if acc.DeviceID == "" && acc.Username == cur.Steam.Username {
		acc.DeviceID = cur.Steam.DeviceID
	}

	if err := s.steam.Login(acc, cur.Proxy); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	_ = s.cfgStore.Update(func(c *config.AppConfig) {
		c.Steam = acc
	})
	s.workers.ReloadAsync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "steam": s.steam.Status()})
}

func (s *Server) handleSteamRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.steam.RefreshIfNeeded(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "steam": s.steam.Status()})
}

func (s *Server) handleSteamLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.steam.Logout()
	s.workers.ReloadAsync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUUSMSStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Phone string `json:"phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	res, err := s.uu.StartSMSLogin(req.Phone)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUUSMSComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Phone     string `json:"phone"`
		Code      string `json:"code"`
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	token, devToken, err := s.uu.CompleteSMSLogin(req.Phone, req.Code, req.SessionID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	_ = s.cfgStore.Update(func(c *config.AppConfig) {
		c.UUToken = token
		c.UUDeviceToken = devToken
	})
	s.workers.ReloadAsync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uu": s.uu.Status()})
}

func (s *Server) handleUUTokenLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Token       string `json:"token"`
		DeviceToken string `json:"device_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	if err := s.uu.LoginWithToken(req.Token, req.DeviceToken); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	_ = s.cfgStore.Update(func(c *config.AppConfig) {
		c.UUToken = strings.TrimSpace(req.Token)
		c.UUDeviceToken = strings.TrimSpace(req.DeviceToken)
	})
	s.workers.ReloadAsync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uu": s.uu.Status()})
}

func (s *Server) handleUULogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.uu.Logout()
	_ = s.cfgStore.Update(func(c *config.AppConfig) {
		c.UUToken = ""
	})
	s.workers.ReloadAsync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) monitorView(r *http.Request) any {
	if r.URL.Query().Get("view") == "stats" {
		return s.monitor.Stats()
	}
	if r.URL.Query().Get("view") == "summary" {
		return s.monitor.Summary()
	}
	return s.monitor.Snapshot()
}

func (s *Server) handleMonitor(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.monitorView(r))
}

func (s *Server) handleMonitorSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.workers.SyncPortfolioNow(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "monitor": s.monitorView(r)})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	level := r.URL.Query().Get("level")
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": s.log.Recent(limit, level),
	})
}

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st := s.steam.Status()
	s.notifier.Send("Steamauto 测试通知", "这是一条来自 Steamauto Go Web 控制台的测试通知。", st.Username, st.SteamID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
