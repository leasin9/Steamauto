package steam

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Protobuf wire types
const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

const (
	PlatformTypeMobileApp = 3
	PersistencePersistent = 1

	GuardTypeEmailCode          = 2
	GuardTypeDeviceCode         = 3
	GuardTypeDeviceConfirmation = 4
)

func appendTag(b []byte, fieldNum uint64, wireType uint64) []byte {
	return binary.AppendUvarint(b, (fieldNum<<3)|wireType)
}

func appendVarintField(b []byte, fieldNum uint64, val uint64) []byte {
	b = appendTag(b, fieldNum, wireVarint)
	return binary.AppendUvarint(b, val)
}

func appendBoolField(b []byte, fieldNum uint64, val bool) []byte {
	var v uint64
	if val {
		v = 1
	}
	return appendVarintField(b, fieldNum, v)
}

func appendFixed64Field(b []byte, fieldNum uint64, val uint64) []byte {
	b = appendTag(b, fieldNum, wireFixed64)
	return binary.LittleEndian.AppendUint64(b, val)
}

func appendBytesField(b []byte, fieldNum uint64, val []byte) []byte {
	b = appendTag(b, fieldNum, wireBytes)
	b = binary.AppendUvarint(b, uint64(len(val)))
	return append(b, val...)
}

func appendStringField(b []byte, fieldNum uint64, val string) []byte {
	return appendBytesField(b, fieldNum, []byte(val))
}

func consumeField(b []byte) (fieldNum uint64, wireType uint64, varintVal uint64, fixed64Val uint64, fixed32Val uint32, bytesVal []byte, n int, err error) {
	tag, tn := binary.Uvarint(b)
	if tn <= 0 {
		return 0, 0, 0, 0, 0, nil, 0, errors.New("invalid protobuf tag")
	}
	fieldNum = tag >> 3
	wireType = tag & 7
	rest := b[tn:]
	switch wireType {
	case wireVarint:
		v, vn := binary.Uvarint(rest)
		if vn <= 0 {
			return 0, 0, 0, 0, 0, nil, 0, errors.New("invalid varint")
		}
		return fieldNum, wireType, v, 0, 0, nil, tn + vn, nil
	case wireFixed64:
		if len(rest) < 8 {
			return 0, 0, 0, 0, 0, nil, 0, errors.New("truncated fixed64")
		}
		return fieldNum, wireType, 0, binary.LittleEndian.Uint64(rest[:8]), 0, nil, tn + 8, nil
	case wireBytes:
		l, ln := binary.Uvarint(rest)
		if ln <= 0 || uint64(len(rest)-ln) < l {
			return 0, 0, 0, 0, 0, nil, 0, errors.New("truncated bytes")
		}
		return fieldNum, wireType, 0, 0, 0, rest[ln : uint64(ln)+l], tn + ln + int(l), nil
	case wireFixed32:
		if len(rest) < 4 {
			return 0, 0, 0, 0, 0, nil, 0, errors.New("truncated fixed32")
		}
		return fieldNum, wireType, 0, 0, binary.LittleEndian.Uint32(rest[:4]), nil, tn + 4, nil
	default:
		return 0, 0, 0, 0, 0, nil, 0, fmt.Errorf("unsupported wire type %d", wireType)
	}
}

// 1. GetPasswordRSAPublicKey
func encodeGetRSAPublicKeyReq(accountName string) []byte {
	return appendStringField(nil, 1, accountName)
}

type rsaPublicKeyResp struct {
	PublicKeyMod string
	PublicKeyExp string
	Timestamp    uint64
}

func decodeGetRSAPublicKeyResp(b []byte) (rsaPublicKeyResp, error) {
	var out rsaPublicKeyResp
	for len(b) > 0 {
		fn, wt, v, _, _, bs, n, err := consumeField(b)
		if err != nil {
			return out, err
		}
		b = b[n:]
		switch {
		case fn == 1 && wt == wireBytes:
			out.PublicKeyMod = string(bs)
		case fn == 2 && wt == wireBytes:
			out.PublicKeyExp = string(bs)
		case fn == 3 && wt == wireVarint:
			out.Timestamp = v
		}
	}
	return out, nil
}

// 2. BeginAuthSessionViaCredentials
type beginAuthCredentialsReq struct {
	DeviceFriendlyName  string
	AccountName         string
	EncryptedPassword   string
	EncryptionTimestamp uint64
	RememberLogin       bool
	PlatformType        uint64
	Persistence         uint64
	WebsiteID           string
}

