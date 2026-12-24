package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

type SteamAccountConfig struct {
	Username       string `json:"steam_username"`
	Password       string `json:"steam_password"`
	SharedSecret   string `json:"shared_secret"`
	IdentitySecret string `json:"identity_secret"`
	DeviceID       string `json:"device_id,omitempty"`
}

type ProxyConfig struct {
	Enable         bool   `json:"enable"`
	URL            string `json:"url"`
	ApplyToUU      bool   `json:"apply_to_uu"`
	IgnoreSSLError bool   `json:"ignore_ssl_error"`
}

type NotifyConfig struct {
	Enable           bool     `json:"enable"`
	CustomTitle      string   `json:"custom_title"`
	IncludeSteamInfo bool     `json:"include_steam_info"`
	BlacklistWords   []string `json:"blacklist_words"`
	WebhookURLs      []string `json:"webhook_urls"`
	TelegramBotToken string   `json:"telegram_bot_token"`
	TelegramChatID   string   `json:"telegram_chat_id"`
	DingTalkWebhook  string   `json:"dingtalk_webhook"`
	FeishuWebhook    string   `json:"feishu_webhook"`
	ServerChanKey    string   `json:"serverchan_key"`
	BarkURL          string   `json:"bark_url"`
}

type UUAutoAcceptConfig struct {
	Enable   bool `json:"enable"`
	Interval int  `json:"interval"` // seconds
}

type UUAutoLeaseConfig struct {
	Enable              bool     `json:"enable"`
	LeaseMaxDays        int      `json:"lease_max_days"`
	FilterPrice         float64  `json:"filter_price"`
	RunTime             string   `json:"run_time"`         // HH:MM
	ZeroCDRunTime       string   `json:"zero_cd_run_time"` // HH:MM
	Interval            int      `json:"interval"`         // minutes
	FilterName          []string `json:"filter_name"`
	EnableFixLeaseRatio bool     `json:"enable_fix_lease_ratio"`
	FixLeaseRatio       float64  `json:"fix_lease_ratio"`
	CompensationType    int      `json:"compensation_type"`
}

type UUAutoSellConfig struct {
	Enable                   bool     `json:"enable"`
	TakeProfit               bool     `json:"take_profit"`
	TakeProfitRatio          float64  `json:"take_profit_ratio"`
	RunTime                  string   `json:"run_time"` // HH:MM
	MaxOnSalePrice           float64  `json:"max_on_sale_price"`
	Interval                 int      `json:"interval"` // minutes
	Names                    []string `json:"names"`
	BlacklistWords           []string `json:"blacklist_words"`
	UsePriceAdjustment       bool     `json:"use_price_adjustment"`
	PriceAdjustmentThreshold float64  `json:"price_adjustment_threshold"`
}

type SteamAutoAcceptConfig struct {
	Enable   bool `json:"enable"`
	Interval int  `json:"interval"` // seconds
}

type MonitorSyncConfig struct {
	Enable   bool `json:"enable"`
	Interval int  `json:"interval"` // seconds
}

type AppConfig struct {
	Steam           SteamAccountConfig    `json:"steam"`
	UUToken         string                `json:"uu_token"`
	UUDeviceToken   string                `json:"uu_device_token"`
	Proxy           ProxyConfig           `json:"proxy"`
	Notify          NotifyConfig          `json:"notify"`
	UUAutoAccept    UUAutoAcceptConfig    `json:"uu_auto_accept"`
	UUAutoLease     UUAutoLeaseConfig     `json:"uu_auto_lease"`
	UUAutoSell      UUAutoSellConfig      `json:"uu_auto_sell"`
	SteamAutoAccept SteamAutoAcceptConfig `json:"steam_auto_accept"`
	MonitorSync     MonitorSyncConfig     `json:"monitor_sync"`
	LogLevel        string                `json:"log_level"`
}

func Default() AppConfig {
	return AppConfig{
		Notify: NotifyConfig{
			IncludeSteamInfo: true,
			BlacklistWords:   []string{},
			WebhookURLs:      []string{},
		},
		UUAutoAccept: UUAutoAcceptConfig{
			Enable:   true, // 默认开启 Steam + UU 自动发货
			Interval: 60,
		},
		UUAutoLease: UUAutoLeaseConfig{
			Enable:           false,
			LeaseMaxDays:     60,
			FilterPrice:      100,
			RunTime:          "17:30",
			ZeroCDRunTime:    "23:30",
			Interval:         31,
			FilterName:       []string{},
			FixLeaseRatio:    0.001,
			CompensationType: 7,
		},
		UUAutoSell: UUAutoSellConfig{
			Enable:                   false,
			TakeProfit:               false,
			TakeProfitRatio:          0.1,
			RunTime:                  "15:30",
			MaxOnSalePrice:           1000,
			Interval:                 51,
			Names:                    []string{},
			BlacklistWords:           []string{},
			UsePriceAdjustment:       true,
			PriceAdjustmentThreshold: 1.0,
		},
		SteamAutoAccept: SteamAutoAcceptConfig{
			Enable:   false,
			Interval: 300,
		},
		MonitorSync: MonitorSyncConfig{
			Enable:   true,
			Interval: 600,
		},
		LogLevel: "info",
	}
}

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  AppConfig
}

func NewStore(path string) (*Store, error) {
	s := &Store{
		path: path,
		cfg:  Default(),
	}
	if err := s.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	normalize(&cfg)
	s.cfg = cfg
	return nil
}

func (s *Store) Get() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) Update(fn func(*AppConfig)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	fn(&next)
	normalize(&next)
	if err := writeJSONAtomic(s.path, next); err != nil {
		return err
	}
	s.cfg = next
	return nil
}

func normalize(c *AppConfig) {
	if c.UUAutoAccept.Interval < 10 {
		c.UUAutoAccept.Interval = 60
	}
	if c.UUAutoLease.Interval < 5 {
		c.UUAutoLease.Interval = 31
	}
	if c.UUAutoLease.LeaseMaxDays <= 0 {
		c.UUAutoLease.LeaseMaxDays = 60
	}
	if c.UUAutoLease.RunTime == "" {
		c.UUAutoLease.RunTime = "17:30"
	}
	if c.UUAutoLease.ZeroCDRunTime == "" {
		c.UUAutoLease.ZeroCDRunTime = "23:30"
	}
	if c.UUAutoSell.Interval < 5 {
		c.UUAutoSell.Interval = 51
	}
	if c.UUAutoSell.RunTime == "" {
		c.UUAutoSell.RunTime = "15:30"
	}
	if c.SteamAutoAccept.Interval < 15 {
		c.SteamAutoAccept.Interval = 300
	}
	if c.MonitorSync.Interval < 60 {
		c.MonitorSync.Interval = 600
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.Notify.BlacklistWords == nil {
		c.Notify.BlacklistWords = []string{}
	}
	if c.Notify.WebhookURLs == nil {
		c.Notify.WebhookURLs = []string{}
	}
	if c.UUAutoLease.FilterName == nil {
		c.UUAutoLease.FilterName = []string{}
	}
	if c.UUAutoSell.Names == nil {
		c.UUAutoSell.Names = []string{}
	}
	if c.UUAutoSell.BlacklistWords == nil {
		c.UUAutoSell.BlacklistWords = []string{}
	}
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
