package steam

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
)

const (
	steamAPIURL       = "https://api.steampowered.com"
	steamCommunityURL = "https://steamcommunity.com"
	steamStoreURL     = "https://store.steampowered.com"
	steamUserAgent    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	rePartnerSteamID = regexp.MustCompile(`var g_ulTradePartnerSteamID\s*=\s*'(\d+)';`)
	reOfferDiv       = regexp.MustCompile(`(?s)<div[^>]*class="[^"]*tradeoffer[^"]*"[^>]*id="tradeofferid_(\d+)"[^>]*>(.*?)</div>\s*</div>`)
)

type TokenCache struct {
	Username        string `json:"username"`
	SteamID         string `json:"steamid"`
	AccessToken     string `json:"access_token"`
	RefreshToken    string `json:"refresh_token"`
	AccessTokenExp  int64  `json:"access_token_exp"`
	RefreshTokenExp int64  `json:"refresh_token_exp"`
}

type Status struct {
	LoggedIn        bool   `json:"logged_in"`
	Username        string `json:"username"`
	SteamID         string `json:"steam_id"`
	AccessTokenExp  int64  `json:"access_token_exp"`
	RefreshTokenExp int64  `json:"refresh_token_exp"`
	LastError       string `json:"last_error"`
	GuardCode       string `json:"guard_code,omitempty"`
}

type TradeOffer struct {
	TradeOfferID    string `json:"tradeofferid"`
	TradeOfferState int    `json:"trade_offer_state"`
	ItemsToGive     []any  `json:"items_to_give"`
	ItemsToReceive  []any  `json:"items_to_receive"`
}

type Client struct {
	mu           sync.Mutex
	httpClient   *http.Client
	noRedirHTTP  *http.Client
	jar          *cookiejar.Jar
	sessionDir   string
	log          *logger.Logger
	account      config.SteamAccountConfig
	proxy        config.ProxyConfig
	steamID      string
	accessToken  string
	refreshToken string
	loggedIn     bool
	lastError    string
}

func NewClient(sessionDir string, log *logger.Logger) *Client {
	jar, _ := cookiejar.New(nil)
	c := &Client{
		jar:        jar,
		sessionDir: sessionDir,
		log:        log,
	}
	c.rebuildHTTP(config.ProxyConfig{})
	return c
}

func (c *Client) rebuildHTTP(proxyCfg config.ProxyConfig) {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: proxyCfg.IgnoreSSLError},
	}
	if proxyCfg.Enable && strings.TrimSpace(proxyCfg.URL) != "" {
		if u, err := url.Parse(strings.TrimSpace(proxyCfg.URL)); err == nil {
			transport.Proxy = http.ProxyURL(u)
		}
	}
	c.httpClient = &http.Client{
		Jar:       c.jar,
		Transport: transport,
		Timeout:   25 * time.Second,
	}
	c.noRedirHTTP = &http.Client{
		Jar:       c.jar,
		Transport: transport,
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *Client) Configure(acc config.SteamAccountConfig, proxyCfg config.ProxyConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.account = acc
	c.proxy = proxyCfg
	c.rebuildHTTP(proxyCfg)
}

func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{
		LoggedIn:        c.loggedIn,
		Username:        c.account.Username,
		SteamID:         c.steamID,
		AccessTokenExp:  parseJWTExp(c.accessToken),
		RefreshTokenExp: parseJWTExp(c.refreshToken),
		LastError:       c.lastError,
	}
	if c.account.SharedSecret != "" {
		if code, err := GenerateOneTimeCode(c.account.SharedSecret, 0); err == nil {
			st.GuardCode = code
		}
	}
	return st
}

func (c *Client) Logout() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loggedIn = false
	c.accessToken = ""
	c.refreshToken = ""
	c.steamID = ""
	jar, _ := cookiejar.New(nil)
	c.jar = jar
	c.rebuildHTTP(c.proxy)
}

