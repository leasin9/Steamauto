package steam

import (
	"encoding/base64"
	"testing"
)

func TestSteamGuardAndProto(t *testing.T) {
	// Known test vector
	secret := base64.StdEncoding.EncodeToString([]byte("01234567890123456789"))
	code, err := GenerateOneTimeCode(secret, 1700000000)
	if err != nil {
		t.Fatalf("GenerateOneTimeCode failed: %v", err)
	}
	if len(code) != 5 {
		t.Fatalf("expected 5-char guard code, got %q", code)
	}

	key, err := GenerateConfirmationKey(secret, "conf", 1700000000)
	if err != nil || key == "" {
		t.Fatalf("GenerateConfirmationKey failed: %v", err)
	}

	devID := GenerateDeviceID("76561198000000000")
	if len(devID) < 20 || devID[:8] != "android:" {
		t.Fatalf("unexpected device id: %s", devID)
	}

	// Protobuf roundtrip check for GetPasswordRSAPublicKey
	reqBytes := encodeGetRSAPublicKeyReq("testuser")
	if len(reqBytes) == 0 {
		t.Fatalf("empty rsa req")
	}

	// Protobuf decode check for PollAuthSessionStatus
	var sample []byte
	sample = appendStringField(sample, 3, "refresh_tok_abc")
	sample = appendStringField(sample, 4, "access_tok_xyz")
	sample = appendBoolField(sample, 5, true)
	poll, err := decodePollAuthSessionResp(sample)
	if err != nil {
		t.Fatalf("decodePollAuthSessionResp failed: %v", err)
	}
	if poll.RefreshToken != "refresh_tok_abc" || poll.AccessToken != "access_tok_xyz" || !poll.HadRemoteInteraction {
		t.Fatalf("unexpected poll result: %+v", poll)
	}
}

func TestParseMaFile(t *testing.T) {
	secret := base64.StdEncoding.EncodeToString([]byte("01234567890123456789"))
	raw := `{
		"account_name": "demo_user",
		"shared_secret": "` + secret + `",
		"identity_secret": "` + secret + `",
		"device_id": "android:11111111-2222-3333-4444-555555555555",
		"Session": {
			"SteamID": 76561198012345678,
			"AccessToken": "acc_tok",
			"RefreshToken": "ref_tok"
		}
	}`
	mf, err := ParseMaFile(raw)
	if err != nil {
		t.Fatalf("ParseMaFile failed: %v", err)
	}
	if mf.Username != "demo_user" || mf.SteamID != "76561198012345678" || mf.DeviceID == "" || mf.RefreshToken != "ref_tok" {
		t.Fatalf("unexpected parsed maFile: %+v", mf)
	}
}
