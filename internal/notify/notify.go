package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
)

type Notifier struct {
	cfgStore *config.Store
	log      *logger.Logger
	client   *http.Client
}

func New(cfgStore *config.Store, log *logger.Logger) *Notifier {
	return &Notifier{
		cfgStore: cfgStore,
		log:      log,
		client:   &http.Client{Timeout: 12 * time.Second},
	}
}

func (n *Notifier) Send(title, message, steamUser, steamID string) {
	cfg := n.cfgStore.Get().Notify
	if !cfg.Enable {
		return
	}
	for _, bw := range cfg.BlacklistWords {
		bw = strings.TrimSpace(bw)
		if bw != "" && (strings.Contains(title, bw) || strings.Contains(message, bw)) {
			n.log.Debug("Notify", "消息命中屏蔽词 %q，已忽略", bw)
			return
		}
	}
	if title == "" {
		title = "Steamauto 通知"
	}
	if strings.TrimSpace(cfg.CustomTitle) != "" {
		message = title + "\n" + message
		title = strings.TrimSpace(cfg.CustomTitle)
	}
	if cfg.IncludeSteamInfo && (steamUser != "" || steamID != "") {
		if steamUser == "" {
			steamUser = "未登录"
		}
		if steamID == "" {
			steamID = "未登录"
		}
		message += fmt.Sprintf("\nSteam 用户名：%s\nSteam ID：%s", steamUser, steamID)
	}

	if cfg.FeishuWebhook != "" {
		n.sendFeishu(cfg.FeishuWebhook, title, message)
	}
	if cfg.DingTalkWebhook != "" {
		n.sendDingTalk(cfg.DingTalkWebhook, title, message)
	}
	if cfg.TelegramBotToken != "" && cfg.TelegramChatID != "" {
		n.sendTelegram(cfg.TelegramBotToken, cfg.TelegramChatID, title, message)
	}
	if cfg.ServerChanKey != "" {
		n.sendServerChan(cfg.ServerChanKey, title, message)
	}
	if cfg.BarkURL != "" {
		n.sendBark(cfg.BarkURL, title, message)
	}
	for _, wh := range cfg.WebhookURLs {
		wh = strings.TrimSpace(wh)
		if wh != "" {
			n.sendGenericWebhook(wh, title, message)
		}
	}
}

func (n *Notifier) postJSON(target string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp, err := n.client.Post(target, "application/json; charset=utf-8", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func (n *Notifier) sendFeishu(webhook, title, msg string) {
	payload := map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": title + "\n" + msg},
	}
	if err := n.postJSON(webhook, payload); err != nil {
		n.log.Warn("Notify", "飞书通知发送失败: %v", err)
	}
}

func (n *Notifier) sendDingTalk(webhook, title, msg string) {
	payload := map[string]any{
		"msgtype": "text",
		"text":    map[string]string{"content": title + "\n" + msg},
	}
	if err := n.postJSON(webhook, payload); err != nil {
		n.log.Warn("Notify", "钉钉通知发送失败: %v", err)
	}
}

func (n *Notifier) sendTelegram(token, chatID, title, msg string) {
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
	payload := map[string]any{
		"chat_id": chatID,
		"text":    title + "\n" + msg,
	}
	if err := n.postJSON(endpoint, payload); err != nil {
		n.log.Warn("Notify", "Telegram 通知发送失败: %v", err)
	}
}

func (n *Notifier) sendServerChan(key, title, msg string) {
	endpoint := fmt.Sprintf("https://sctapi.ftqq.com/%s.send", key)
	form := url.Values{}
	form.Set("title", title)
	form.Set("desp", msg)
	resp, err := n.client.PostForm(endpoint, form)
	if err != nil {
		n.log.Warn("Notify", "Server酱通知发送失败: %v", err)
		return
	}
	defer resp.Body.Close()
}

func (n *Notifier) sendBark(baseURL, title, msg string) {
	endpoint := strings.TrimRight(baseURL, "/") + "/" + url.PathEscape(title) + "/" + url.PathEscape(msg)
	resp, err := n.client.Get(endpoint)
	if err != nil {
		n.log.Warn("Notify", "Bark 通知发送失败: %v", err)
		return
	}
	defer resp.Body.Close()
}

func (n *Notifier) sendGenericWebhook(webhook, title, msg string) {
	payload := map[string]any{
		"title":     title,
		"message":   msg,
		"timestamp": time.Now().Unix(),
	}
	if err := n.postJSON(webhook, payload); err != nil {
		n.log.Warn("Notify", "Webhook 通知发送失败 (%s): %v", webhook, err)
	}
}
