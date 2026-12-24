package steam

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type MaFileSession struct {
	SteamID      json.RawMessage `json:"SteamID"`
	AccessToken  string          `json:"AccessToken"`
	RefreshToken string          `json:"RefreshToken"`
	SessionID    string          `json:"SessionID"`
}

type MaFile struct {
	AccountName    string         `json:"account_name"`
	SharedSecret   string         `json:"shared_secret"`
	IdentitySecret string         `json:"identity_secret"`
	DeviceID       string         `json:"device_id"`
	SteamID        json.RawMessage `json:"steamid"`
	Session        *MaFileSession `json:"Session"`
}

type ParsedMaFile struct {
	Username       string
	SharedSecret   string
	IdentitySecret string
	DeviceID       string
	SteamID        string
	AccessToken    string
	RefreshToken   string
}

func ParseMaFile(raw string) (ParsedMaFile, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ParsedMaFile{}, errors.New("maFile 内容不能为空")
	}
	var mf MaFile
	if err := json.Unmarshal([]byte(raw), &mf); err != nil {
		return ParsedMaFile{}, fmt.Errorf("maFile 不是有效的 JSON 格式: %w", err)
	}
	mf.AccountName = strings.TrimSpace(mf.AccountName)
	mf.SharedSecret = strings.TrimSpace(mf.SharedSecret)
	mf.IdentitySecret = strings.TrimSpace(mf.IdentitySecret)
	mf.DeviceID = strings.TrimSpace(mf.DeviceID)

	if mf.SharedSecret == "" {
		return ParsedMaFile{}, errors.New("maFile 缺少 shared_secret 字段")
	}
	if _, err := base64.StdEncoding.DecodeString(mf.SharedSecret); err != nil {
		return ParsedMaFile{}, errors.New("maFile 中的 shared_secret 不是有效的 Base64")
	}
	if mf.IdentitySecret == "" {
		return ParsedMaFile{}, errors.New("maFile 缺少 identity_secret 字段")
	}
	if _, err := base64.StdEncoding.DecodeString(mf.IdentitySecret); err != nil {
		return ParsedMaFile{}, errors.New("maFile 中的 identity_secret 不是有效的 Base64")
	}

	out := ParsedMaFile{
		Username:       mf.AccountName,
		SharedSecret:   mf.SharedSecret,
		IdentitySecret: mf.IdentitySecret,
		DeviceID:       mf.DeviceID,
		SteamID:        parseSteamIDRaw(mf.SteamID),
	}
	if mf.Session != nil {
		if sid := parseSteamIDRaw(mf.Session.SteamID); sid != "" {
			out.SteamID = sid
		}
		out.AccessToken = strings.TrimSpace(mf.Session.AccessToken)
		out.RefreshToken = strings.TrimSpace(mf.Session.RefreshToken)
	}
	return out, nil
}

func parseSteamIDRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	s := strings.TrimSpace(string(raw))
	s = strings.Trim(s, `"`)
	if s == "" || s == "null" || s == "0" {
		return ""
	}
	return s
}
