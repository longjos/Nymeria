package tailgate

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSignRequestsFromVectors(t *testing.T) {
	v := loadSignVectors(t)
	key := unhex(t, v.LinkKey)
	appPub := unhex(t, v.AppIDPub)
	for _, r := range v.Requests {
		t.Run(r.Name, func(t *testing.T) {
			canon := Canonical(r.Method, r.Target, r.Seq, []byte(r.Body))
			if got := hex.EncodeToString(canon); got != r.Canonical {
				t.Errorf("canonical = %s\nwant        %s", got, r.Canonical)
			}
			mac := RequestMAC(key, r.Method, r.Target, r.Seq, []byte(r.Body))
			if got := hex.EncodeToString(mac); got != r.MAC {
				t.Errorf("mac = %s, want %s", got, r.MAC)
			}
			if got := b64.EncodeToString(mac); got != r.MACB64 {
				t.Errorf("mac b64 = %s, want %s", got, r.MACB64)
			}
			if got := HeaderValue(appPub, r.Seq, mac); got != r.Header {
				t.Errorf("header = %q\nwant     %q", got, r.Header)
			}

			h, err := ParseRequestHeader(r.Header)
			if err != nil {
				t.Fatalf("parse header: %v", err)
			}
			if !bytes.Equal(h.Key, appPub) || h.Seq != r.Seq || !bytes.Equal(h.MAC, mac) {
				t.Errorf("parsed header = %+v", h)
			}
			if seq, err := VerifyRequest(key, r.Method, r.Target, []byte(r.Body), r.Header); err != nil || seq != r.Seq {
				t.Errorf("VerifyRequest = %d, %v", seq, err)
			}
		})
	}
}

func TestVerifyResponsesFromVectors(t *testing.T) {
	v := loadSignVectors(t)
	key := unhex(t, v.LinkKey)
	for _, r := range v.Responses {
		t.Run(r.Name, func(t *testing.T) {
			reqMAC := unhex(t, r.ReqMAC)
			mac, err := ParseRespHeader(r.Header)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if hex.EncodeToString(mac) != r.MAC {
				t.Errorf("parsed mac = %x, want %s", mac, r.MAC)
			}
			if got := hex.EncodeToString(ResponseMAC(key, r.Status, reqMAC, []byte(r.Body))); got != r.MAC {
				t.Errorf("ResponseMAC = %s, want %s", got, r.MAC)
			}
			if got := RespHeaderValue(ResponseMAC(key, r.Status, reqMAC, []byte(r.Body))); got != r.Header {
				t.Errorf("RespHeaderValue = %q, want %q", got, r.Header)
			}
			if err := VerifyResponse(key, r.Status, reqMAC, []byte(r.Body), r.Header); err != nil {
				t.Errorf("VerifyResponse: %v", err)
			}
		})
	}
}

func TestStreamFramesFromVectors(t *testing.T) {
	v := loadSignVectors(t)
	key := unhex(t, v.LinkKey)
	reqMAC := unhex(t, v.Stream.StreamReqMAC)
	var last int64
	for _, f := range v.Stream.Frames {
		t.Run(f.Topic, func(t *testing.T) {
			fr, err := ParseFrameLine([]byte(f.Line))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if fr.Seq != f.Seq || fr.Topic != f.Topic {
				t.Errorf("seq/topic = %d/%q, want %d/%q", fr.Seq, fr.Topic, f.Seq, f.Topic)
			}
			if string(fr.Data) != f.Data {
				t.Errorf("data bytes = %s\nwant         %s", fr.Data, f.Data)
			}
			if hex.EncodeToString(fr.MAC) != f.MAC {
				t.Errorf("mac = %x, want %s", fr.MAC, f.MAC)
			}
			if got := hex.EncodeToString(FrameMAC(key, reqMAC, f.Seq, f.Topic, []byte(f.Data))); got != f.MAC {
				t.Errorf("FrameMAC = %s, want %s", got, f.MAC)
			}
			if err := VerifyFrame(key, reqMAC, fr.Seq, fr.Topic, fr.Data, fr.MAC); err != nil {
				t.Errorf("VerifyFrame: %v", err)
			}
			if !FrameSeqOK(last, fr.Seq) {
				t.Errorf("frame seq %d after %d rejected", fr.Seq, last)
			}
			last = fr.Seq
			if got := string(FrameLine(key, reqMAC, f.Seq, f.Topic, []byte(f.Data))); got != f.Line {
				t.Errorf("FrameLine = %s\nwant        %s", got, f.Line)
			}
		})
	}
}

