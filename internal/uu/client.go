package uu

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
)

const apiBase = "https://api.youpin898.com"

const randAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randomString(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(randAlphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			b[i] = randAlphabet[i%len(randAlphabet)]
			continue
		}
		b[i] = randAlphabet[v.Int64()]
	}
	return string(b)
}

func randomUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

func buildHeaders(deviceToken, deviceID, token string) map[string]string {
	devInfo, _ := json.Marshal(map[string]any{
		"deviceId":      deviceID,
		"deviceType":    deviceID,
		"hasSteamApp":   1,
		"requestTag":    strings.ToUpper(randomString(32)),
		"systemName ":   "Android",
		"systemVersion": "15",
	})
	return map[string]string{
		"uk":           randomString(65),
		"authorization": "Bearer " + token,
		"content-type": "application/json; charset=utf-8",
		"user-agent":   "okhttp/3.14.9",
		"App-Version":  "5.28.3",
		"AppType":      "4",
		"deviceType":   "1",
		"package-type": "uuyp",
		"DeviceToken":  deviceToken,
		"DeviceId":     deviceID,
		"platform":     "android",
		"Gameid":       "730",
		"Device-Info":  string(devInfo),
	}
}

type Client struct {
	mu          sync.Mutex
	httpClient  *http.Client
	log         *logger.Logger
	token       string
	deviceToken string
	nickname    string
	userID      string
	loggedIn    bool
	lastError   string
	uk          string
	ukTime      time.Time
}

func NewClient(log *logger.Logger) *Client {
	c := &Client{log: log}
	c.ApplyProxy(config.ProxyConfig{})
	return c
}

func (c *Client) ApplyProxy(proxyCfg config.ProxyConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: proxyCfg.IgnoreSSLError},
	}
	if proxyCfg.Enable && proxyCfg.ApplyToUU && strings.TrimSpace(proxyCfg.URL) != "" {
		if u, err := url.Parse(strings.TrimSpace(proxyCfg.URL)); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	c.httpClient = &http.Client{
		Transport: tr,
		Timeout:   20 * time.Second,
	}
}

func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Status{
		LoggedIn:  c.loggedIn,
		Nickname:  c.nickname,
		UserID:    c.userID,
		LastError: c.lastError,
	}
}

func (c *Client) Logout() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loggedIn = false
	c.token = ""
	c.nickname = ""
	c.userID = ""
	c.lastError = ""
}

func (c *Client) LoginWithToken(token, deviceToken string) error {
	c.mu.Lock()
	c.token = strings.TrimSpace(token)
	c.deviceToken = strings.TrimSpace(deviceToken)
	c.mu.Unlock()

	if c.token == "" {
		return errors.New("UU Token 不能为空")
	}
	resp, err := c.CallAPI(http.MethodGet, "/api/user/Account/getUserInfo", nil, false, false)
	if err != nil {
		c.mu.Lock()
		c.loggedIn = false
		c.lastError = err.Error()
		c.mu.Unlock()
		return err
	}
	data, _ := resp["Data"].(map[string]any)
	nick := asString(data["NickName"])
	uid := asString(data["UserId"])
	if nick == "" || uid == "" {
		c.mu.Lock()
		c.loggedIn = false
		c.lastError = "悠悠有品 Token 无效或已过期"
		c.mu.Unlock()
		return ErrLoginExpired
	}
	c.mu.Lock()
	c.nickname = nick
	c.userID = uid
	c.loggedIn = true
	c.lastError = ""
	c.mu.Unlock()
	c.log.Info("UU", "悠悠有品登录成功，昵称: %s (UserID: %s)", nick, uid)
	return nil
}

