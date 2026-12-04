package tailgate

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// vectorPending runs round 1 of the vector pairing without HTTP: it seeds
// the app side from inputs and reads messages.hello_resp.
func vectorPending(t *testing.T, v pairVectors) *Pending {
	t.Helper()
	pr := vectorPairer(t, v)
	pd, err := pr.begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if string(pd.helloReq) != v.Messages.HelloReq {
		t.Fatalf("hello body = %s\nwant          %s", pd.helloReq, v.Messages.HelloReq)
	}
	code, err := NormalizeCode(v.Inputs.Code)
	if err != nil {
		t.Fatal(err)
	}
	if err := pd.readHello([]byte(v.Messages.HelloResp), code); err != nil {
		t.Fatalf("readHello: %v", err)
	}
	return pd
}

func vectorPairer(t *testing.T, v pairVectors) *Pairer {
	t.Helper()
	var facts AppFacts
	if err := json.Unmarshal([]byte(v.Inputs.AppFacts), &facts); err != nil {
		t.Fatal(err)
	}
	return &Pairer{
		Rand:       bytes.NewReader(unhex(t, v.Inputs.AppRandom)),
		Identity:   ed25519.NewKeyFromSeed(unhex(t, v.Inputs.AppSeed)),
		App:        facts.App,
		Name:       facts.Name,
		Version:    facts.Version,
		AllowPlain: facts.AllowPlain,
	}
}

func TestPairVectorsDerivation(t *testing.T) {
	v := loadPairVectors(t)
	d := v.Derived
	pr := vectorPairer(t, v)

	facts, err := pr.appFacts()
	if err != nil {
		t.Fatal(err)
	}
	if string(facts) != v.Inputs.AppFacts {
		t.Errorf("facts_A = %s\nwant      %s", facts, v.Inputs.AppFacts)
	}
	if got := hex.EncodeToString(pr.Identity.Public().(ed25519.PublicKey)); got != d["app_id_pub"] || got != d["app_key_header"] {
		t.Errorf("app id_pub = %s", got)
	}
	if got := Fingerprint(pr.Identity.Public().(ed25519.PublicKey)); got != d["app_fingerprint"] {
		t.Errorf("fingerprint = %s, want %s", got, d["app_fingerprint"])
	}

	k := DeriveK(v.Inputs.Code, unhex(t, v.Inputs.Salt))
	if hex.EncodeToString(k) != d["k"] {
		t.Errorf("K = %x, want %s", k, d["k"])
	}

	pd := vectorPending(t, v)
	checks := map[string][]byte{
		"app_eph_pub":   pd.ephA,
		"app_nonce":     pd.nA,
		"commit":        CommitHash(pd.ephA, pd.nA, pd.factsA),
		"host_eph_pub":  pd.ephB,
		"host_nonce":    pd.nB,
		"hello_sig_msg": HelloSigMessage(pd.helloReq, pd.factsB, pd.ephB, pd.nB),
		"k":             pd.k,
		"ss":            pd.ss,
		"th":            pd.th,
		"prk":           pd.prk,
		"link_key":      pd.linkKey,
		"mac_a":         ConfirmMACA(pd.k, pd.th),
		"host_id_pub":   pd.Facts.PeerIDPub,
		"tls_pin":       pd.Facts.PinBytes,
	}
	for name, got := range checks {
		if hex.EncodeToString(got) != d[name] {
			t.Errorf("%s = %x\nwant %s", name, got, d[name])
		}
	}
	if pd.sid != d["sid"] {
		t.Errorf("sid = %s, want %s", pd.sid, d["sid"])
	}
	if pd.CheckNumber != d["check"] || CheckDisplay(pd.CheckNumber) != d["check_display"] {
		t.Errorf("check = %q (%q), want %q", pd.CheckNumber, CheckDisplay(pd.CheckNumber), d["check"])
	}
	if pd.Facts.Name != "tg-ride" || pd.Facts.Prefix != "445" || pd.Facts.Version != "0.9.0" ||
		pd.Facts.APIPort != 8470 || pd.Facts.AppTLSPort != 8471 || pd.Facts.AllowPlain ||
		strings.Join(pd.Facts.Scopes, ",") != "read,dial" {
		t.Errorf("hello facts = %+v", pd.Facts)
	}
	if pd.Fingerprint() != d["host_fingerprint"] || pd.PinDisplay() != d["tls_pin_display"] {
		t.Errorf("preview display = %s / %s", pd.Fingerprint(), pd.PinDisplay())
	}

	body, err := pd.confirmBody()
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != v.Messages.ConfirmReq {
		t.Errorf("confirm body = %s\nwant           %s", body, v.Messages.ConfirmReq)
	}

	// mac_b is over the final facts.
	if got := hex.EncodeToString(ConfirmMACB(pd.k, pd.th, []byte(v.Inputs.HostFinalFacts))); got != d["mac_b"] {
		t.Errorf("mac_b = %s, want %s", got, d["mac_b"])
	}

	paired, err := pd.readConfirm([]byte(v.Messages.ConfirmResp))
	if err != nil {
		t.Fatalf("readConfirm: %v", err)
	}
	if hex.EncodeToString(paired.LinkKey) != d["link_key"] || paired.CheckNumber != d["check"] {
		t.Errorf("paired = key %x check %s", paired.LinkKey, paired.CheckNumber)
	}
	if !bytes.Equal(paired.Facts.PeerIDPub, unhex(t, d["host_id_pub"])) || !bytes.Equal(paired.Facts.PinBytes, unhex(t, d["tls_pin"])) {
		t.Error("paired facts lost id_pub or tls_pin")
	}
	if paired.AppAllowsPlain {
		t.Error("app allow_plain should be false")
	}

	// Pairing ended: secrets wiped, the link key survives in Paired.
	for name, b := range map[string][]byte{"k": pd.k, "ss": pd.ss, "prk": pd.prk, "linkKey": pd.linkKey, "code": pd.code} {
		if len(b) != 0 && !bytes.Equal(b, make([]byte, len(b))) {
			t.Errorf("%s not wiped: %x", name, b)
		}
	}
	if pd.ephPriv != nil {
		t.Error("ephemeral private key kept")
	}
	if hex.EncodeToString(paired.LinkKey) != d["link_key"] {
		t.Error("wiping the pending pairing changed the paired link key")
	}
}