// Login tries cached access_token -> refresh_token -> full credentials+2FA login.
func (c *Client) Login(acc config.SteamAccountConfig, proxyCfg config.ProxyConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := validateAccount(acc); err != nil {
		c.lastError = err.Error()
		return err
	}
	c.account = acc
	c.proxy = proxyCfg
	jar, _ := cookiejar.New(nil)
	c.jar = jar
	c.rebuildHTTP(proxyCfg)

	cache := c.loadTokenCacheLocked(acc.Username)
	now := time.Now().Unix()

	// 1. Cached access_token
	if cache.AccessToken != "" && cache.SteamID != "" && cache.AccessTokenExp-now > 60 {
		opID := c.log.Begin("Steam", "使用缓存令牌恢复 Steam 会话 (%s)", acc.Username)
		if c.restoreAccessTokenLocked(cache.SteamID, cache.AccessToken, cache.RefreshToken) {
			c.loggedIn = true
			c.lastError = ""
			c.log.End(opID, logger.LevelInfo, "登录成功 (SteamID: %s)", c.steamID)
			return nil
		}
		c.log.End(opID, logger.LevelWarn, "缓存 access_token 已失效，尝试 refresh_token")
	}

	// 2. Cached refresh_token
	if cache.RefreshToken != "" && cache.SteamID != "" && (cache.RefreshTokenExp == 0 || cache.RefreshTokenExp > now) {
		opID := c.log.Begin("Steam", "使用 refresh_token 刷新 Steam 会话 (%s)", acc.Username)
		if err := c.loginByRefreshTokenLocked(cache.SteamID, cache.RefreshToken); err == nil {
			c.loggedIn = true
			c.lastError = ""
			c.saveTokenCacheLocked()
			c.log.End(opID, logger.LevelInfo, "刷新登录成功 (SteamID: %s)", c.steamID)
			return nil
		} else {
			c.log.End(opID, logger.LevelWarn, "刷新失败: %v，回退到账号密码登录", err)
		}
	}

	// 3. Full credentials + 2FA login
	if acc.Password == "" {
		err := errors.New("未提供 Steam 密码，且缓存/maFile 令牌不可用，请填写密码后登录")
		c.loggedIn = false
		c.lastError = err.Error()
		return err
	}
	opID := c.log.Begin("Steam", "使用账号密码 + Steam Guard 登录 (%s)", acc.Username)
	if err := c.loginWithCredentialsLocked(); err != nil {
		c.loggedIn = false
		c.lastError = err.Error()
		c.log.End(opID, logger.LevelError, "登录失败: %v", err)
		return err
	}
	c.loggedIn = true
	c.lastError = ""
	c.saveTokenCacheLocked()
	c.log.End(opID, logger.LevelInfo, "登录成功 (SteamID: %s)", c.steamID)
	return nil
}

// SeedTokenCache stores tokens extracted from a maFile so Login can try them first.
func (c *Client) SeedTokenCache(username, steamID, accessToken, refreshToken string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if username == "" || steamID == "" || (accessToken == "" && refreshToken == "") {
		return
	}
	if c.sessionDir == "" {
		return
	}
	_ = os.MkdirAll(c.sessionDir, 0o700)
	tc := TokenCache{
		Username:        username,
		SteamID:         steamID,
		AccessToken:     accessToken,
		RefreshToken:    refreshToken,
		AccessTokenExp:  parseJWTExp(accessToken),
		RefreshTokenExp: parseJWTExp(refreshToken),
	}
	if raw, err := json.MarshalIndent(tc, "", "  "); err == nil {
		p := c.tokenCachePath(username)
		_ = os.WriteFile(p+".tmp", raw, 0o600)
		_ = os.Rename(p+".tmp", p)
	}
}

func validateAccount(acc config.SteamAccountConfig) error {
	if strings.TrimSpace(acc.Username) == "" {
		return errors.New("缺少 Steam 用户名")
	}
	if _, err := base64.StdEncoding.DecodeString(strings.TrimSpace(acc.SharedSecret)); err != nil || strings.TrimSpace(acc.SharedSecret) == "" {
		return errors.New("shared_secret 必须是有效的 Base64 字符串")
	}
	if _, err := base64.StdEncoding.DecodeString(strings.TrimSpace(acc.IdentitySecret)); err != nil || strings.TrimSpace(acc.IdentitySecret) == "" {
		return errors.New("identity_secret 必须是有效的 Base64 字符串")
	}
	return nil
}