func TestNegativeVectorsFail(t *testing.T) {
	v := loadSignVectors(t)
	key := unhex(t, v.LinkKey)
	for _, n := range v.Negative {
		t.Run(n.Name, func(t *testing.T) {
			switch n.Kind {
			case "request":
				if _, err := VerifyRequest(key, n.Method, n.Target, []byte(n.Body), n.Header); !errors.Is(err, ErrBadMAC) {
					t.Errorf("VerifyRequest err = %v, want ErrBadMAC", err)
				}
			case "response":
				err := VerifyResponse(key, n.Status, unhex(t, n.ReqMAC), []byte(n.Body), n.Header)
				if !errors.Is(err, ErrBadResponseMAC) {
					t.Errorf("VerifyResponse err = %v, want ErrBadResponseMAC", err)
				}
			case "frame":
				fr, err := ParseFrameLine([]byte(n.Line))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if err := VerifyFrame(key, unhex(t, n.ReqMAC), fr.Seq, fr.Topic, fr.Data, fr.MAC); !errors.Is(err, ErrBadFrameMAC) {
					t.Errorf("VerifyFrame err = %v, want ErrBadFrameMAC", err)
				}
			default:
				t.Fatalf("unknown negative kind %q", n.Kind)
			}
		})
	}
}

func TestSeqRulesFromVectors(t *testing.T) {
	v := loadSignVectors(t)
	for _, r := range v.SeqRules {
		var got bool
		switch r.Kind {
		case "request":
			got = RequestSeqOK(r.Last, r.Got)
		case "frame":
			got = FrameSeqOK(r.Last, r.Got)
		default:
			t.Fatalf("unknown seq rule kind %q", r.Kind)
		}
		if got != r.Accept {
			t.Errorf("%s seq last=%d got=%d: accept=%v, want %v", r.Kind, r.Last, r.Got, got, r.Accept)
		}
	}
	// seq is 1 to 2^63-1.
	if RequestSeqOK(0, 0) || RequestSeqOK(-5, -1) {
		t.Error("non-positive request seq accepted")
	}
}

func TestParseRequestHeaderRejectsBadLayout(t *testing.T) {
	good := "v=1, key=8a88e3dd7409f195fd52db2d3cba5d72ca6709bf1d94121bf3748801b40f6f5c, seq=1, mac=VUQq6lRtYprvFD+2n8BpHfAx1NP6NFkTl9psEDM4TNI"
	if _, err := ParseRequestHeader(good); err != nil {
		t.Fatalf("good header rejected: %v", err)
	}
	bad := map[string]string{
		"empty":           "",
		"version 2":       strings.Replace(good, "v=1", "v=2", 1),
		"order swapped":   "key=8a88e3dd7409f195fd52db2d3cba5d72ca6709bf1d94121bf3748801b40f6f5c, v=1, seq=1, mac=VUQq6lRtYprvFD+2n8BpHfAx1NP6NFkTl9psEDM4TNI",
		"no space":        strings.ReplaceAll(good, ", ", ","),
		"upper hex key":   strings.Replace(good, "8a88e3dd", "8A88E3DD", 1),
		"short key":       strings.Replace(good, "key=8a88", "key=8a", 1),
		"leading zero":    strings.Replace(good, "seq=1", "seq=01", 1),
		"zero seq":        strings.Replace(good, "seq=1", "seq=0", 1),
		"negative seq":    strings.Replace(good, "seq=1", "seq=-1", 1),
		"seq overflow":    strings.Replace(good, "seq=1", "seq=9223372036854775808", 1),
		"padded mac":      good + "=",
		"short mac":       strings.Replace(good, "mac=VUQq6l", "mac=", 1),
		"extra pair":      good + ", x=1",
		"missing mac":     "v=1, key=8a88e3dd7409f195fd52db2d3cba5d72ca6709bf1d94121bf3748801b40f6f5c, seq=1",
		"plus sign seq":   strings.Replace(good, "seq=1", "seq=+1", 1),
		"trailing spaces": good + " ",
	}
	for name, h := range bad {
		if _, err := ParseRequestHeader(h); err == nil {
			t.Errorf("%s: header %q accepted", name, h)
		}
	}
}

