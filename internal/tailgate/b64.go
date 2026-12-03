package tailgate

import (
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"strings"
)

// b64 is the contract's byte encoding: standard alphabet, no padding.
var b64 = base64.RawStdEncoding

func fourByteDisplay(b []byte) string {
	if len(b) < 4 {
		return ""
	}
	return fmt.Sprintf("%02X%02X-%02X%02X", b[0], b[1], b[2], b[3])
}

// Fingerprint is the display form of an ed25519 public key: the first four
// bytes of SHA-512(key) as XXXX-XXXX. "" for an empty key.
func Fingerprint(pub []byte) string {
	if len(pub) == 0 {
		return ""
	}
	sum := sha512.Sum512(pub)
	return fourByteDisplay(sum[:])
}

// PinDisplay is the display form of a TLS pin: its first four bytes as
// XXXX-XXXX. "" for a pin shorter than four bytes.
func PinDisplay(pin []byte) string { return fourByteDisplay(pin) }

// CheckDisplay groups a 6-digit check number as "849 423".
func CheckDisplay(check string) string {
	c := strings.TrimSpace(check)
	if len(c) != 6 {
		return c
	}
	return c[:3] + " " + c[3:]
}
