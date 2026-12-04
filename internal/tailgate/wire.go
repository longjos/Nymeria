package tailgate

// Wire types for tailgate-app-v1 (Tailgate docs/integration/apps.md).
// Keys are the contract's snake_case; unknown keys are ignored by
// encoding/json, as the contract requires.

// Stream topics (apps.md §6.2).
const (
	TopicHello    = "hello"
	TopicPing     = "ping"
	TopicNode     = "node"
	TopicEvent    = "event"
	TopicRoles    = "roles"
	TopicPresence = "presence"
	TopicCalls    = "calls"
	TopicPhones   = "phones"
	TopicLink     = "link"
	TopicCallFrom = "callfrom"
)

// Holder kinds (apps.md §7.1).
const (
	HolderExtension = "extension"
	HolderPerson    = "person"
	HolderOutside   = "outside"
)

// Transports (apps.md §4).
const (
	TransportTLS   = "tls"
	TransportPlain = "plain"
)

// Discovery is GET /.well-known/tailgate (apps.md §2).
type Discovery struct {
	Name        string `json:"name"`
	Prefix      string `json:"prefix"`
	SIPPort     int    `json:"sip_port"`
	IAXPort     int    `json:"iax_port"`
	APIPort     int    `json:"api_port"`
	Version     string `json:"version"`
	Fingerprint string `json:"fingerprint"`
	Pairing     []int  `json:"pairing"`
	PairingOpen bool   `json:"pairing_open"`
	Apps        []int  `json:"apps"`
	AppTLSPort  int    `json:"app_tls_port"`
	AppsOpen    bool   `json:"apps_open"`
	// WebPort / WebPath: Tailgate's own web UI, the Board (apps.md §2 at
	// ca66b76). 0 / "" from an older Tailgate: api_port and "/".
	WebPort int    `json:"web_port"`
	WebPath string `json:"web_path"`
}

// Snapshot is the live state (apps.md §7.1). There is no snapshot seq.
type Snapshot struct {
	AsOf     int64          `json:"as_of"`
	Link     *SnapLink      `json:"link,omitempty"`
	Node     *SnapNode      `json:"node"`
	Event    *SnapEvent     `json:"event"`
	Roles    []SnapRole     `json:"roles"`
	Presence []SnapPresence `json:"presence"`
	Calls    []SnapCall     `json:"calls"`
	Phones   []SnapPhone    `json:"phones"`
}

// SnapLink is this link as Tailgate sees it.
type SnapLink struct {
	Label           string   `json:"label"`
	Scopes          []string `json:"scopes"`
	Transport       string   `json:"transport"`
	HostAllowsPlain bool     `json:"host_allows_plain"`
	AppAllowsPlain  bool     `json:"app_allows_plain"`
}

type SnapNode struct {
	Name      string `json:"name"`
	Prefix    string `json:"prefix"`
	PbxUp     bool   `json:"pbx_up"`
	StartedAt int64  `json:"started_at"`
}

type SnapEvent struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Short  string `json:"short"`
	Active bool   `json:"active"`
	Day    int    `json:"day"`
	Days   int    `json:"days"`
}

type SnapRole struct {
	ID       int64       `json:"id"`
	Number   string      `json:"number"`
	Name     string      `json:"name"`
	Kind     string      `json:"kind"`
	Lane     string      `json:"lane"`
	Priority int         `json:"priority"`
	Holder   *SnapHolder `json:"holder"`
	Next     string      `json:"next"`
}

// SnapHolder is one of extension / person (Extension "") / outside
// (Label + State).
type SnapHolder struct {
	Kind      string `json:"kind"`
	Extension string `json:"extension,omitempty"`
	Operator  string `json:"operator,omitempty"`
	Callsign  string `json:"callsign,omitempty"`
	Licensed  bool   `json:"licensed,omitempty"`
	Label     string `json:"label,omitempty"`
	State     string `json:"state,omitempty"`
	Since     int64  `json:"since"`
}

type SnapPresence struct {
	Number   string `json:"number"`
	State    string `json:"state"`
	LastSeen int64  `json:"last_seen"`
	Since    int64  `json:"since"`
}