func (c *Client) RefreshIfNeeded() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loggedIn {
		return errors.New("steam not logged in")
	}
	exp := parseJWTExp(c.accessToken)
	needRefresh := exp > 0 && exp-time.Now().Unix() < 3600
	if !needRefresh && c.isAccessTokenValidLocked() {
		return nil
	}
	c.log.Info("Steam", "检测到会话临期或失效，正在刷新 Steam 会话...")
	if c.refreshToken != "" && c.steamID != "" {
		if err := c.loginByRefreshTokenLocked(c.steamID, c.refreshToken); err == nil {
			c.saveTokenCacheLocked()
			c.lastError = ""
			c.log.Info("Steam", "Steam 会话 refresh_token 刷新成功")
			return nil
		} else {
			c.log.Warn("Steam", "refresh_token 刷新失败: %v，尝试重新账密登录", err)
		}
	}
	if err := c.loginWithCredentialsLocked(); err != nil {
		c.lastError = err.Error()
		return err
	}
	c.saveTokenCacheLocked()
	c.lastError = ""
	c.log.Info("Steam", "Steam 账密重新登录成功")
	return nil
}

func (c *Client) setCookieLocked(domain, name, value string) {
	u, _ := url.Parse("https://" + domain)
	c.jar.SetCookies(u, []*http.Cookie{{
		Name:   name,
		Value:  value,
		Path:   "/",
		Domain: domain,
		Secure: true,
	}})
}

func (c *Client) getCookieLocked(domain, name string) string {
	u, _ := url.Parse("https://" + domain)
	for _, ck := range c.jar.Cookies(u) {
		if ck.Name == name {
			return ck.Value
		}
	}
	return ""
}

func (c *Client) ensureSessionIDLocked() string {
	sid := c.getCookieLocked("steamcommunity.com", "sessionid")
	if sid == "" {
		buf := make([]byte, 12)
		_, _ = rand.Read(buf)
		sid = hex.EncodeToString(buf)
	}
	c.setCookieLocked("steamcommunity.com", "sessionid", sid)
	c.setCookieLocked("store.steampowered.com", "sessionid", sid)
	return sid
}

func (c *Client) restoreAccessTokenLocked(steamID, accessToken, refreshToken string) bool {
	c.steamID = steamID
	c.accessToken = accessToken
	c.refreshToken = refreshToken
	sls := steamID + "%7C%7C" + accessToken
	c.setCookieLocked("steamcommunity.com", "steamLoginSecure", sls)
	c.setCookieLocked("steampowered.com", "steamLoginSecure", sls)
	c.ensureSessionIDLocked()
	_, _ = c.httpGetLocked(steamCommunityURL + "/my")
	return c.isAccessTokenValidLocked()
}

