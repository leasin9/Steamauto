package steam

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	mobileConfURL       = "https://steamcommunity.com/mobileconf"
	mobileConfUserAgent = "okhttp/4.9.2"
)

var (
	ErrConfirmationAuthRequired = errors.New("steam mobile confirmation requires re-authentication")
	ErrConfirmationNotFound     = errors.New("steam mobile confirmation not found")
	reTradeOfferIDAttr          = regexp.MustCompile(`id="tradeofferid_(\d+)"`)
)

type Confirmation struct {
	ID        string
	Nonce     string
	CreatorID string
}

type confirmationExecutor struct {
	identitySecret string
	steamID        string
	deviceID       string
	httpClient     *http.Client
}

func (c *confirmationExecutor) createParams(tag string) (url.Values, error) {
	ts := time.Now().Unix()
	key, err := GenerateConfirmationKey(c.identitySecret, tag, ts)
	if err != nil {
		return nil, err
	}
	devID := strings.TrimSpace(c.deviceID)
	if devID == "" {
		devID = GenerateDeviceID(c.steamID)
	}
	v := url.Values{}
	v.Set("p", devID)
	v.Set("a", c.steamID)
	v.Set("k", key)
	v.Set("t", strconv.FormatInt(ts, 10))
	v.Set("m", "android")
	v.Set("tag", tag)
	return v, nil
}

func (c *confirmationExecutor) doGet(endpoint string, params url.Values, requestedWith string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mobileConfUserAgent)
	if requestedWith != "" {
		req.Header.Set("X-Requested-With", requestedWith)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || (resp.Request != nil && strings.Contains(strings.ToLower(resp.Request.URL.Path), "/login")) {
		return nil, ErrConfirmationAuthRequired
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("steam mobileconf rate limited (HTTP 429)")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("steam mobileconf HTTP %d", resp.StatusCode)
	}
	if strings.Contains(string(body), "Steam Guard Mobile Authenticator is providing incorrect Steam Guard codes.") {
		return nil, errors.New("Steam 拒绝了移动令牌签名，请检查 identity_secret 和服务器时间")
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, fmt.Errorf("解析 Steam mobileconf 响应失败: %w", err)
	}
	if needAuth, ok := obj["needauth"].(bool); ok && needAuth {
		return nil, ErrConfirmationAuthRequired
	}
	return obj, nil
}

func (c *confirmationExecutor) getConfirmations() ([]Confirmation, error) {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		params, err := c.createParams("conf")
		if err != nil {
			return nil, err
		}
		obj, err := c.doGet(mobileConfURL+"/getlist", params, "com.valvesoftware.android.steam.community")
		if err != nil {
			if errors.Is(err, ErrConfirmationAuthRequired) {
				return nil, err
			}
			lastErr = err
			time.Sleep(time.Second)
			continue
		}
		if success, ok := obj["success"].(bool); ok && !success {
			return nil, fmt.Errorf("获取移动确认列表失败: %v", obj["message"])
		}
		rawConf, _ := obj["conf"].([]any)
		list := make([]Confirmation, 0, len(rawConf))
		for _, item := range rawConf {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id := fmt.Sprint(m["id"])
			nonce := fmt.Sprint(m["nonce"])
			creator := ""
			if m["creator_id"] != nil {
				creator = fmt.Sprint(m["creator_id"])
			}
			if id != "" && nonce != "" {
				list = append(list, Confirmation{ID: id, Nonce: nonce, CreatorID: creator})
			}
		}
		return list, nil
	}
	return nil, lastErr
}

func (c *confirmationExecutor) fetchDetailsHTML(conf Confirmation) (string, error) {
	params, err := c.createParams("details" + conf.ID)
	if err != nil {
		return "", err
	}
	obj, err := c.doGet(mobileConfURL+"/details/"+conf.ID, params, "")
	if err != nil {
		return "", err
	}
	if success, ok := obj["success"].(bool); ok && !success {
		return "", fmt.Errorf("获取移动确认详情失败: %v", obj["message"])
	}
	html, _ := obj["html"].(string)
	return html, nil
}

func (c *confirmationExecutor) sendAllow(conf Confirmation) error {
	params, err := c.createParams("allow")
	if err != nil {
		return err
	}
	params.Set("op", "allow")
	params.Set("cid", conf.ID)
	params.Set("ck", conf.Nonce)

	obj, err := c.doGet(mobileConfURL+"/ajaxop", params, "XMLHttpRequest")
	if err != nil {
		return err
	}
	success, ok := obj["success"].(bool)
	if !ok || !success {
		return fmt.Errorf("Steam 未接受移动确认操作: %v", obj["message"])
	}
	return nil
}

func (c *confirmationExecutor) AllowTradeOffer(tradeOfferID string) error {
	for retry := 0; retry < 3; retry++ {
		confs, err := c.getConfirmations()
		if err != nil {
			return err
		}
		for _, conf := range confs {
			if conf.CreatorID == tradeOfferID {
				return c.sendAllow(conf)
			}
		}
		// Fallback: inspect details HTML to extract tradeofferid_XXXX
		for _, conf := range confs {
			html, err := c.fetchDetailsHTML(conf)
			if err != nil {
				continue
			}
			if m := reTradeOfferIDAttr.FindStringSubmatch(html); len(m) == 2 && m[1] == tradeOfferID {
				return c.sendAllow(conf)
			}
		}
		time.Sleep(3 * time.Second)
	}
	return fmt.Errorf("%w: tradeOfferID=%s", ErrConfirmationNotFound, tradeOfferID)
}