func encodeBeginAuthCredentialsReq(r beginAuthCredentialsReq) []byte {
	var b []byte
	if r.DeviceFriendlyName != "" {
		b = appendStringField(b, 1, r.DeviceFriendlyName)
	}
	b = appendStringField(b, 2, r.AccountName)
	b = appendStringField(b, 3, r.EncryptedPassword)
	b = appendVarintField(b, 4, r.EncryptionTimestamp)
	b = appendBoolField(b, 5, r.RememberLogin)
	b = appendVarintField(b, 6, r.PlatformType)
	b = appendVarintField(b, 7, r.Persistence)
	if r.WebsiteID != "" {
		b = appendStringField(b, 8, r.WebsiteID)
	}
	return b
}

type allowedConfirmation struct {
	ConfirmationType  uint64
	AssociatedMessage string
}

type beginAuthCredentialsResp struct {
	ClientID             uint64
	RequestID            []byte
	Interval             float32
	AllowedConfirmations []allowedConfirmation
	SteamID              uint64
	WeakToken            string
}

func decodeAllowedConfirmation(b []byte) (allowedConfirmation, error) {
	var out allowedConfirmation
	for len(b) > 0 {
		fn, wt, v, _, _, bs, n, err := consumeField(b)
		if err != nil {
			return out, err
		}
		b = b[n:]
		switch {
		case fn == 1 && wt == wireVarint:
			out.ConfirmationType = v
		case fn == 2 && wt == wireBytes:
			out.AssociatedMessage = string(bs)
		}
	}
	return out, nil
}

func decodeBeginAuthCredentialsResp(b []byte) (beginAuthCredentialsResp, error) {
	var out beginAuthCredentialsResp
	for len(b) > 0 {
		fn, wt, v, _, f32, bs, n, err := consumeField(b)
		if err != nil {
			return out, err
		}
		b = b[n:]
		switch {
		case fn == 1 && wt == wireVarint:
			out.ClientID = v
		case fn == 2 && wt == wireBytes:
			out.RequestID = append([]byte(nil), bs...)
		case fn == 3 && wt == wireFixed32:
			out.Interval = math.Float32frombits(f32)
		case fn == 4 && wt == wireBytes:
			ac, err := decodeAllowedConfirmation(bs)
			if err != nil {
				return out, err
			}
			out.AllowedConfirmations = append(out.AllowedConfirmations, ac)
		case fn == 5 && wt == wireVarint:
			out.SteamID = v
		case fn == 6 && wt == wireBytes:
			out.WeakToken = string(bs)
		}
	}
	return out, nil
}

// 3. UpdateAuthSessionWithSteamGuardCode
func encodeUpdateAuthSessionReq(clientID uint64, steamID uint64, code string, codeType uint64) []byte {
	var b []byte
	b = appendVarintField(b, 1, clientID)
	b = appendFixed64Field(b, 2, steamID) // fixed64!
	b = appendStringField(b, 3, code)
	b = appendVarintField(b, 4, codeType)
	return b
}

// 4. PollAuthSessionStatus
func encodePollAuthSessionReq(clientID uint64, requestID []byte) []byte {
	var b []byte
	b = appendVarintField(b, 1, clientID)
	b = appendBytesField(b, 2, requestID)
	return b
}

type pollAuthSessionResp struct {
	NewClientID          uint64
	NewChallengeURL      string
	RefreshToken         string
	AccessToken          string
	HadRemoteInteraction bool
	AccountName          string
}

func decodePollAuthSessionResp(b []byte) (pollAuthSessionResp, error) {
	var out pollAuthSessionResp
	for len(b) > 0 {
		fn, wt, v, _, _, bs, n, err := consumeField(b)
		if err != nil {
			return out, err
		}
		b = b[n:]
		switch {
		case fn == 1 && wt == wireVarint:
			out.NewClientID = v
		case fn == 2 && wt == wireBytes:
			out.NewChallengeURL = string(bs)
		case fn == 3 && wt == wireBytes:
			out.RefreshToken = string(bs)
		case fn == 4 && wt == wireBytes:
			out.AccessToken = string(bs)
		case fn == 5 && wt == wireVarint:
			out.HadRemoteInteraction = v != 0
		case fn == 6 && wt == wireBytes:
			out.AccountName = string(bs)
		}
	}
	return out, nil
}