func (c *Client) isAccessTokenValidLocked() bool {
	req, err := http.NewRequest(http.MethodGet, steamCommunityURL+"/login/home/?goto=%2Fmy%2Fgoto", nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", steamUserAgent)
	resp, err := c.noRedirHTTP.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusFound
}

func (c *Client) loginByRefreshTokenLocked(steamID, refreshToken string) error {
	form := url.Values{}
	form.Set("steamid", steamID)
	form.Set("refresh_token", refreshToken)
	body, err := c.steamAuthRequestLocked(http.MethodPost, steamAPIURL+"/IAuthenticationService/GenerateAccessTokenForApp/v1", form, nil)
	if err != nil {
		return err
	}
	var parsed struct {
		Response struct {
			AccessToken string `json:"access_token"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Response.AccessToken == "" {
		return errors.New("GenerateAccessTokenForApp 未返回有效的 access_token")
	}
	c.steamID = steamID
	c.accessToken = parsed.Response.AccessToken
	c.refreshToken = refreshToken
	sls := steamID + "%7C%7C" + c.accessToken
	c.setCookieLocked("steamcommunity.com", "steamLoginSecure", sls)
	c.setCookieLocked("steampowered.com", "steamLoginSecure", sls)
	c.setCookieLocked("steamcommunity.com", "steamRefresh_steam", steamID+"%7C%7C"+refreshToken)
	c.ensureSessionIDLocked()
	_, _ = c.httpGetLocked(steamCommunityURL + "/my")
	if !c.isAccessTokenValidLocked() {
		return errors.New("refresh_token 恢复的会话验证未通过")
	}
	return nil
}

func (c *Client) loginWithCredentialsLocked() error {
	// Prime community cookies
	_, _ = c.httpGetLocked(steamCommunityURL)
	sessionID := c.ensureSessionIDLocked()

	// 1. GetPasswordRSAPublicKey
	rsaReqBytes := encodeGetRSAPublicKeyReq(c.account.Username)
	q := url.Values{}
	q.Set("input_protobuf_encoded", base64.StdEncoding.EncodeToString(rsaReqBytes))
	rsaRespBytes, err := c.steamAuthRequestLocked(http.MethodGet, steamAPIURL+"/IAuthenticationService/GetPasswordRSAPublicKey/v1?"+q.Encode(), nil, nil)
	if err != nil {
		return fmt.Errorf("获取 RSA 公钥失败: %w", err)
	}
	rsaResp, err := decodeGetRSAPublicKeyResp(rsaRespBytes)
	if err != nil || rsaResp.PublicKeyMod == "" || rsaResp.PublicKeyExp == "" || rsaResp.Timestamp == 0 {
		return errors.New("解析 Steam RSA 公钥失败")
	}

	// 2. Encrypt password with RSA PKCS1v15
	encryptedPwd, err := encryptPasswordRSA(c.account.Password, rsaResp.PublicKeyMod, rsaResp.PublicKeyExp)
	if err != nil {
		return fmt.Errorf("RSA 加密密码失败: %w", err)
	}

	// 3. BeginAuthSessionViaCredentials
	beginBytes := encodeBeginAuthCredentialsReq(beginAuthCredentialsReq{
		DeviceFriendlyName:  "Mozilla/5.0 (X11; Linux x86_64) Steamauto",
		AccountName:         c.account.Username,
		EncryptedPassword:   encryptedPwd,
		EncryptionTimestamp: rsaResp.Timestamp,
		RememberLogin:       true,
		PlatformType:        PlatformTypeMobileApp,
		Persistence:         PersistencePersistent,
		WebsiteID:           "Community",
	})
	beginForm := url.Values{}
	beginForm.Set("input_protobuf_encoded", base64.StdEncoding.EncodeToString(beginBytes))
	beginRespBytes, err := c.steamAuthRequestLocked(http.MethodPost, steamAPIURL+"/IAuthenticationService/BeginAuthSessionViaCredentials/v1", beginForm, nil)
	if err != nil {
		return fmt.Errorf("验证 Steam 账号密码失败: %w", err)
	}
	authSession, err := decodeBeginAuthCredentialsResp(beginRespBytes)
	if err != nil || authSession.ClientID == 0 || len(authSession.RequestID) == 0 || authSession.SteamID == 0 {
		return errors.New("Steam 认证会话响应不完整")
	}

	// 4. Submit Steam Guard 2FA code if required
	if len(authSession.AllowedConfirmations) > 0 {
		confType := authSession.AllowedConfirmations[0].ConfirmationType
		if confType == GuardTypeDeviceCode {
			code, err := GenerateOneTimeCode(c.account.SharedSecret, 0)
			if err != nil {
				return fmt.Errorf("生成 Steam Guard 验证码失败: %w", err)
			}
			updBytes := encodeUpdateAuthSessionReq(authSession.ClientID, authSession.SteamID, code, GuardTypeDeviceCode)
			updForm := url.Values{}
			updForm.Set("input_protobuf_encoded", base64.StdEncoding.EncodeToString(updBytes))
			if _, err := c.steamAuthRequestLocked(http.MethodPost, steamAPIURL+"/IAuthenticationService/UpdateAuthSessionWithSteamGuardCode/v1", updForm, map[int]bool{29: true}); err != nil {
				return fmt.Errorf("提交 Steam Guard 验证码失败: %w", err)
			}
		} else if confType == GuardTypeEmailCode {
			return errors.New("该账号需要邮箱验证码，请先绑定手机令牌并配置 shared_secret")
		}
	}

	// 5. PollAuthSessionStatus
	pollBytes := encodePollAuthSessionReq(authSession.ClientID, authSession.RequestID)
	pollForm := url.Values{}
	pollForm.Set("input_protobuf_encoded", base64.StdEncoding.EncodeToString(pollBytes))
	pollRespBytes, err := c.steamAuthRequestLocked(http.MethodPost, steamAPIURL+"/IAuthenticationService/PollAuthSessionStatus/v1", pollForm, nil)
	if err != nil {
		return fmt.Errorf("轮询 Steam 登录状态失败: %w", err)
	}
	pollResp, err := decodePollAuthSessionResp(pollRespBytes)
	if err != nil || pollResp.RefreshToken == "" {
		return errors.New("Steam 未返回 refresh_token，请检查账号密码和 shared_secret")
	}

	// 6. Finalize login
	finForm := url.Values{}
	finForm.Set("nonce", pollResp.RefreshToken)
	finForm.Set("sessionid", sessionID)
	finForm.Set("redir", "https://steamcommunity.com/login/home/?goto=")
	finBody, err := c.steamAuthRequestLocked(http.MethodPost, "https://login.steampowered.com/jwt/finalizelogin", finForm, nil)
	if err != nil {
		return fmt.Errorf("完成 Steam 网页会话失败: %w", err)
	}
	var finResp struct {
		SteamID      string `json:"steamID"`
		TransferInfo []struct {
			URL    string `json:"url"`
			Params struct {
				Nonce string `json:"nonce"`
				Auth  string `json:"auth"`
			} `json:"params"`
		} `json:"transfer_info"`
	}
	if err := json.Unmarshal(finBody, &finResp); err != nil {
		return fmt.Errorf("解析 finalizelogin 响应失败: %w", err)
	}
	steamIDStr := strconv.FormatUint(authSession.SteamID, 10)
	if finResp.SteamID != "" {
		steamIDStr = finResp.SteamID
	}

	for _, ti := range finResp.TransferInfo {
		tf := url.Values{}
		tf.Set("steamID", steamIDStr)
		tf.Set("auth", ti.Params.Auth)
		tf.Set("nonce", ti.Params.Nonce)
		_, _ = c.postFormNoRedirLocked(ti.URL, tf)
	}

	c.steamID = steamIDStr
	c.refreshToken = pollResp.RefreshToken
	if pollResp.AccessToken != "" {
		c.accessToken = pollResp.AccessToken
	}
	// Extract access token from cookie if present
	if sls := c.getCookieLocked("steamcommunity.com", "steamLoginSecure"); strings.Contains(sls, "%7C%7C") {
		parts := strings.SplitN(sls, "%7C%7C", 2)
		if len(parts) == 2 && parts[1] != "" {
			c.accessToken = parts[1]
		}
	}
	// Ensure cookies are set cleanly across domains
	if c.accessToken == "" {
		_ = c.loginByRefreshTokenLocked(c.steamID, c.refreshToken)
	} else {
		sls := c.steamID + "%7C%7C" + c.accessToken
		c.setCookieLocked("steamcommunity.com", "steamLoginSecure", sls)
		c.setCookieLocked("steampowered.com", "steamLoginSecure", sls)
	}

	// Acknowledge trade notice (best effort)
	ackForm := url.Values{}
	ackForm.Set("sessionid", c.ensureSessionIDLocked())
	ackForm.Set("message", "1")
	req, _ := http.NewRequest(http.MethodPost, steamCommunityURL+"/trade/new/acknowledge", strings.NewReader(ackForm.Encode()))
	if req != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("Referer", steamCommunityURL+"/trade/new")
		req.Header.Set("User-Agent", steamUserAgent)
		if resp, err := c.httpClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}

	if !c.isAccessTokenValidLocked() {
		return errors.New("账号认证流程已完成，但 Steam 社区会话验证未通过")
	}
	return nil
}

func encryptPasswordRSA(password, modHex, expHex string) (string, error) {
	n := new(big.Int)
	if _, ok := n.SetString(modHex, 16); !ok {
		return "", errors.New("invalid rsa modulus")
	}
	e64, err := strconv.ParseInt(expHex, 16, 64)
	if err != nil {
		return "", err
	}
	pub := &rsa.PublicKey{N: n, E: int(e64)}
	enc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(password))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(enc), nil
}

func (c *Client) steamAuthRequestLocked(method, endpoint string, form url.Values, ignoreEResult map[int]bool) ([]byte, error) {
	var bodyReader io.Reader
	if method == http.MethodPost && form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", steamUserAgent)
	req.Header.Set("Referer", steamCommunityURL+"/")
	req.Header.Set("Origin", steamCommunityURL)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if er := resp.Header.Get("X-eresult"); er != "" && er != "1" {
		code, _ := strconv.Atoi(er)
		if !ignoreEResult[code] {
			return nil, fmt.Errorf("Steam EResult %d (%s)", code, steamEResultMessage(code))
		}
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return raw, nil
}

func (c *Client) postFormNoRedirLocked(endpoint string, form url.Values) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", steamUserAgent)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.noRedirHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func (c *Client) httpGetLocked(endpoint string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", steamUserAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// GetTradeOffers returns active received trade offers.
func (c *Client) GetTradeOffers() ([]TradeOffer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loggedIn || c.accessToken == "" {
		return nil, errors.New("Steam 未登录")
	}
	params := url.Values{}
	params.Set("access_token", c.accessToken)
	params.Set("get_sent_offers", "1")
	params.Set("get_received_offers", "1")
	params.Set("get_descriptions", "0")
	params.Set("language", "english")
	params.Set("active_only", "1")
	params.Set("historical_only", "0")

	body, err := c.httpGetLocked(steamAPIURL + "/IEconService/GetTradeOffers/v1?" + params.Encode())
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Response struct {
			TradeOffersReceived []TradeOffer `json:"trade_offers_received"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	active := make([]TradeOffer, 0, len(parsed.Response.TradeOffersReceived))
	for _, o := range parsed.Response.TradeOffersReceived {
		if o.TradeOfferState == 2 { // Active
			active = append(active, o)
		}
	}
	return active, nil
}

// AcceptTradeOffer accepts a Steam trade offer and completes mobile confirmation if needed.
func (c *Client) AcceptTradeOffer(tradeOfferID string) error {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		err := c.acceptTradeOfferOnce(tradeOfferID)
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt == 0 && (errors.Is(err, ErrConfirmationAuthRequired) || strings.Contains(err.Error(), "Steam 未登录") || strings.Contains(err.Error(), "401")) {
			c.log.Warn("Steam", "接受报价 %s 时检测到会话失效，尝试刷新会话后重试...", tradeOfferID)
			if rerr := c.RefreshIfNeeded(); rerr != nil {
				return lastErr
			}
			continue
		}
		break
	}
	return lastErr
}

func (c *Client) acceptTradeOfferOnce(tradeOfferID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.loggedIn || c.accessToken == "" {
		return errors.New("Steam 未登录")
	}
	// 1. Check trade offer state
	params := url.Values{}
	params.Set("access_token", c.accessToken)
	params.Set("tradeofferid", tradeOfferID)
	params.Set("language", "english")
	body, err := c.httpGetLocked(steamAPIURL + "/IEconService/GetTradeOffer/v1?" + params.Encode())
	if err != nil {
		return fmt.Errorf("查询报价状态失败: %w", err)
	}
	var offerResp struct {
		Response struct {
			Offer struct {
				TradeOfferState int `json:"trade_offer_state"`
			} `json:"offer"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &offerResp); err != nil {
		return fmt.Errorf("解析报价状态失败: %w", err)
	}
	state := offerResp.Response.Offer.TradeOfferState
	// 2 = Active, 9 = CreatedNeedsConfirmation, 3 = Accepted
	if state == 3 {
		return nil // already accepted
	}
	if state != 2 && state != 9 {
		return fmt.Errorf("报价状态不可处理 (state=%d)", state)
	}

	if state == 2 {
		offerURL := steamCommunityURL + "/tradeoffer/" + tradeOfferID + "/"
		pageHTML, err := c.httpGetLocked(offerURL)
		if err != nil {
			return fmt.Errorf("获取报价页面失败: %w", err)
		}
		if strings.Contains(string(pageHTML), "You have logged in from a new device") {
			return errors.New("新设备登录冷却期（7天无法交易）")
		}
		m := rePartnerSteamID.FindStringSubmatch(string(pageHTML))
		if len(m) != 2 {
			return errors.New("无法从报价页面解析对方 SteamID")
		}
		partnerID := m[1]

		form := url.Values{}
		form.Set("sessionid", c.ensureSessionIDLocked())
		form.Set("tradeofferid", tradeOfferID)
		form.Set("serverid", "1")
		form.Set("partner", partnerID)
		form.Set("captcha", "")

		req, err := http.NewRequest(http.MethodPost, steamCommunityURL+"/tradeoffer/"+tradeOfferID+"/accept", strings.NewReader(form.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", steamUserAgent)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Referer", offerURL)
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("提交接受报价请求失败: %w", err)
		}
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusUnauthorized {
			return ErrConfirmationAuthRequired
		}
		var acceptRes struct {
			NeedsMobileConfirmation bool   `json:"needs_mobile_confirmation"`
			StrError                string `json:"strError"`
		}
		if err := json.Unmarshal(respBody, &acceptRes); err != nil {
			return fmt.Errorf("解析接受报价响应失败: %w", err)
		}
		if acceptRes.StrError != "" {
			return fmt.Errorf("Steam 拒绝接受报价: %s", acceptRes.StrError)
		}
		if !acceptRes.NeedsMobileConfirmation {
			return nil
		}
	}

	// Mobile confirmation required (state == 9 or needs_mobile_confirmation == true)
	exec := &confirmationExecutor{
		identitySecret: c.account.IdentitySecret,
		steamID:        c.steamID,
		deviceID:       c.account.DeviceID,
		httpClient:     c.httpClient,
	}
	return exec.AllowTradeOffer(tradeOfferID)
}

func (c *Client) tokenCachePath(username string) string {
	return filepath.Join(c.sessionDir, "steam_session_"+strings.ToLower(strings.TrimSpace(username))+".json")
}

func (c *Client) loadTokenCacheLocked(username string) TokenCache {
	var tc TokenCache
	if c.sessionDir == "" || username == "" {
		return tc
	}
	raw, err := os.ReadFile(c.tokenCachePath(username))
	if err != nil {
		return tc
	}
	_ = json.Unmarshal(raw, &tc)
	return tc
}

func (c *Client) saveTokenCacheLocked() {
	if c.sessionDir == "" || c.account.Username == "" {
		return
	}
	_ = os.MkdirAll(c.sessionDir, 0o700)
	tc := TokenCache{
		Username:        c.account.Username,
		SteamID:         c.steamID,
		AccessToken:     c.accessToken,
		RefreshToken:    c.refreshToken,
		AccessTokenExp:  parseJWTExp(c.accessToken),
		RefreshTokenExp: parseJWTExp(c.refreshToken),
	}
	raw, err := json.MarshalIndent(tc, "", "  ")
	if err != nil {
		return
	}
	p := c.tokenCachePath(c.account.Username)
	_ = os.WriteFile(p+".tmp", raw, 0o600)
	_ = os.Rename(p+".tmp", p)
}

func parseJWTExp(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return 0
	}
	return claims.Exp
}

func steamEResultMessage(code int) string {
	m := map[int]string{
		5:   "无效密码",
		15:  "访问被拒绝",
		17:  "账户已封禁",
		18:  "账户未找到",
		27:  "令牌已过期",
		63:  "账户登录被拒绝",
		65:  "无效邮箱验证码",
		72:  "IP 登录限制",
		73:  "账户已锁定",
		84:  "请求过于频繁",
		85:  "需要双因素验证",
		87:  "登录尝试被限速",
		88:  "双因素验证码不匹配，请检查 shared_secret 和系统时间",
		93:  "系统时间未同步",
		101: "需要验证码",
		105: "IP 封禁",
	}
	if msg, ok := m[code]; ok {
		return msg
	}
	return "未知错误"
}