// StartSMSLogin initiates SMS code or SMS-Up login for a phone number (+86).
func (c *Client) StartSMSLogin(phone string) (SMSInitResult, error) {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return SMSInitResult{}, errors.New("请输入手机号")
	}
	sessionID := randomString(10)
	headers := buildHeaders(sessionID, sessionID, "")
	if uk, err := c.fetchUK(); err == nil && uk != "" {
		headers["uk"] = uk
	}

	payload := map[string]any{
		"Area":      86,
		"Mobile":    phone,
		"Sessionid": sessionID,
		"Code":      "",
	}
	res, err := c.rawJSONRequest(http.MethodPost, apiBase+"/api/user/Auth/SendSignInSmsCode", payload, headers)
	if err != nil {
		return SMSInitResult{}, err
	}
	msg := asString(res["Msg"])
	if msg == "" {
		msg = asString(res["msg"])
	}
	if strings.Contains(msg, "成功") {
		return SMSInitResult{
			SessionID: sessionID,
			Mode:      "sms_code",
			Message:   msg,
		}, nil
	}

	// Fallback to SMS-Up sign-in
	upRes, err := c.rawJSONRequest(http.MethodGet, apiBase+"/api/user/Auth/GetSmsUpSignInConfig", nil, headers)
	if err != nil {
		return SMSInitResult{}, fmt.Errorf("发送验证码失败(%s)，获取上行短信配置也失败: %w", msg, err)
	}
	if responseCode(upRes) != "0" {
		return SMSInitResult{}, fmt.Errorf("发送验证码失败: %s", msg)
	}
	data, _ := upRes["Data"].(map[string]any)
	return SMSInitResult{
		SessionID:    sessionID,
		Mode:         "sms_up",
		Message:      "该手机号需要手动发送上行短信完成验证",
		SmsUpContent: asString(data["SmsUpContent"]),
		SmsUpNumber:  asString(data["SmsUpNumber"]),
	}, nil
}

// CompleteSMSLogin submits the SMS code (or empty string for SMS-Up) and returns (token, deviceToken).
func (c *Client) CompleteSMSLogin(phone, code, sessionID string) (string, string, error) {
	phone = strings.TrimSpace(phone)
	code = strings.TrimSpace(code)
	sessionID = strings.TrimSpace(sessionID)
	if phone == "" || sessionID == "" {
		return "", "", errors.New("缺少手机号或会话 ID")
	}
	headers := buildHeaders(sessionID, sessionID, "")
	endpoint := apiBase + "/api/user/Auth/SmsSignIn"
	if code == "" {
		endpoint = apiBase + "/api/user/Auth/SmsUpSignIn"
	}
	payload := map[string]any{
		"Area":       86,
		"Code":       code,
		"DeviceName": sessionID,
		"Sessionid":  sessionID,
		"Mobile":     phone,
	}
	res, err := c.rawJSONRequest(http.MethodPost, endpoint, payload, headers)
	if err != nil {
		return "", "", err
	}
	if responseCode(res) != "0" {
		msg := asString(res["Msg"])
		if msg == "" {
			msg = asString(res["msg"])
		}
		return "", "", fmt.Errorf("悠悠有品登录失败: %s", msg)
	}
	data, _ := res["Data"].(map[string]any)
	if data == nil {
		data, _ = res["data"].(map[string]any)
	}
	token := asString(data["Token"])
	if token == "" {
		return "", "", errors.New("悠悠有品接口未返回有效 Token")
	}
	if err := c.LoginWithToken(token, sessionID); err != nil {
		return "", "", err
	}
	return token, sessionID, nil
}

func (c *Client) fetchUK() (string, error) {
	cr := newAPICrypt(randomString(16))
	rawData, _ := json.Marshal(map[string]string{"iud": randomUUID()})
	encData, err := cr.encrypt(string(rawData))
	if err != nil {
		return "", err
	}
	encKey, err := cr.encryptedAESKey()
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(map[string]string{
		"encryptedData":   encData,
		"encryptedAesKey": encKey,
	})
	req, err := http.NewRequest(http.MethodPost, apiBase+"/api/deviceW2", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	c.mu.Lock()
	hc := c.httpClient
	c.mu.Unlock()
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("deviceW2 HTTP %d", resp.StatusCode)
	}
	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	dec, err := cr.decrypt(strings.TrimSpace(string(rawResp)))
	if err != nil {
		return "", err
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(dec), &obj); err != nil {
		return "", err
	}
	return asString(obj["u"]), nil
}

func (c *Client) rawJSONRequest(method, endpoint string, payload any, headers map[string]string) (map[string]any, error) {
	var body io.Reader
	if payload != nil && method != http.MethodGet {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c.mu.Lock()
	hc := c.httpClient
	c.mu.Unlock()
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("UU 响应非 JSON (HTTP %d): %s", resp.StatusCode, truncate(string(raw), 200))
	}
	return obj, nil
}

