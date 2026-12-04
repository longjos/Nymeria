package tailgate

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Signing for tailgate-app-v1 (apps.md §5, §6.2). Every MAC is HMAC-SHA256
// with the link key over the exact bytes sent; nothing is re-encoded.

// Header names.
const (
	HeaderRequest  = "Tailgate-App"
	HeaderResponse = "Tailgate-App-Resp"
)

const macLen = sha256.Size

// Canonical is the request string the MAC covers:
// "tga1\n" METHOD "\n" target "\n" seq "\n" SHA256(body).
// target is the request-target exactly as sent (req.URL.RequestURI()).
func Canonical(method, target string, seq int64, body []byte) []byte {
	sum := sha256.Sum256(body)
	var b bytes.Buffer
	b.WriteString("tga1\n")
	b.WriteString(strings.ToUpper(method))
	b.WriteByte('\n')
	b.WriteString(target)
	b.WriteByte('\n')
	b.WriteString(strconv.FormatInt(seq, 10))
	b.WriteByte('\n')
	b.Write(sum[:])
	return b.Bytes()
}

func hmacSum(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

// RequestMAC is HMAC(link_key, Canonical(...)).
func RequestMAC(linkKey []byte, method, target string, seq int64, body []byte) []byte {
	return hmacSum(linkKey, Canonical(method, target, seq, body))
}

// HeaderValue is the Tailgate-App request header:
// "v=1, key=<64 lower hex>, seq=<n>, mac=<b64>".
func HeaderValue(appIDPub []byte, seq int64, mac []byte) string {
	return "v=1, key=" + hex.EncodeToString(appIDPub) + ", seq=" + strconv.FormatInt(seq, 10) + ", mac=" + b64.EncodeToString(mac)
}

// RequestHeader is a parsed Tailgate-App header.
type RequestHeader struct {
	Key []byte // app id_pub, 32 bytes
	Seq int64
	MAC []byte // 32 bytes
}

// ParseRequestHeader parses the Tailgate-App header strictly: the four
// pairs in order, separated by ", ", seq decimal without leading zeros in
// 1..2^63-1, key 64 lower-case hex, mac unpadded base64 of 32 bytes.
func ParseRequestHeader(h string) (RequestHeader, error) {
	var out RequestHeader
	parts := strings.Split(h, ", ")
	if len(parts) != 4 {
		return out, fmt.Errorf("tailgate: header has %d parts, want 4", len(parts))
	}
	val := func(i int, name string) (string, error) {
		v, ok := strings.CutPrefix(parts[i], name+"=")
		if !ok {
			return "", fmt.Errorf("tailgate: header part %d is not %s=", i+1, name)
		}
		return v, nil
	}
	v, err := val(0, "v")
	if err != nil {
		return out, err
	}
	if v != "1" {
		return out, fmt.Errorf("tailgate: header version %q", v)
	}
	k, err := val(1, "key")
	if err != nil {
		return out, err
	}
	if len(k) != 64 || strings.ToLower(k) != k {
		return out, errors.New("tailgate: header key is not 64 lower-case hex")
	}
	if out.Key, err = hex.DecodeString(k); err != nil {
		return out, errors.New("tailgate: header key is not hex")
	}
	s, err := val(2, "seq")
	if err != nil {
		return out, err
	}
	if out.Seq, err = parseSeq(s); err != nil {
		return out, err
	}
	m, err := val(3, "mac")
	if err != nil {
		return out, err
	}
	if out.MAC, err = decodeMAC(m); err != nil {
		return out, err
	}
	return out, nil
}

func parseSeq(s string) (int64, error) {
	if s == "" || s[0] < '1' || s[0] > '9' {
		return 0, fmt.Errorf("tailgate: bad seq %q", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("tailgate: bad seq %q", s)
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("tailgate: bad seq %q", s)
	}
	return n, nil
}

func decodeMAC(s string) ([]byte, error) {
	b, err := b64.Strict().DecodeString(s)
	if err != nil || len(b) != macLen {
		return nil, errors.New("tailgate: mac is not unpadded base64 of 32 bytes")
	}
	return b, nil
}

// VerifyRequest checks a Tailgate-App header against the request (the
// Tailgate side, used by the fake). It returns the header's seq; the caller
// applies the seq rule. A MAC that does not verify is ErrBadMAC.
func VerifyRequest(linkKey []byte, method, target string, body []byte, header string) (int64, error) {
	h, err := ParseRequestHeader(header)
	if err != nil {
		return 0, err
	}
	if !hmac.Equal(h.MAC, RequestMAC(linkKey, method, target, h.Seq, body)) {
		return 0, ErrBadMAC
	}
	return h.Seq, nil
}

// ResponseMAC is HMAC(link_key, "tga1R\n" status "\n" req_mac SHA256(body)).
// body is empty for 204 and for text/event-stream.
func ResponseMAC(linkKey []byte, status int, reqMAC, body []byte) []byte {
	sum := sha256.Sum256(body)
	return hmacSum(linkKey, []byte("tga1R\n"+strconv.Itoa(status)+"\n"), reqMAC, sum[:])
}

// RespHeaderValue is the Tailgate-App-Resp header: "mac=<b64>".
func RespHeaderValue(mac []byte) string { return "mac=" + b64.EncodeToString(mac) }

// ParseRespHeader parses "mac=<b64>".
func ParseRespHeader(h string) ([]byte, error) {
	m, ok := strings.CutPrefix(h, "mac=")
	if !ok {
		return nil, errors.New("tailgate: response header is not mac=")
	}
	return decodeMAC(m)
}

// VerifyResponse checks an answer's Tailgate-App-Resp header. Any failure,
// including a missing or malformed header, is ErrBadResponseMAC.
func VerifyResponse(linkKey []byte, status int, reqMAC, body []byte, header string) error {
	mac, err := ParseRespHeader(header)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadResponseMAC, err)
	}
	if !hmac.Equal(mac, ResponseMAC(linkKey, status, reqMAC, body)) {
		return ErrBadResponseMAC
	}
	return nil
}

