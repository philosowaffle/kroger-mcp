// Package elicit lets a tool stop and ask the user something before it goes
// on: a yes/no confirmation (form elicitation) or a link to open (URL
// elicitation), using multi round-trip requests (SEP-2322).
//
// These servers are stateless and never call the client back, so the
// question travels in the tool result: the first call returns an
// input-required result holding the question and a signed RequestState; the
// client asks the user, then retries the same call with the answer and the
// state. The state is an HMAC over the tool name, its arguments and an expiry,
// so an answer can't be carried over to a different call, forged, or replayed
// after it expires.
//
// Clients that can't be asked (an older protocol, or no elicitation
// capability) get [Unsupported], and the tool keeps its usual behavior.
//
// A tool handler uses it like this:
//
//	outcome, res := gate.Confirm(req, "Delete the note Groceries.md?")
//	if res != nil {
//		return res, Out{}, nil // ask the user, or ask again
//	}
//	switch outcome {
//	case elicit.Declined:
//		return nil, Out{Status: "canceled"}, nil
//	case elicit.Confirmed, elicit.Unsupported:
//		// go ahead
//	}
package elicit

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Outcome is what a [Gate] call settled.
type Outcome int

const (
	// Unsupported means the client can't be asked; keep the tool's usual
	// behavior (for a link, put the URL in the result).
	Unsupported Outcome = iota
	// Pending means the returned result asks the user; return it unchanged.
	Pending
	// Confirmed means the user accepted.
	Confirmed
	// Declined means the user declined or dismissed the question.
	Declined
)

func (o Outcome) String() string {
	switch o {
	case Unsupported:
		return "unsupported"
	case Pending:
		return "pending"
	case Confirmed:
		return "confirmed"
	case Declined:
		return "declined"
	}
	return fmt.Sprintf("Outcome(%d)", int(o))
}

// protocolMRTR is the first protocol version with multi round-trip requests.
const protocolMRTR = "2026-07-28"

// requestID is the input request's ID in the result and in the retry.
const requestID = "elicit"

// MinKeyLen is the shortest signing key accepted, in bytes.
const MinKeyLen = 32

// DefaultTTL is how long the user has to answer before the question expires
// and is asked again.
const DefaultTTL = 10 * time.Minute

// Gate asks users questions on behalf of tools. Create one per server with
// [New] or [FromEnv] and share it between tools.
type Gate struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

// New returns a Gate that signs request state with key, which must be at
// least [MinKeyLen] bytes. A nil key makes a random one, which is fine for a
// single instance: a question pending across a restart is just asked again.
func New(key []byte) (*Gate, error) {
	if key == nil {
		key = make([]byte, MinKeyLen)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("elicit: random key: %w", err)
		}
	}
	if len(key) < MinKeyLen {
		return nil, fmt.Errorf("elicit: key must be at least %d bytes", MinKeyLen)
	}
	return &Gate{key: key, ttl: DefaultTTL, now: time.Now}, nil
}

// FromEnv returns a Gate keyed by <prefix>_ELICIT_KEY, or with a random key
// when it's unset. Set it when several instances serve the same clients, so
// any of them can check an answer (e.g. `openssl rand -base64 32`).
func FromEnv(prefix string) (*Gate, error) {
	v := os.Getenv(prefix + "_ELICIT_KEY")
	if v == "" {
		return New(nil)
	}
	g, err := New([]byte(v))
	if err != nil {
		return nil, fmt.Errorf("%s_ELICIT_KEY: %w", prefix, err)
	}
	return g, nil
}

// Confirm asks the user a yes/no question (form elicitation) before the tool
// acts. When it returns a non-nil result, the handler returns that result
// unchanged: it asks the user, or asks again after an invalid or expired
// answer. Otherwise the outcome is [Confirmed], [Declined] or [Unsupported].
func (g *Gate) Confirm(req *mcp.CallToolRequest, message string) (Outcome, *mcp.CallToolResult) {
	if !supports(req, false) {
		return Unsupported, nil
	}
	params := &mcp.ElicitParams{
		Mode:    "form",
		Message: message,
		RequestedSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"confirm": map[string]any{
					"type":        "boolean",
					"title":       "Confirm",
					"description": "Go ahead?",
					"default":     true,
				},
			},
		},
	}
	return g.ask(req, "confirm", params, func(r *mcp.ElicitResult) bool {
		// Accept means yes unless the form explicitly said no.
		v, ok := r.Content["confirm"].(bool)
		return !ok || v
	})
}