func (c *Client) CallAPI(method, path string, data any, ukVerify bool, pcPlatform bool) (map[string]any, error) {
	return c.CallAPICtx(context.Background(), method, path, data, ukVerify, pcPlatform)
}

func (c *Client) CallAPICtx(ctx context.Context, method, path string, data any, ukVerify bool, pcPlatform bool) (map[string]any, error) {
	c.mu.Lock()
	token := c.token
	devToken := c.deviceToken
	hc := c.httpClient
	uk := c.uk
	ukTime := c.ukTime
	c.mu.Unlock()

	headers := buildHeaders(devToken, devToken, token)
	if pcPlatform {
		headers["platform"] = "pc"
	} else {
		headers["platform"] = "android"
	}
	if !ukVerify {
		delete(headers, "uk")
	} else {
		if uk == "" || time.Since(ukTime) > 30*time.Second {
			if fetched, err := c.fetchUK(); err == nil && fetched != "" {
				c.mu.Lock()
				c.uk = fetched
				c.ukTime = time.Now()
				c.mu.Unlock()
				headers["uk"] = fetched
			} else {
				headers["uk"] = randomString(65)
			}
		} else {
			headers["uk"] = uk
		}
	}

	target := apiBase + path
	var body io.Reader
	if method == http.MethodGet {
		if m, ok := data.(map[string]any); ok && len(m) > 0 {
			q := url.Values{}
			for k, v := range m {
				q.Set(k, fmt.Sprint(v))
			}
			target += "?" + q.Encode()
		}
	} else if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, errors.New("悠悠 UK 校验失败 (HTTP 405)")
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("UU API 非 JSON 响应 (HTTP %d)", resp.StatusCode)
	}
	if responseCode(obj) == "84101" {
		c.mu.Lock()
		c.loggedIn = false
		c.lastError = ErrLoginExpired.Error()
		c.mu.Unlock()
		return nil, ErrLoginExpired
	}
	return obj, nil
}

func (c *Client) SendDeviceInfo() {
	c.SendDeviceInfoCtx(context.Background())
}

func (c *Client) SendDeviceInfoCtx(ctx context.Context) {
	c.mu.Lock()
	dev := c.deviceToken
	c.mu.Unlock()
	_, _ = c.CallAPICtx(ctx, http.MethodGet, "/api/common/ClientInfo/AndroidInfo", map[string]any{
		"DeviceToken": dev,
		"Sessionid":   dev,
	}, false, false)
}

func (c *Client) sendOffer(orderNo string) error {
	c.mu.Lock()
	dev := c.deviceToken
	c.mu.Unlock()
	res, err := c.CallAPI(http.MethodPut, "/api/youpin/bff/trade/v1/order/sell/delivery/send-offer", map[string]any{
		"orderNo":   orderNo,
		"Sessionid": dev,
	}, false, false)
	if err != nil {
		return err
	}
	if responseCode(res) != "0" {
		return errors.New(asString(res["msg"]))
	}
	return nil
}

func (c *Client) getOfferStatus(orderNo string) int {
	c.mu.Lock()
	dev := c.deviceToken
	c.mu.Unlock()
	res, err := c.CallAPI(http.MethodPost, "/api/youpin/bff/trade/v1/order/sell/delivery/get-offer-status", map[string]any{
		"orderNo":   orderNo,
		"Sessionid": dev,
	}, false, false)
	if err != nil || responseCode(res) != "0" {
		return 0
	}
	data, _ := res["data"].(map[string]any)
	return int(asFloat(data["status"]))
}

// GetWaitDeliverList replicates UUAccount.get_wait_deliver_list with all 3 offer-id lookup fallbacks.
func (c *Client) GetWaitDeliverList() ([]WaitDeliverItem, error) {
	return c.GetWaitDeliverListCtx(context.Background())
}

func sleepWithCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (c *Client) GetWaitDeliverListCtx(ctx context.Context) ([]WaitDeliverItem, error) {
	c.mu.Lock()
	uid := c.userID
	dev := c.deviceToken
	c.mu.Unlock()

	todoMap := make(map[string]map[string]any)
	pageIndex := 1
	const pageSize = 20
	for pageIndex <= 10 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		res, err := c.CallAPICtx(ctx, http.MethodPost, "/api/youpin/bff/trade/todo/v1/orderTodo/list", map[string]any{
			"userId":    uid,
			"pageIndex": pageIndex,
			"pageSize":  pageSize,
			"Sessionid": dev,
		}, false, false)
		if err != nil {
			return nil, err
		}
		list, _ := res["data"].([]any)
		addedThisPage := 0
		for _, rawItem := range list {
			order, ok := rawItem.(map[string]any)
			if !ok {
				continue
			}
			orderNo := asString(order["orderNo"])
			msg := asString(order["message"])
			name := asString(order["commodityName"])
			if strings.Contains(msg, "赠送") {
				c.log.Debug("UUAutoAccept", "跳过赠送订单 %s (%s)", orderNo, name)
				continue
			}
			if strings.Contains(msg, "归还") || strings.Contains(msg, "无法接收") {
				c.log.Debug("UUAutoAccept", "跳过非发货待办 %s (%s): %s", orderNo, name, msg)
				continue
			}
			if msg == "有买家下单，待您发送报价" {
				c.log.Info("UUAutoAccept", "订单 %s (%s) 待发送报价，尝试触发悠悠发送报价...", orderNo, name)
				if err := c.sendOffer(orderNo); err != nil {
					c.log.Error("UUAutoAccept", "订单 %s 发送报价失败: %v", orderNo, err)
				} else {
					for i := 0; i < 5; i++ {
						if c.getOfferStatus(orderNo) == 3 {
							c.log.Info("UUAutoAccept", "订单 %s 报价发送成功，等待下次轮询令牌确认", orderNo)
							break
						}
						if !sleepWithCtx(ctx, 1500*time.Millisecond) {
							return nil, ctx.Err()
						}
					}
				}
				continue
			}
			if orderNo != "" {
				if _, exists := todoMap[orderNo]; !exists {
					todoMap[orderNo] = order
					addedThisPage++
				}
			}
		}
		if len(list) == pageSize && addedThisPage > 0 {
			pageIndex++
			if !sleepWithCtx(ctx, 500*time.Millisecond) {
				return nil, ctx.Err()
			}
			continue
		}
		break
	}

	var result []WaitDeliverItem
	if len(todoMap) == 0 {
		return result, nil
	}

	// Method 1: sell/list with orderStatus=140
	pageIndex = 1
	for pageIndex <= 10 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		res, err := c.CallAPICtx(ctx, http.MethodPost, "/api/youpin/bff/trade/sale/v1/sell/list", map[string]any{
			"keys":        "",
			"orderStatus": "140",
			"pageIndex":   pageIndex,
			"pageSize":    pageSize,
		}, false, false)
		if err != nil {
			break
		}
		data, _ := res["data"].(map[string]any)
		orderList, _ := data["orderList"].([]any)
		for _, rawOrder := range orderList {
			order, ok := rawOrder.(map[string]any)
			if !ok {
				continue
			}
			if int(asFloat(order["offerType"])) == 2 {
				offerID := asString(order["tradeOfferId"])
				if offerID != "" {
					orderNo := asString(order["orderNo"])
					delete(todoMap, orderNo)
					pd, _ := order["productDetail"].(map[string]any)
					result = append(result, WaitDeliverItem{
						OrderID:  orderNo,
						OfferID:  offerID,
						ItemName: asString(pd["commodityName"]),
					})
				}
			}
		}
		if len(orderList) == pageSize {
			pageIndex++
			if !sleepWithCtx(ctx, 500*time.Millisecond) {
				return nil, ctx.Err()
			}
			continue
		}
		break
	}

	// Method 2: order/v2/detail
	for orderNo := range todoMap {
		if !sleepWithCtx(ctx, 500*time.Millisecond) {
			return nil, ctx.Err()
		}
		res, err := c.CallAPICtx(ctx, http.MethodPost, "/api/youpin/bff/order/v2/detail", map[string]any{
			"orderId":   orderNo,
			"Sessionid": dev,
		}, false, false)
		if err != nil {
			continue
		}
		data, _ := res["data"].(map[string]any)
		od, _ := data["orderDetail"].(map[string]any)
		offerID := asString(od["offerId"])
		if offerID != "" {
			pd, _ := od["productDetail"].(map[string]any)
			result = append(result, WaitDeliverItem{
				OrderID:  orderNo,
				OfferID:  offerID,
				ItemName: asString(pd["commodityName"]),
			})
			delete(todoMap, orderNo)
		}
	}

	// Method 3: order/query/detail
	for orderNo := range todoMap {
		if !sleepWithCtx(ctx, 500*time.Millisecond) {
			return nil, ctx.Err()
		}
		res, err := c.CallAPICtx(ctx, http.MethodPost, "/api/youpin/bff/trade/v1/order/query/detail", map[string]any{
			"orderNo":   orderNo,
			"Sessionid": dev,
		}, false, false)
		if err != nil {
			continue
		}
		od, _ := res["data"].(map[string]any)
		if od == nil {
			continue
		}
		rawStr, _ := json.Marshal(od)
		offerID := asString(od["tradeOfferId"])
		if offerID != "" && !strings.Contains(string(rawStr), "系统验证中") {
			comm, _ := od["commodity"].(map[string]any)
			result = append(result, WaitDeliverItem{
				OrderID:  orderNo,
				OfferID:  offerID,
				ItemName: asString(comm["name"]),
			})
			delete(todoMap, orderNo)
		}
	}

	for orderNo := range todoMap {
		c.log.Warn("UUAutoAccept", "订单 %s 未能获取到 Steam 交易报价号，跳过", orderNo)
	}
	return result, nil
}

