package uu

import (
	"encoding/json"
	"testing"
)

func TestLeaseFlags(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"1", true}, {"0", false}, {"true", true}, {"false", false},
		{"null", false}, {"2", false},
	} {
		var value any
		if err := json.Unmarshal([]byte(tc.raw), &value); err != nil {
			t.Fatal(err)
		}
		if got := asBool(value); got != tc.want {
			t.Errorf("asBool(%s) = %t, want %t", tc.raw, got, tc.want)
		}
	}
}