// Frame is one parsed stream frame. Data is the exact bytes of the frame's
// data value, as the MAC covers them.
type Frame struct {
	Seq   int64
	Topic string
	Data  json.RawMessage
	MAC   []byte
}

type wireFrame struct {
	Seq   int64           `json:"seq"`
	Topic string          `json:"topic"`
	Data  json.RawMessage `json:"data"`
	MAC   string          `json:"mac"`
}

// ParseFrameLine parses the JSON of an SSE data: line (without "data: ").
// It does not verify the MAC; call VerifyFrame.
func ParseFrameLine(line []byte) (Frame, error) {
	var w wireFrame
	if err := json.Unmarshal(line, &w); err != nil {
		return Frame{}, fmt.Errorf("tailgate: bad frame: %w", err)
	}
	if w.Seq < 1 {
		return Frame{}, errors.New("tailgate: frame has no seq")
	}
	if w.Topic == "" {
		return Frame{}, errors.New("tailgate: frame has no topic")
	}
	if len(w.Data) == 0 {
		return Frame{}, errors.New("tailgate: frame has no data")
	}
	mac, err := decodeMAC(w.MAC)
	if err != nil {
		return Frame{}, err
	}
	return Frame{Seq: w.Seq, Topic: w.Topic, Data: w.Data, MAC: mac}, nil
}

// FrameMAC is HMAC(link_key, "tga1F\n" stream_req_mac "\n" seq "\n" topic
// "\n" SHA256(data)).
func FrameMAC(linkKey, streamReqMAC []byte, seq int64, topic string, data []byte) []byte {
	sum := sha256.Sum256(data)
	return hmacSum(linkKey,
		[]byte("tga1F\n"), streamReqMAC,
		[]byte("\n"+strconv.FormatInt(seq, 10)+"\n"+topic+"\n"), sum[:])
}

// VerifyFrame checks a frame's MAC; failure is ErrBadFrameMAC.
func VerifyFrame(linkKey, streamReqMAC []byte, seq int64, topic string, data, mac []byte) error {
	if !hmac.Equal(mac, FrameMAC(linkKey, streamReqMAC, seq, topic, data)) {
		return ErrBadFrameMAC
	}
	return nil
}

// FrameLine renders a frame exactly as Tailgate writes it on the data:
// line: {"seq":N,"topic":"T","data":D,"mac":"M"}. data must be compact JSON.
func FrameLine(linkKey, streamReqMAC []byte, seq int64, topic string, data []byte) []byte {
	topicJSON, _ := json.Marshal(topic)
	var b bytes.Buffer
	b.WriteString(`{"seq":`)
	b.WriteString(strconv.FormatInt(seq, 10))
	b.WriteString(`,"topic":`)
	b.Write(topicJSON)
	b.WriteString(`,"data":`)
	b.Write(data)
	b.WriteString(`,"mac":"`)
	b.WriteString(b64.EncodeToString(FrameMAC(linkKey, streamReqMAC, seq, topic, data)))
	b.WriteString(`"}`)
	return b.Bytes()
}

// RequestSeqOK is Tailgate's request seq rule: strictly greater than the
// last accepted, gaps fine.
func RequestSeqOK(last, got int64) bool { return got >= 1 && got > last }

// FrameSeqOK is the stream rule: exactly one more than the last frame
// (the hello is 1). Anything else means reconnect.
func FrameSeqOK(last, got int64) bool { return got == last+1 }
