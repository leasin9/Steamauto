package steam

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const guardChars = "23456789BCDFGHJKMNPQRTVWXY"

// GenerateOneTimeCode generates a 5-character Steam Guard 2FA code from a Base64 shared_secret.
func GenerateOneTimeCode(sharedSecret string, ts int64) (string, error) {
	secret, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sharedSecret))
	if err != nil || len(secret) == 0 {
		return "", errors.New("shared_secret 不是有效的 Base64 编码")
	}
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	var timeBuf [8]byte
	binary.BigEndian.PutUint64(timeBuf[:], uint64(ts/30))

	mac := hmac.New(sha1.New, secret)
	mac.Write(timeBuf[:])
	digest := mac.Sum(nil)

	begin := digest[19] & 0x0f
	fullCode := binary.BigEndian.Uint32(digest[begin:begin+4]) & 0x7fffffff

	var out [5]byte
	for i := 0; i < 5; i++ {
		idx := fullCode % uint32(len(guardChars))
		fullCode /= uint32(len(guardChars))
		out[i] = guardChars[idx]
	}
	return string(out[:]), nil
}

// GenerateConfirmationKey generates the Base64 HMAC-SHA1 confirmation key for Steam mobileconf.
func GenerateConfirmationKey(identitySecret, tag string, ts int64) (string, error) {
	secret, err := base64.StdEncoding.DecodeString(strings.TrimSpace(identitySecret))
	if err != nil || len(secret) == 0 {
		return "", errors.New("identity_secret 不是有效的 Base64 编码")
	}
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	buf := make([]byte, 8+len(tag))
	binary.BigEndian.PutUint64(buf[:8], uint64(ts))
	copy(buf[8:], tag)

	mac := hmac.New(sha1.New, secret)
	mac.Write(buf)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// GenerateDeviceID deterministically derives an android:<uuid> device ID from steamID64.
func GenerateDeviceID(steamID string) string {
	sum := sha1.Sum([]byte(steamID))
	h := hex.EncodeToString(sum[:])
	return fmt.Sprintf("android:%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}
