package worker

import (
	"context"
	"sync"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
	"github.com/Steamauto/Steamauto-go/internal/notify"
	"github.com/Steamauto/Steamauto-go/internal/steam"
	"github.com/Steamauto/Steamauto-go/internal/store"
	"github.com/Steamauto/Steamauto-go/internal/uu"
)

type WorkerState struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Enabled   bool   `json:"enabled"`
	Running   bool   `json:"running"`
	LastRunAt int64  `json:"last_run_at,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

type Manager struct {
	mu       sync.Mutex
	cfgStore *config.Store
	log      *logger.Logger
	notifier *notify.Notifier
	steam    *steam.Client
	uu       *uu.Client
	monitor  *store.MonitorStore

	cancel   context.CancelFunc
	wg       *sync.WaitGroup
	states   map[string]*WorkerState
	stateMu  sync.RWMutex
	reloadCh    chan struct{}
	reloadLogMu sync.Mutex
	reloadLogID uint64
}

func NewManager(
	cfgStore *config.Store,
	log *logger.Logger,
	notifier *notify.Notifier,
	steamClient *steam.Client,
	uuClient *uu.Client,
	monitor *store.MonitorStore,
) *Manager {
	m := &Manager{
		cfgStore: cfgStore,
		log:      log,
		notifier: notifier,
		steam:    steamClient,
		uu:       uuClient,
		monitor:  monitor,
		states:   make(map[string]*WorkerState),
		reloadCh: make(chan struct{}, 1),
	}
	go m.reloadLoop()
	return m
}

func (m *Manager) reloadLoop() {
	for range m.reloadCh {
		m.Reload()
	}
}

// ReloadAsync triggers a non-blocking, coalesced background reload of workers.
func (m *Manager) ReloadAsync() {
	m.ReloadAsyncWithLog(0)
}

func (m *Manager) ReloadAsyncWithLog(logID uint64) {
	if logID > 0 {
		m.reloadLogMu.Lock()
		m.reloadLogID = logID
		m.reloadLogMu.Unlock()
	}
	select {
	case m.reloadCh <- struct{}{}:
	default:
	}
}

// AutoLoginOnStartup attempts non-blocking login using saved credentials/tokens.
func (m *Manager) AutoLoginOnStartup() {
	cfg := m.cfgStore.Get()
	m.uu.ApplyProxy(cfg.Proxy)

	if cfg.Steam.Username != "" && cfg.Steam.SharedSecret != "" && cfg.Steam.IdentitySecret != "" {
		if err := m.steam.Login(cfg.Steam, cfg.Proxy); err != nil {
			m.log.Warn("Startup", "Steam 自动登录失败（可在 Web 控制台重新登录）: %v", err)
		}
	} else {
		m.log.Info("Startup", "尚未配置 Steam 账号，请在 Web 控制台中完成登录和配置")
	}

	if cfg.UUToken != "" {
		if err := m.uu.LoginWithToken(cfg.UUToken, cfg.UUDeviceToken); err != nil {
			m.log.Warn("Startup", "悠悠有品自动登录失败（可在 Web 控制台重新登录）: %v", err)
		}
	} else {
		m.log.Info("Startup", "尚未配置悠悠有品账号，请在 Web 控制台中完成登录")
	}

	m.Reload()
}

// Reload stops all running background workers and starts enabled ones matching current login state.
func (m *Manager) Reload() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cancel != nil {
		m.cancel()
		oldWG := m.wg
		m.cancel = nil
		if oldWG != nil {
			done := make(chan struct{})
			go func() {
				oldWG.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				m.log.Warn("Manager", "等待旧任务退出超时(3s)，继续执行热重载")
			}
		}
	}

	cfg := m.cfgStore.Get()
	m.log.SetLevel(cfg.LogLevel)
	m.uu.ApplyProxy(cfg.Proxy)

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.wg = &sync.WaitGroup{}

	steamOK := m.steam.Status().LoggedIn
	uuOK := m.uu.Status().LoggedIn

	m.initState("steam_refresh", "Steam 会话维护", steamOK, steamOK)
	if steamOK {
		m.launch(ctx, "steam_refresh", m.runSteamRefresh)
	}

	m.initState("uu_auto_accept", "悠悠自动发货", cfg.UUAutoAccept.Enable, cfg.UUAutoAccept.Enable && steamOK && uuOK)
	if cfg.UUAutoAccept.Enable && steamOK && uuOK {
		m.launch(ctx, "uu_auto_accept", m.runUUAutoAccept)
	}

	m.initState("uu_auto_lease", "悠悠自动上架出租", cfg.UUAutoLease.Enable, cfg.UUAutoLease.Enable && uuOK)
	if cfg.UUAutoLease.Enable && uuOK {
		m.launch(ctx, "uu_auto_lease", m.runUUAutoLease)
	}

	m.initState("uu_auto_sell", "悠悠自动上架出售", cfg.UUAutoSell.Enable, cfg.UUAutoSell.Enable && uuOK)
	if cfg.UUAutoSell.Enable && uuOK {
		m.launch(ctx, "uu_auto_sell", m.runUUAutoSell)
	}

	m.initState("steam_auto_accept", "Steam 自动接受礼物", cfg.SteamAutoAccept.Enable, cfg.SteamAutoAccept.Enable && steamOK)
	if cfg.SteamAutoAccept.Enable && steamOK {
		m.launch(ctx, "steam_auto_accept", m.runSteamGiftAccept)
	}

	m.initState("monitor_sync", "悠悠看板只读同步", cfg.MonitorSync.Enable, cfg.MonitorSync.Enable && uuOK)
	if cfg.MonitorSync.Enable && uuOK {
		m.launch(ctx, "monitor_sync", m.runMonitorSync)
	}

	var runningNames, stoppedNames []string
	for _, st := range m.States() {
		if st.Running {
			runningNames = append(runningNames, st.Label)
		} else {
			stoppedNames = append(stoppedNames, st.Label)
		}
	}
	m.reloadLogMu.Lock()
	logID := m.reloadLogID
	m.reloadLogID = 0
	m.reloadLogMu.Unlock()

	if logID == 0 {
		logID = m.log.Begin("Manager", "重载后台任务")
	}
	m.log.End(logID, logger.LevelInfo, "运行中(%d): %s | 未运行(%d): %s",
		len(runningNames), joinOrNone(runningNames), len(stoppedNames), joinOrNone(stoppedNames))
}

func joinOrNone(items []string) string {
	if len(items) == 0 {
		return "无"
	}
	res := items[0]
	for _, s := range items[1:] {
		res += "、" + s
	}
	return res
}

func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		if m.wg != nil {
			done := make(chan struct{})
			go func() {
				m.wg.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
			}
		}
		m.cancel = nil
	}
}

func (m *Manager) initState(name, label string, enabled, running bool) {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	m.states[name] = &WorkerState{
		Name:    name,
		Label:   label,
		Enabled: enabled,
		Running: running,
	}
}

func (m *Manager) updateState(name string, running bool, lastErr string) {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	if st, ok := m.states[name]; ok {
		st.Running = running
		st.LastRunAt = time.Now().Unix()
		st.LastError = lastErr
	}
}

func (m *Manager) States() []WorkerState {
	m.stateMu.RLock()
	defer m.stateMu.RUnlock()
	order := []string{"uu_auto_accept", "uu_auto_lease", "uu_auto_sell", "steam_auto_accept", "monitor_sync", "steam_refresh"}
	out := make([]WorkerState, 0, len(order))
	for _, k := range order {
		if st, ok := m.states[k]; ok {
			out = append(out, *st)
		}
	}
	return out
}

func (m *Manager) launch(ctx context.Context, name string, fn func(context.Context)) {
	wg := m.wg
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() {
			m.stateMu.Lock()
			if st, ok := m.states[name]; ok {
				st.Running = false
			}
			m.stateMu.Unlock()
		}()
		fn(ctx)
	}()
}

func (m *Manager) runSteamRefresh(ctx context.Context) {
	first := true
	for {
		wait := 30 * time.Minute
		st := m.steam.Status()
		if st.AccessTokenExp > 0 {
			remain := time.Until(time.Unix(st.AccessTokenExp, 0))
			switch {
			case remain > 6*time.Hour:
				wait = 3 * time.Hour
			case remain > time.Hour:
				wait = time.Hour
			case remain > 0:
				wait = 10 * time.Minute
			default:
				wait = 5 * time.Minute
			}
			if first {
				id := m.log.Begin("SteamRefresh", "启动 Steam 会话维护 (%s)", st.Username)
				m.log.End(id, logger.LevelInfo, "令牌有效，剩余约 %.1f 小时，将于 %s 再次检查",
					remain.Hours(), time.Now().Add(wait).Format("15:04:05"))
				first = false
			}
		} else if first {
			id := m.log.Begin("SteamRefresh", "启动 Steam 会话维护 (%s)", st.Username)
			m.log.End(id, logger.LevelInfo, "将于 %s 检查 Steam 会话状态", time.Now().Add(wait).Format("15:04:05"))
			first = false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		opID := m.log.Begin("SteamRefresh", "检查并维护 Steam 登录会话")
		if err := m.steam.RefreshIfNeeded(); err != nil {
			m.updateState("steam_refresh", true, err.Error())
			m.log.End(opID, logger.LevelError, "会话刷新失败: %v", err)
			st := m.steam.Status()
			m.notifier.Send("Steam 会话刷新失败", err.Error(), st.Username, st.SteamID)
		} else {
			m.updateState("steam_refresh", true, "")
			m.log.End(opID, logger.LevelInfo, "会话状态正常，已续期")
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