func (c *Client) GetInventory(refresh bool) ([]map[string]any, error) {
	c.mu.Lock()
	dev := c.deviceToken
	c.mu.Unlock()
	payload := map[string]any{
		"pageIndex": 1,
		"pageSize":  1000,
		"AppType":   4,
		"IsMerge":   0,
		"Sessionid": dev,
	}
	if refresh {
		payload["IsRefresh"] = true
		payload["RefreshType"] = 2
	}
	res, err := c.CallAPI(http.MethodPost, "/api/commodity/Inventory/GetUserInventoryDataListV3", payload, false, false)
	if err != nil {
		return nil, err
	}
	if responseCode(res) != "0" {
		return nil, fmt.Errorf("获取悠悠库存失败: code=%s", responseCode(res))
	}
	data, _ := res["Data"].(map[string]any)
	rawList, _ := data["ItemsInfos"].([]any)
	return toMapSlice(rawList), nil
}

func (c *Client) GetSellList() ([]map[string]any, error) {
	var shelf []map[string]any
	for page := 1; page <= 10; page++ {
		res, err := c.CallAPI(http.MethodPost, "/api/youpin/bff/new/commodity/v1/commodity/list/sell", map[string]any{
			"pageIndex":    page,
			"pageSize":     100,
			"whetherMerge": 0,
		}, false, false)
		if err != nil {
			return nil, err
		}
		if responseCode(res) != "0" {
			break
		}
		data, _ := res["data"].(map[string]any)
		list, _ := data["commodityInfoList"].([]any)
		for _, item := range toMapSlice(list) {
			if _, ok := item["steamAssetId"]; ok {
				shelf = append(shelf, item)
			}
		}
		if len(list) < 100 {
			break
		}
	}
	return shelf, nil
}

func (c *Client) GetLeasedInventory() ([]LeaseAsset, error) {
	a, err := c.getChannelLeasedInventory("/api/youpin/bff/new/commodity/v1/commodity/list/lease")
	if err != nil {
		return nil, err
	}
	b, err := c.getChannelLeasedInventory("/api/youpin/bff/new/commodity/v1/commodity/list/zeroCDLease")
	if err != nil {
		return nil, err
	}
	return append(a, b...), nil
}

