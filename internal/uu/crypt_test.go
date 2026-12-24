package uu

import "testing"

func TestUUApiCryptRoundTrip(t *testing.T) {
	cr := newAPICrypt("1234567890abcdef")
	encKey, err := cr.encryptedAESKey()
	if err != nil || encKey == "" {
		t.Fatalf("encryptedAESKey failed: %v", err)
	}
	plain := `{"iud":"test-uuid-1234"}`
	enc, err := cr.encrypt(plain)
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	dec, err := cr.decrypt(enc)
	if err != nil {
		t.Fatalf("decrypt failed: %v", err)
	}
	if dec != plain {
		t.Fatalf("roundtrip mismatch: got %q want %q", dec, plain)
	}
}