// Link asks the user to open url (URL elicitation), for example to sign in to
// an account, and reports whether they accepted. Accepting only means they
// went through the page: check the account itself afterwards. With
// [Unsupported], return the URL in the tool result as before.
func (g *Gate) Link(req *mcp.CallToolRequest, message, url string) (Outcome, *mcp.CallToolResult) {
	if !supports(req, true) {
		return Unsupported, nil
	}
	params := &mcp.ElicitParams{
		Mode:          "url",
		Message:       message,
		URL:           url,
		ElicitationID: nonce(),
	}
	return g.ask(req, "link", params, func(*mcp.ElicitResult) bool { return true })
}

// ask returns the input-required result on the first call, and checks the
// answer and its state on the retry.
func (g *Gate) ask(req *mcp.CallToolRequest, kind string, params *mcp.ElicitParams, accepted func(*mcp.ElicitResult) bool) (Outcome, *mcp.CallToolResult) {
	digest := argsDigest(req.Params.Arguments)
	if req.Params.RequestState != "" && g.verify(req.Params.RequestState, kind, req.Params.Name, digest) {
		if r, ok := req.Params.InputResponses[requestID].(*mcp.ElicitResult); ok {
			if r.Action == "accept" && accepted(r) {
				return Confirmed, nil
			}
			if r.Action == "accept" || r.Action == "decline" || r.Action == "cancel" {
				return Declined, nil
			}
		}
	}
	// First call, or the state or answer didn't check out: ask (again).
	return Pending, &mcp.CallToolResult{
		InputRequests: mcp.InputRequestMap{requestID: params},
		RequestState:  g.sign(kind, req.Params.Name, digest),
	}
}

// supports reports whether the client can answer an elicitation embedded in a
// tool result: it speaks a protocol with multi round-trip requests and
// declares the mode.
func supports(req *mcp.CallToolRequest, url bool) bool {
	if req == nil || req.Params == nil || req.ProtocolVersion() < protocolMRTR {
		return false
	}
	caps := req.ClientCapabilities()
	if caps == nil || caps.Elicitation == nil {
		return false
	}
	if url {
		return caps.Elicitation.URL != nil
	}
	// An empty elicitation capability means form support.
	return caps.Elicitation.Form != nil || caps.Elicitation.URL == nil
}

// state is what the signed RequestState binds the answer to.
type state struct {
	Kind    string `json:"k"`
	Tool    string `json:"t"`
	Args    string `json:"a"`
	Expires int64  `json:"e"`
	Nonce   string `json:"n"`
}

func (g *Gate) sign(kind, tool, args string) string {
	payload, _ := json.Marshal(state{Kind: kind, Tool: tool, Args: args, Expires: g.now().Add(g.ttl).Unix(), Nonce: nonce()})
	p := base64.RawURLEncoding.EncodeToString(payload)
	return p + "." + base64.RawURLEncoding.EncodeToString(g.mac(p))
}

func (g *Gate) verify(token, kind, tool, args string) bool {
	p, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, g.mac(p)) {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return false
	}
	var s state
	if err := json.Unmarshal(payload, &s); err != nil {
		return false
	}
	return s.Kind == kind && s.Tool == tool && s.Args == args && g.now().Unix() <= s.Expires
}

func (g *Gate) mac(payload string) []byte {
	h := hmac.New(sha256.New, g.key)
	h.Write([]byte("go-mcp-template/elicit/v1\x00"))
	h.Write([]byte(payload))
	return h.Sum(nil)
}

// argsDigest hashes the arguments in a canonical form (sorted keys, no
// whitespace), so the same call digests the same way on every round.
func argsDigest(raw json.RawMessage) string {
	canonical := []byte("null")
	if len(raw) > 0 {
		var v any
		if err := json.Unmarshal(raw, &v); err == nil {
			canonical, _ = json.Marshal(v)
		} else {
			canonical = raw
		}
	}
	sum := sha256.Sum256(canonical)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func nonce() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