func (c *Client) getChannelLeasedInventory(path string) ([]LeaseAsset, error) {
	c.mu.Lock()
	dev := c.deviceToken
	c.mu.Unlock()
	res, err := c.CallAPI(http.MethodPost, path, map[string]any{
		"pageIndex":    1,
		"pageSize":     100,
		"whetherMerge": 0,
		"Sessionid":    dev,
	}, false, false)
	if err != nil {
		return nil, err
	}
	code := responseCode(res)
	if code == "9004001" {
		return nil, nil
	}
	if code != "0" {
		return nil, fmt.Errorf("获取悠悠租赁已上架物品失败: code=%s", code)
	}
	data, _ := res["data"].(map[string]any)
	rawList, _ := data["commodityInfoList"].([]any)
	out := make([]LeaseAsset, 0, len(rawList))
	for _, m := range toMapSlice(rawList) {
		refPriceStr := strings.TrimLeft(asString(m["referencePrice"]), "¥￥")
		refPrice, _ := strconv.ParseFloat(refPriceStr, 64)
		out = append(out, LeaseAsset{
			AssetID:            asString(m["steamAssetId"]),
			TemplateID:         int64(asFloat(m["templateId"])),
			ShortName:          asString(m["name"]),
			LeaseDeposit:       asFloat(m["depositAmount"]),
			LeaseUnitPrice:     asFloat(m["shortLeaseAmount"]),
			LongLeaseUnitPrice: asFloat(m["longLeaseAmount"]),
			LeaseMaxDays:       int(asFloat(m["leaseMaxDays"])),
			IsCanSold:          asBool(m["commodityCanSell"]),
			IsCanLease:         asBool(m["commodityCanLease"]),
			OrderNo:            int64(asFloat(m["id"])),
			Price:              refPrice,
		})
	}
	return out, nil
}

func (c *Client) GetMarketLeasePrice(templateID int64, minPrice, maxPrice float64, cnt int) ([]MarketLeaseItem, error) {
	c.mu.Lock()
	uid := c.userID
	dev := c.deviceToken
	c.mu.Unlock()
	if maxPrice == 0 {
		maxPrice = 20000
	}
	res, err := c.CallAPI(http.MethodPost, "/api/homepage/v3/detail/commodity/list/lease", map[string]any{
		"hasLease":                "true",
		"haveBuZhangType":         0,
		"listSortType":            "2",
		"listType":                30,
		"mergeFlag":               0,
		"pageIndex":               1,
		"pageSize":                50,
		"sortType":                "1",
		"sortTypeKey":             "LEASE_DEFAULT",
		"status":                  "20",
		"stickerAbrade":           0,
		"stickersIsSort":          false,
		"templateId":              strconv.FormatInt(templateID, 10),
		"ultraLongLeaseMoreZones": 0,
		"userId":                  uid,
		"Sessionid":               dev,
	}, false, false)
	if err != nil {
		return nil, err
	}
	if responseCode(res) != "0" {
		return nil, fmt.Errorf("查询出租市场价失败: code=%s", responseCode(res))
	}
	data, _ := res["Data"].(map[string]any)
	rawList, _ := data["CommodityList"].([]any)
	if cnt > len(rawList) {
		cnt = len(rawList)
	}
	out := make([]MarketLeaseItem, 0, cnt)
	for i := 0; i < cnt; i++ {
		m, ok := rawList[i].(map[string]any)
		if !ok {
			continue
		}
		dep := asFloat(m["LeaseDeposit"])
		if dep > minPrice && dep < maxPrice {
			out = append(out, MarketLeaseItem{
				LeaseUnitPrice:     asFloat(m["LeaseUnitPrice"]),
				LongLeaseUnitPrice: asFloat(m["LongLeaseUnitPrice"]),
				LeaseDeposit:       dep,
				CommodityName:      asString(m["CommodityName"]),
			})
		}
	}
	return out, nil
}

func (c *Client) GetMarketSaleList(templateID int64, pageSize int) ([]map[string]any, error) {
	res, err := c.CallAPI(http.MethodPost, "/api/homepage/pc/goods/market/queryOnSaleCommodityList", map[string]any{
		"pageIndex":  1,
		"pageSize":   pageSize,
		"templateId": strconv.FormatInt(templateID, 10),
	}, true, true)
	if err != nil {
		return nil, err
	}
	if responseCode(res) != "0" {
		return nil, fmt.Errorf("查询在售市场价失败: code=%s", responseCode(res))
	}
	rawList, _ := res["Data"].([]any)
	return toMapSlice(rawList), nil
}

