package tailgate

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// Loaders for the vendored tailgate-app-v1 vectors (testdata/README.md).
// Byte values are lower-case hex unless the field name ends in _b64.

type signVectors struct {
	LinkKey  string `json:"link_key"`
	AppIDPub string `json:"app_id_pub"`
	Requests []struct {
		Name       string `json:"name"`
		Method     string `json:"method"`
		Target     string `json:"target"`
		Seq        int64  `json:"seq"`
		Body       string `json:"body"`
		BodySHA256 string `json:"body_sha256"`
		Canonical  string `json:"canonical"`
		MAC        string `json:"mac"`
		MACB64     string `json:"mac_b64"`
		Header     string `json:"header"`
	} `json:"requests"`
	Responses []struct {
		Name   string `json:"name"`
		Status int    `json:"status"`
		ReqMAC string `json:"req_mac"`
		Body   string `json:"body"`
		MAC    string `json:"mac"`
		Header string `json:"header"`
	} `json:"responses"`
	Stream struct {
		StreamReqMAC string `json:"stream_req_mac"`
		Frames       []struct {
			Seq   int64  `json:"seq"`
			Topic string `json:"topic"`
			Data  string `json:"data"`
			MAC   string `json:"mac"`
			Line  string `json:"line"`
		} `json:"frames"`
	} `json:"stream"`
	Negative []struct {
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		Method string `json:"method"`
		Target string `json:"target"`
		Body   string `json:"body"`
		Header string `json:"header"`
		Status int    `json:"status"`
		ReqMAC string `json:"req_mac"`
		Line   string `json:"line"`
	} `json:"negative"`
	SeqRules []struct {
		Kind   string `json:"kind"`
		Last   int64  `json:"last"`
		Got    int64  `json:"got"`
		Accept bool   `json:"accept"`
	} `json:"seq_rules"`
}

type pairVectors struct {
	Inputs struct {
		Code           string `json:"code"`
		Salt           string `json:"salt"`
		AppSeed        string `json:"app_ed25519_seed"`
		HostSeed       string `json:"host_ed25519_seed"`
		AppRandom      string `json:"app_random"`
		HostRandom     string `json:"host_random"`
		HostTLSKey     string `json:"host_tls_key_p256"`
		AppFacts       string `json:"app_facts"`
		HostFacts      string `json:"host_facts"`
		HostFinalFacts string `json:"host_final_facts"`
	} `json:"inputs"`
	Derived  map[string]string `json:"derived"`
	Messages struct {
		HelloReq    string `json:"hello_req"`
		HelloResp   string `json:"hello_resp"`
		ConfirmReq  string `json:"confirm_req"`
		ConfirmResp string `json:"confirm_resp"`
	} `json:"messages"`
}

func loadSignVectors(t *testing.T) signVectors {
	t.Helper()
	var v signVectors
	loadJSON(t, "testdata/sign_vectors.json", &v)
	if len(v.Requests) == 0 || len(v.Responses) == 0 || len(v.Stream.Frames) == 0 || len(v.Negative) == 0 || len(v.SeqRules) == 0 {
		t.Fatal("sign vectors incomplete")
	}
	return v
}

func loadPairVectors(t *testing.T) pairVectors {
	t.Helper()
	var v pairVectors
	loadJSON(t, "testdata/pair_vectors.json", &v)
	if v.Messages.HelloReq == "" || v.Derived["link_key"] == "" {
		t.Fatal("pair vectors incomplete")
	}
	return v
}

func loadJSON(t *testing.T, path string, into any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}