type SnapCall struct {
	ID        string      `json:"id"`
	Parties   []SnapParty `json:"parties"`
	StartedAt int64       `json:"started_at"`
}

type SnapParty struct {
	Number     string `json:"number"`
	Role       string `json:"role"`
	RoleNumber string `json:"role_number"`
	State      string `json:"state"`
}

type SnapPhone struct {
	Number           string `json:"number"`
	Name             string `json:"name"`
	OperatorCallsign string `json:"operator_callsign"`
	Enabled          bool   `json:"enabled"`
}

// Hello is the first frame of every stream; it carries the full snapshot.
type Hello struct {
	Node     string    `json:"node"`
	PingMs   int       `json:"ping_ms"`
	Snapshot *Snapshot `json:"snapshot"`
}

type Ping struct {
	AsOf int64 `json:"as_of"`
}

type nodeFrame struct {
	Node *SnapNode `json:"node"`
}

type eventFrame struct {
	Event *SnapEvent `json:"event"`
}

type rolesFrame struct {
	Roles []SnapRole `json:"roles"`
}

type presenceFrame struct {
	Presence []SnapPresence `json:"presence"`
}

type callsFrame struct {
	Calls []SnapCall `json:"calls"`
}

type phonesFrame struct {
	Phones []SnapPhone `json:"phones"`
}

type linkFrame struct {
	Link *SnapLink `json:"link"`
}

// CallFrom is dial progress (apps.md §8.2), sent only on the dialling
// link's stream.
type CallFrom struct {
	Ref    string `json:"ref"`
	State  string `json:"state"` // ringing_caller, caller_answered, bridged, no_answer, failed
	CallID string `json:"call_id,omitempty"`
	Error  string `json:"error,omitempty"` // busy, unreachable, pbx_down, internal
}

// Dial progress states.
const (
	CallRingingCaller  = "ringing_caller"
	CallCallerAnswered = "caller_answered"
	CallBridged        = "bridged"
	CallNoAnswer       = "no_answer"
	CallFailed         = "failed"
	CallLost           = "lost" // Nymeria-only: the stream reconnected mid-dial
)

// Failed-dial errors (apps.md §8.2).
const (
	CallErrBusy        = "busy"
	CallErrUnreachable = "unreachable"
	CallErrPBXDown     = "pbx_down"
	CallErrInternal    = "internal"
)

// DialRequest is POST /api/v1/app/dial (apps.md §8.1).
type DialRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
	By   DialBy `json:"by"`
	Ref  string `json:"ref"`
}

type DialBy struct {
	Name     string `json:"name"`
	Callsign string `json:"callsign"`
	Licensed bool   `json:"licensed"`
}

type DialResponse struct {
	Ref         string `json:"ref"`
	RingTimeout int    `json:"ring_timeout"`
}

// TransportRequest is POST /api/v1/app/transport (apps.md §9.2).
type TransportRequest struct {
	AllowPlain bool `json:"allow_plain"`
}

type TransportResponse struct {
	Transport       string `json:"transport"`
	HostAllowsPlain bool   `json:"host_allows_plain"`
	AppAllowsPlain  bool   `json:"app_allows_plain"`
}

// UnlinkRequest is POST /api/v1/app/unlink (apps.md §9.1).
type UnlinkRequest struct {
	Reason string `json:"reason"`
}

// ErrorBody is every error answer (apps.md §1, §4, §5.3).
type ErrorBody struct {
	Error      string `json:"error"`
	Field      string `json:"field,omitempty"`
	Todo       string `json:"todo,omitempty"`
	SeqIn      int64  `json:"seq_in,omitempty"`
	AppTLSPort int    `json:"app_tls_port,omitempty"`
	// TriesLeft: a wrong-code 400 (apps.md §3.3 at ca66b76); 0 = used up.
	TriesLeft *int `json:"tries_left,omitempty"`
	// AppAllowsPlain / HostAllowsPlain: a 426's switches (apps.md §4 at
	// ca66b76), as Tailgate has them.
	AppAllowsPlain  *bool `json:"app_allows_plain,omitempty"`
	HostAllowsPlain *bool `json:"host_allows_plain,omitempty"`
}