func (c *Client) PutItemsOnLeaseShelf(items []OnLeaseShelfItem) (int, error) {
	c.mu.Lock()
	dev := c.deviceToken
	c.mu.Unlock()
	res, err := c.CallAPI(http.MethodPost, "/api/commodity/Inventory/SellInventoryWithLeaseV2", map[string]any{
		"GameId":    730,
		"ItemInfos": items,
		"Sessionid": dev,
	}, false, false)
	if err != nil {
		return 0, err
	}
	rawList, _ := res["Data"].([]any)
	okCount := 0
	for _, m := range toMapSlice(rawList) {
		if int(asFloat(m["Status"])) == 1 {
			okCount++
		} else {
			c.log.Warn("UUAutoLease", "上架物品 %s 失败: %s", asString(m["AssetId"]), asString(m["Remark"]))
		}
	}
	return okCount, nil
}

func (c *Client) ChangeLeasedPrice(items []LeaseAsset, compensationType int) (int, error) {
	c.mu.Lock()
	dev := c.deviceToken
	c.mu.Unlock()
	itemInfos := make([]map[string]any, 0, len(items))
	commIDs := make([]string, 0, len(items))
	for _, item := range items {
		info := map[string]any{
			"CommodityId":      item.OrderNo,
			"IsCanLease":       item.IsCanLease,
			"IsCanSold":        item.IsCanSold,
			"LeaseDeposit":     item.LeaseDeposit,
			"LeaseMaxDays":     item.LeaseMaxDays,
			"LeaseUnitPrice":   item.LeaseUnitPrice,
			"CompensationType": compensationType,
		}
		if item.LongLeaseUnitPrice > 0 {
			info["LongLeaseUnitPrice"] = item.LongLeaseUnitPrice
		}
		if item.IsCanSold {
			info["Price"] = item.Price
		}
		itemInfos = append(itemInfos, info)
		commIDs = append(commIDs, strconv.FormatInt(item.OrderNo, 10))
	}
	_, _ = c.CallAPI(http.MethodPost, "/api/youpin/bff/new/commodity/commodity/change/price/v3/init/info", map[string]any{
		"changePriceChannel": 0,
		"commodityIdList":    commIDs,
		"gameId":             "730",
		"Sessionid":          dev,
	}, false, false)

	res, err := c.CallAPI(http.MethodPut, "/api/commodity/Commodity/PriceChangeWithLeaseV2", map[string]any{
		"Commoditys": itemInfos,
		"Sessionid":  dev,
	}, false, false)
	if err != nil {
		return 0, err
	}
	data, _ := res["Data"].(map[string]any)
	return int(asFloat(data["SuccessCount"])), nil
}

func (c *Client) SellItems(items []map[string]any) (int, error) {
	res, err := c.CallAPI(http.MethodPost, "/api/commodity/Inventory/SellInventoryWithLeaseV2", map[string]any{
		"GameId":    "730",
		"itemInfos": items,
	}, false, false)
	if err != nil {
		return 0, err
	}
	if responseCode(res) != "0" {
		return 0, fmt.Errorf("上架出售失败: code=%s", responseCode(res))
	}
	return len(items), nil
}

func (c *Client) ChangeSalePrice(items []map[string]any) (int, error) {
	res, err := c.CallAPI(http.MethodPut, "/api/commodity/Commodity/PriceChangeWithLeaseV2", map[string]any{
		"Commoditys": items,
	}, false, false)
	if err != nil {
		return 0, err
	}
	if responseCode(res) != "0" {
		return 0, fmt.Errorf("修改出售价格失败: code=%s", responseCode(res))
	}
	data, _ := res["Data"].(map[string]any)
	if sc := int(asFloat(data["SuccessCount"])); sc > 0 {
		return sc, nil
	}
	return len(items), nil
}

func (c *Client) GetZeroCDList() ([]map[string]any, error) {
	res, err := c.CallAPI(http.MethodPost, "/api/youpin/bff/trade/v1/order/lease/sublet/canEnable/list", map[string]any{
		"pageIndex": 1,
		"pageSize":  20,
	}, false, false)
	if err != nil {
		return nil, err
	}
	if responseCode(res) != "0" {
		return nil, nil
	}
	data, _ := res["data"].(map[string]any)
	rawList, _ := data["orderDataList"].([]any)
	return toMapSlice(rawList), nil
}