func TestTLSPinFromVectorKey(t *testing.T) {
	v := loadPairVectors(t)
	spki := unhex(t, v.Derived["tls_spki_der"])
	sum := sha256.Sum256(spki)
	if hex.EncodeToString(sum[:]) != v.Derived["tls_pin"] {
		t.Fatalf("SHA256(spki) = %x", sum)
	}
	if b64.EncodeToString(sum[:]) != v.Derived["tls_pin_b64"] {
		t.Errorf("pin b64 = %s", b64.EncodeToString(sum[:]))
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), unhex(t, v.Inputs.HostTLSKey))
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(der, spki) {
		t.Errorf("SPKI from host_tls_key_p256 = %x", der)
	}
}

func TestNormalizeCode(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"048213930672", "048213930672", true},
		{"0482 1393 0672", "048213930672", true},
		{"0482-1393-0672", "048213930672", true},
		{" 0482 - 1393\t0672 ", "048213930672", true},
		{"04821393067", "", false},
		{"0482139306721", "", false},
		{"04821393067a", "", false},
		{"", "", false},
		{"０４８２１３９３０６７２", "", false}, // full-width digits are not ASCII
	}
	for _, c := range cases {
		got, err := NormalizeCode(c.in)
		if c.ok && (err != nil || got != c.want) {
			t.Errorf("NormalizeCode(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
		if !c.ok && !errors.Is(err, ErrBadCode) {
			t.Errorf("NormalizeCode(%q) err = %v, want ErrBadCode", c.in, err)
		}
	}
}

// hostSide lets negative tests forge answers that are correctly signed by
// the vector host key, so only the property under test is wrong.
type hostSide struct {
	key ed25519.PrivateKey
	v   pairVectors
}

func newHostSide(t *testing.T, v pairVectors) hostSide {
	return hostSide{key: ed25519.NewKeyFromSeed(unhex(t, v.Inputs.HostSeed)), v: v}
}

func (h hostSide) helloResp(t *testing.T, helloReq []byte, facts string, mutate func(m map[string]any)) []byte {
	t.Helper()
	var orig map[string]json.RawMessage
	if err := json.Unmarshal([]byte(h.v.Messages.HelloResp), &orig); err != nil {
		t.Fatal(err)
	}
	str := func(k string) string {
		var s string
		_ = json.Unmarshal(orig[k], &s)
		return s
	}
	eph, _ := b64.DecodeString(str("eph"))
	n, _ := b64.DecodeString(str("n"))
	sig := ed25519Sign(h.key, ctxHello, HelloSigMessage(helloReq, []byte(facts), eph, n))
	m := map[string]any{"v": 1, "sid": str("sid"), "salt": str("salt"), "eph": str("eph"), "n": str("n"), "sig": b64.EncodeToString(sig)}
	if mutate != nil {
		mutate(m)
	}
	// facts must stay raw bytes, so splice it in by hand.
	rest, _ := json.Marshal(m)
	return []byte(`{"facts":` + facts + `,` + string(rest[1:]))
}

func (h hostSide) confirmResp(t *testing.T, pd *Pending, facts string, tamper string) []byte {
	t.Helper()
	mac := ConfirmMACB(pd.k, pd.th, []byte(facts))
	sum := sha256.Sum256([]byte(facts))
	sig := ed25519Sign(h.key, ctxConfirmB, append(append([]byte{}, pd.th...), sum[:]...))
	switch tamper {
	case "mac":
		mac[0] ^= 1
	case "sig":
		sig[0] ^= 1
	}
	return []byte(`{"v":1,"ok":true,"facts":` + facts + `,"mac":"` + b64.EncodeToString(mac) + `","sig":"` + b64.EncodeToString(sig) + `"}`)
}

func TestReadHelloRejects(t *testing.T) {
	v := loadPairVectors(t)
	host := newHostSide(t, v)
	facts := v.Inputs.HostFacts
	swap := func(old, new string) string {
		if !strings.Contains(facts, old) {
			t.Fatalf("facts lack %q", old)
		}
		return strings.Replace(facts, old, new, 1)
	}
	cases := []struct {
		name   string
		facts  string
		mutate func(m map[string]any)
		raw    string
	}{
		{name: "not json", raw: "nope"},
		{name: "version 2", facts: facts, mutate: func(m map[string]any) { m["v"] = 2 }},
		{name: "bad sid", facts: facts, mutate: func(m map[string]any) { m["sid"] = "XYZ" }},
		{name: "short salt", facts: facts, mutate: func(m map[string]any) { m["salt"] = "AQID" }},
		{name: "short eph", facts: facts, mutate: func(m map[string]any) { m["eph"] = "AQID" }},
		{name: "sig tampered", facts: facts, mutate: func(m map[string]any) {
			s, _ := b64.DecodeString(m["sig"].(string))
			s[5] ^= 1
			m["sig"] = b64.EncodeToString(s)
		}},
		{name: "kind app", facts: swap(`"kind":"tailgate"`, `"kind":"app"`)},
		{name: "name with space", facts: swap(`"name":"tg-ride"`, `"name":"tg ride"`)},
		{name: "name starts with dash", facts: swap(`"name":"tg-ride"`, `"name":"-tg"`)},
		{name: "prefix 5 digits", facts: swap(`"prefix":"445"`, `"prefix":"44512"`)},
		{name: "prefix letters", facts: swap(`"prefix":"445"`, `"prefix":"4a5"`)},
		{name: "api port 0", facts: swap(`"api_port":8470`, `"api_port":0`)},
		{name: "tls port too big", facts: swap(`"app_tls_port":8471`, `"app_tls_port":70000`)},
		{name: "scopes without read", facts: swap(`"scopes":["read","dial"]`, `"scopes":["dial"]`)},
		// Unknown scope words are ignored (apps.md §3.2 at ca66b76); a
		// string that isn't a scope word is still refused.
		{name: "scope not a word (upper case)", facts: swap(`"scopes":["read","dial"]`, `"scopes":["read","Dial"]`)},
		{name: "scope not a word (space)", facts: swap(`"scopes":["read","dial"]`, `"scopes":["read","place calls"]`)},
		{name: "scope not a word (digit first)", facts: swap(`"scopes":["read","dial"]`, `"scopes":["read","2fa"]`)},
		{name: "scope not a word (empty)", facts: swap(`"scopes":["read","dial"]`, `"scopes":["read",""]`)},
		{name: "scope not a word (33 chars)", facts: swap(`"scopes":["read","dial"]`, `"scopes":["read","`+strings.Repeat("a", 33)+`"]`)},
		{name: "scope not a word (dash)", facts: swap(`"scopes":["read","dial"]`, `"scopes":["read","dial-out"]`)},
		{name: "short pin", facts: swap(`"tls_pin":"fDPzES0wUyN54YZY2LKpNJw5zdi/jP084ENGfQMxVr8"`, `"tls_pin":"fDPz"`)},
		{name: "version too long", facts: swap(`"version":"0.9.0"`, `"version":"`+strings.Repeat("9", 33)+`"`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pr := vectorPairer(t, v)
			pd, err := pr.begin()
			if err != nil {
				t.Fatal(err)
			}
			resp := []byte(c.raw)
			if c.raw == "" {
				resp = host.helloResp(t, pd.helloReq, c.facts, c.mutate)
			}
			if err := pd.readHello(resp, v.Inputs.Code); !errors.Is(err, ErrPairingFailed) {
				t.Errorf("readHello err = %v, want ErrPairingFailed", err)
			}
			if pd.CheckNumber != "" || pd.linkKey != nil {
				t.Error("failed hello left a check number or key behind")
			}
		})
	}

	// Sanity: the forging helper reproduces a valid answer.
	pr := vectorPairer(t, v)
	pd, _ := pr.begin()
	if err := pd.readHello(host.helloResp(t, pd.helloReq, facts, nil), v.Inputs.Code); err != nil {
		t.Fatalf("re-signed vector hello rejected: %v", err)
	}
}

// TestReadHelloIgnoresUnknownScopes: a scope word Nymeria doesn't know is
// ignored, not refused (apps.md §3.2 at ca66b76: forward compatibility).
// Only the scopes Nymeria knows are kept.
func TestReadHelloIgnoresUnknownScopes(t *testing.T) {
	v := loadPairVectors(t)
	host := newHostSide(t, v)
	for _, tc := range []struct {
		scopes string
		want   string
	}{
		{`["read","dial","radio_relay"]`, "read,dial"},
		{`["read","future_scope_with_many_chars_xxx"]`, "read"},
		{`["read","admin"]`, "read"}, // Tailgate never grants it; a word Nymeria doesn't know
		{`["z","read","positions","join"]`, "read,positions,join"},
	} {
		facts := strings.Replace(v.Inputs.HostFacts, `"scopes":["read","dial"]`, `"scopes":`+tc.scopes, 1)
		pd, err := vectorPairer(t, v).begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := pd.readHello(host.helloResp(t, pd.helloReq, facts, nil), v.Inputs.Code); err != nil {
			t.Errorf("%s: readHello = %v, want accepted", tc.scopes, err)
			continue
		}
		if got := strings.Join(pd.Facts.Scopes, ","); got != tc.want {
			t.Errorf("%s: scopes = %s, want %s", tc.scopes, got, tc.want)
		}
	}
}

// facts_A must reach round 2 as the exact bytes committed in round 1, even
// when the install name holds characters json.Marshal would HTML-escape.
func TestConfirmBodyKeepsCommittedFacts(t *testing.T) {
	v := loadPairVectors(t)
	host := newHostSide(t, v)
	for _, name := range []string{"K&R <North>", "a>b", "<&>"} {
		t.Run(name, func(t *testing.T) {
			pr := vectorPairer(t, v)
			pr.Name = name
			pd, err := pr.begin()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(pd.factsA, []byte(name)) {
				t.Fatalf("factsA %s escaped the name", pd.factsA)
			}
			if err := pd.readHello(host.helloResp(t, pd.helloReq, v.Inputs.HostFacts, nil), v.Inputs.Code); err != nil {
				t.Fatal(err)
			}
			body, err := pd.confirmBody()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(body, pd.factsA) {
				t.Errorf("confirm body %s does not carry facts_A %s verbatim", body, pd.factsA)
			}
		})
	}
}

// The plain-HTTP choice stored with the link is the one committed in
// facts_A, even if the Pairer changes between the rounds.
func TestPendingAllowPlainIsCommitted(t *testing.T) {
	v := loadPairVectors(t)
	pr := vectorPairer(t, v)
	pr.AllowPlain = true
	pd, err := pr.begin()
	if err != nil {
		t.Fatal(err)
	}
	pr.AllowPlain = false
	if !pd.AppAllowsPlain() {
		t.Error("AppAllowsPlain followed the Pairer instead of facts_A")
	}
}

func TestReadConfirmRejects(t *testing.T) {
	v := loadPairVectors(t)
	host := newHostSide(t, v)
	final := v.Inputs.HostFinalFacts
	otherKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32)).Public().(ed25519.PublicKey)
	cases := []struct {
		name, facts, tamper, raw, want string
	}{
		{name: "not json", raw: "{", want: "confirm answer"},
		{name: "ok false", raw: strings.Replace(v.Messages.ConfirmResp, `"ok":true`, `"ok":false`, 1), want: "not ok"},
		{name: "mac tampered", facts: final, tamper: "mac", want: "confirm mac does not verify"},
		{name: "sig tampered", facts: final, tamper: "sig", want: "confirm signature does not verify"},
		{name: "final id_pub differs", facts: strings.Replace(final, "gTl3Dqh9F19Wo1Rmw0x+zMuNipG07jeiXfYPW4/Js5Q", b64.EncodeToString(otherKey), 1), want: "key changed"},
		{name: "final tls_pin differs", facts: strings.Replace(final, "fDPzES0wUyN54YZY2LKpNJw5zdi/jP084ENGfQMxVr8", b64.EncodeToString(bytes.Repeat([]byte{7}, 32)), 1), want: "pin changed"},
		{name: "final facts invalid", facts: strings.Replace(final, `"name":"tg-ride"`, `"name":""`, 1), want: "final facts: name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pd := vectorPending(t, v)
			resp := []byte(c.raw)
			if c.raw == "" {
				resp = host.confirmResp(t, pd, c.facts, c.tamper)
			}
			paired, err := pd.readConfirm(resp)
			if !errors.Is(err, ErrPairingFailed) || paired != nil {
				t.Fatalf("readConfirm = %v, %v; want nil, ErrPairingFailed", paired, err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %q, want it to say %q", err, c.want)
			}
		})
	}

	// Sanity: the forging helper reproduces a valid answer, and final facts
	// may legitimately differ from hello's in fields other than id_pub and
	// tls_pin (for example scopes narrowed).
	pd := vectorPending(t, v)
	narrowed := strings.Replace(final, `"scopes":["read","dial"]`, `"scopes":["read"]`, 1)
	paired, err := pd.readConfirm(host.confirmResp(t, pd, narrowed, ""))
	if err != nil {
		t.Fatalf("re-signed confirm rejected: %v", err)
	}
	if strings.Join(paired.Facts.Scopes, ",") != "read" {
		t.Errorf("final scopes = %v, want the final facts' [read]", paired.Facts.Scopes)
	}
}

func TestPairedLinkRow(t *testing.T) {
	v := loadPairVectors(t)
	pd := vectorPending(t, v)
	paired, err := pd.readConfirm([]byte(v.Messages.ConfirmResp))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
	l := paired.Link("tg-ride.local.mesh", "tg-ride.local.mesh", "Maria", at)
	if l.Address != "tg-ride.local.mesh" || l.Host != "tg-ride.local.mesh" || l.APIPort != 8470 || l.AppTLSPort != 8471 ||
		l.Name != "tg-ride" || l.Prefix != "445" || l.Version != "0.9.0" || l.CheckNumber != "849423" ||
		l.SeqOut != 0 || l.HostAllowsPlain || l.AppAllowsPlain || !l.PairedAt.Equal(at) || l.PairedBy != "Maria" ||
		strings.Join(l.Scopes, ",") != "read,dial" {
		t.Errorf("link row = %+v", l)
	}
	if hex.EncodeToString(l.LinkKey) != v.Derived["link_key"] || hex.EncodeToString(l.TLSPin) != v.Derived["tls_pin"] ||
		hex.EncodeToString(l.PeerIDPub) != v.Derived["host_id_pub"] {
		t.Error("link row bytes wrong")
	}
}
