package tailgate

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func TestDisplayFingerprintsFromVectors(t *testing.T) {
	b, err := os.ReadFile("testdata/pair_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Derived map[string]string `json:"derived"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	mustHex := func(s string) []byte {
		x, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	if got := Fingerprint(mustHex(v.Derived["app_id_pub"])); got != v.Derived["app_fingerprint"] {
		t.Errorf("app fingerprint = %q, want %q", got, v.Derived["app_fingerprint"])
	}
	if got := Fingerprint(mustHex(v.Derived["host_id_pub"])); got != v.Derived["host_fingerprint"] {
		t.Errorf("host fingerprint = %q, want %q", got, v.Derived["host_fingerprint"])
	}
	if got := PinDisplay(mustHex(v.Derived["tls_pin"])); got != v.Derived["tls_pin_display"] {
		t.Errorf("pin display = %q, want %q", got, v.Derived["tls_pin_display"])
	}
	if got := CheckDisplay(v.Derived["check"]); got != v.Derived["check_display"] {
		t.Errorf("check display = %q, want %q", got, v.Derived["check_display"])
	}
	if Fingerprint(nil) != "" || PinDisplay([]byte{1, 2}) != "" {
		t.Error("short keys must display as empty")
	}
}