func (c *Client) EnableZeroCD(orderIDs []int64) error {
	res, err := c.CallAPI(http.MethodPost, "/api/youpin/bff/order/sublet/open", map[string]any{
		"orderIdList": orderIDs,
		"subletConfig": map[string]any{
			"subletSwitchFlag":  1,
			"subletPricingFlag": 1,
			"pricingMinPercent": "95",
		},
	}, false, false)
	if err != nil {
		return err
	}
	if responseCode(res) != "0" {
		return fmt.Errorf("设置 0CD 失败: code=%s", responseCode(res))
	}
	return nil
}

type portfolioQuery struct {
	Path     string
	Key      string
	PageSize int
	Params   map[string]any
}

var portfolioQueries = map[string]portfolioQuery{
	"库存": {
		Path:     "/api/commodity/Inventory/GetUserInventoryDataListV3",
		Key:      "ItemsInfos",
		PageSize: 1000,
		Params:   map[string]any{"pageSize": 1000, "AppType": 4, "IsMerge": 0, "Sessionid": ""},
	},
	"在售": {
		Path:     "/api/youpin/bff/new/commodity/v1/commodity/list/sell",
		Key:      "commodityInfoList",
		PageSize: 100,
		Params:   map[string]any{"pageSize": 100, "whetherMerge": 0},
	},
	"待租": {
		Path:     "/api/youpin/bff/new/commodity/v1/commodity/list/lease",
		Key:      "commodityInfoList",
		PageSize: 100,
		Params:   map[string]any{"pageSize": 100, "whetherMerge": 0, "Sessionid": ""},
	},
	"零CD": {
		Path:     "/api/youpin/bff/new/commodity/v1/commodity/list/zeroCDLease",
		Key:      "commodityInfoList",
		PageSize: 100,
		Params:   map[string]any{"pageSize": 100, "whetherMerge": 0, "Sessionid": ""},
	},
	"出租": {
		Path:     "/api/youpin/bff/trade/v1/order/lease/out/list",
		Key:      "orderDataList",
		PageSize: 50,
		Params:   map[string]any{"pageSize": 50, "gameId": 730, "sortType": 0, "keywords": ""},
	},
	"出售": {
		Path:     "/api/youpin/bff/trade/sale/v1/sell/list",
		Key:      "orderList",
		PageSize: 20,
		Params:   map[string]any{"pageSize": 20, "keys": "", "orderStatus": "340"},
	},
}

func PortfolioKinds() []string {
	return []string{"库存", "在售", "待租", "零CD", "出租", "出售"}
}

func (c *Client) FetchPortfolioRows(kind string) ([]map[string]any, error) {
	return c.FetchPortfolioRowsCtx(context.Background(), kind)
}

func (c *Client) FetchPortfolioRowsCtx(ctx context.Context, kind string) ([]map[string]any, error) {
	q, ok := portfolioQueries[kind]
	if !ok {
		return nil, fmt.Errorf("unknown portfolio kind: %s", kind)
	}
	var all []map[string]any
	for page := 1; page <= 10; page++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		params := make(map[string]any, len(q.Params)+1)
		for k, v := range q.Params {
			params[k] = v
		}
		params["pageIndex"] = page
		res, err := c.CallAPICtx(ctx, http.MethodPost, q.Path, params, false, false)
		if err != nil {
			return nil, err
		}
		code := responseCode(res)
		if code == "9004001" && (kind == "在售" || kind == "待租" || kind == "零CD") {
			return all, nil
		}
		if code != "0" {
			return nil, fmt.Errorf("查询 %s 失败: code=%s", kind, code)
		}
		data, _ := res["Data"].(map[string]any)
		if data == nil {
			data, _ = res["data"].(map[string]any)
		}
		rawRows, _ := data[q.Key].([]any)
		rows := toMapSlice(rawRows)
		all = append(all, rows...)
		if len(rows) < q.PageSize || kind == "出售" {
			return all, nil
		}
		if !sleepWithCtx(ctx, 400*time.Millisecond) {
			return nil, ctx.Err()
		}
	}
	return all, nil
}

func responseCode(m map[string]any) string {
	if v, ok := m["Code"]; ok && v != nil {
		return asString(v)
	}
	if v, ok := m["code"]; ok && v != nil {
		return asString(v)
	}
	return ""
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	default:
		return fmt.Sprint(x)
	}
}

func asFloat(v any) float64 {
	if v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}

func asBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func toMapSlice(raw []any) []map[string]any {
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