func TestParseRespHeaderRejectsBadLayout(t *testing.T) {
	for _, h := range []string{"", "mac=", "mac=XN5Ni8agJwIP2hPuyFWw7MO99QSaSFkARvmzNJTvjns=", "MAC=XN5Ni8agJwIP2hPuyFWw7MO99QSaSFkARvmzNJTvjns", "mac=!!"} {
		if _, err := ParseRespHeader(h); err == nil {
			t.Errorf("resp header %q accepted", h)
		}
	}
	// A missing response header fails verification as a bad MAC.
	if err := VerifyResponse(make([]byte, 32), 200, make([]byte, 32), nil, ""); !errors.Is(err, ErrBadResponseMAC) {
		t.Errorf("missing header err = %v", err)
	}
}

func TestParseFrameLineRejectsJunk(t *testing.T) {
	for _, l := range []string{
		"",
		"not json",
		`{"seq":1,"topic":"ping","data":{"as_of":1}}`,                                                     // no mac
		`{"seq":0,"topic":"ping","data":{"as_of":1},"mac":"unInsGHZybKG/R2lzlNRsZI1EmoOX1R+k85Et7f+YjQ"}`, // seq 0
		`{"seq":2,"topic":"","data":{"as_of":1},"mac":"unInsGHZybKG/R2lzlNRsZI1EmoOX1R+k85Et7f+YjQ"}`,     // no topic
		`{"seq":2,"topic":"ping","mac":"unInsGHZybKG/R2lzlNRsZI1EmoOX1R+k85Et7f+YjQ"}`,                    // no data
		`{"seq":2,"topic":"ping","data":{"as_of":1},"mac":"short"}`,
	} {
		if _, err := ParseFrameLine([]byte(l)); err == nil {
			t.Errorf("frame line %q accepted", l)
		}
	}
}

// TestVectorResponseBodiesAreRawTailgateOutput: at bebb90f the response
// bodies are Tailgate's own bytes, one JSON value plus "\n", and the MAC
// covers that newline (apps.md §1). Error bodies name their fields.
func TestVectorResponseBodiesAreRawTailgateOutput(t *testing.T) {
	v := loadSignVectors(t)
	key := unhex(t, v.LinkKey)
	byName := map[string]ErrorBody{}
	for _, r := range v.Responses {
		if r.Body == "" {
			continue // stream open, unlink 204
		}
		if !strings.HasSuffix(r.Body, "}\n") {
			t.Errorf("%s: body %q does not end with a newline", r.Name, r.Body)
			continue
		}
		trimmed := []byte(strings.TrimSuffix(r.Body, "\n"))
		if err := VerifyResponse(key, r.Status, unhex(t, r.ReqMAC), trimmed, r.Header); err == nil {
			t.Errorf("%s: MAC verified without the trailing newline", r.Name)
		}
		if r.Status >= 400 {
			var eb ErrorBody
			if err := json.Unmarshal([]byte(r.Body), &eb); err != nil {
				t.Fatalf("%s: %v", r.Name, err)
			}
			byName[r.Name] = eb
		}
	}
	checks := []struct {
		name string
		ok   func(ErrorBody) bool
	}{
		{"dial busy", func(e ErrorBody) bool { return e.Field == "from" && e.Error == "2101 is on a call." }},
		{"no dial scope", func(e ErrorBody) bool { return e.Field == "scopes" && e.Error == "This app link can't place calls." }},
		{"stale seq", func(e ErrorBody) bool { return e.Error == "stale seq" && e.SeqIn == 1041 && e.Field == "" }},
		{"encrypted link on the plain port", func(e ErrorBody) bool {
			return e.AppTLSPort == 8471 && e.Error == "this link is encrypted"
		}},
	}
	for _, c := range checks {
		eb, ok := byName[c.name]
		if !ok {
			t.Errorf("vector response %q missing", c.name)
			continue
		}
		if !c.ok(eb) {
			t.Errorf("%s: error body %+v", c.name, eb)
		}
	}
}
