package elicit

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type in struct {
	Text string `json:"text"`
}

type out struct {
	Outcome string `json:"outcome"`
}

// serve registers a confirm and a link tool gated by g, and connects a client
// with opts.
func serve(t *testing.T, g *Gate, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	handler := func(link bool) func(context.Context, *mcp.CallToolRequest, in) (*mcp.CallToolResult, out, error) {
		return func(_ context.Context, req *mcp.CallToolRequest, a in) (*mcp.CallToolResult, out, error) {
			var o Outcome
			var res *mcp.CallToolResult
			if link {
				o, res = g.Link(req, "Sign in", "https://example.com/login")
			} else {
				o, res = g.Confirm(req, "Go ahead with "+a.Text+"?")
			}
			if res != nil {
				return res, out{}, nil
			}
			return nil, out{Outcome: o.String()}, nil
		}
	}
	mcp.AddTool(s, &mcp.Tool{Name: "confirm"}, handler(false))
	mcp.AddTool(s, &mcp.Tool{Name: "link"}, handler(true))

	clientT, serverT := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, opts).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func newGate(t *testing.T) *Gate {
	t.Helper()
	g, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// answering returns client options whose elicitation handler answers with
// result and records the questions it was asked.
func answering(result *mcp.ElicitResult, asked *[]*mcp.ElicitParams) *mcp.ClientOptions {
	return &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			*asked = append(*asked, req.Params)
			return result, nil
		},
	}
}

func outcome(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if res.IsError {
		t.Fatalf("%s: tool error %v", tool, res.Content[0].(*mcp.TextContent).Text)
	}
	m, _ := res.StructuredContent.(map[string]any)
	s, _ := m["outcome"].(string)
	return s
}

func TestConfirm_AcceptProceeds(t *testing.T) {
	for name, result := range map[string]*mcp.ElicitResult{
		"accept":          {Action: "accept", Content: map[string]any{"confirm": true}},
		"accept no field": {Action: "accept"},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []*mcp.ElicitParams
			cs := serve(t, newGate(t), answering(result, &asked))
			if got := outcome(t, cs, "confirm", map[string]any{"text": "x"}); got != "confirmed" {
				t.Errorf("outcome = %q, want confirmed", got)
			}
			if len(asked) != 1 || asked[0].Mode != "form" || !strings.Contains(asked[0].Message, "Go ahead with x?") {
				t.Errorf("asked = %+v, want one form question with the message", asked)
			}
		})
	}
}

func TestConfirm_DeclineStops(t *testing.T) {
	for name, result := range map[string]*mcp.ElicitResult{
		"decline":       {Action: "decline"},
		"cancel":        {Action: "cancel"},
		"accept but no": {Action: "accept", Content: map[string]any{"confirm": false}},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []*mcp.ElicitParams
			cs := serve(t, newGate(t), answering(result, &asked))
			if got := outcome(t, cs, "confirm", map[string]any{"text": "x"}); got != "declined" {
				t.Errorf("outcome = %q, want declined", got)
			}
		})
	}
}

func TestConfirm_NoElicitationFallsBack(t *testing.T) {
	cs := serve(t, newGate(t), nil)
	if got := outcome(t, cs, "confirm", map[string]any{"text": "x"}); got != "unsupported" {
		t.Errorf("outcome = %q, want unsupported", got)
	}
}

func TestLink_URLMode(t *testing.T) {
	var asked []*mcp.ElicitParams
	opts := answering(&mcp.ElicitResult{Action: "accept"}, &asked)
	opts.Capabilities = &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}}
	cs := serve(t, newGate(t), opts)
	if got := outcome(t, cs, "link", map[string]any{"text": "x"}); got != "confirmed" {
		t.Errorf("outcome = %q, want confirmed", got)
	}
	if len(asked) != 1 || asked[0].Mode != "url" || asked[0].URL != "https://example.com/login" || asked[0].ElicitationID == "" {
		t.Errorf("asked = %+v, want one url question", asked)
	}
}

func TestLink_FormOnlyClientFallsBack(t *testing.T) {
	var asked []*mcp.ElicitParams
	cs := serve(t, newGate(t), answering(&mcp.ElicitResult{Action: "accept"}, &asked))
	if got := outcome(t, cs, "link", map[string]any{"text": "x"}); got != "unsupported" {
		t.Errorf("outcome = %q, want unsupported", got)
	}
	if len(asked) != 0 {
		t.Errorf("asked %d questions, want none", len(asked))
	}
}

// manual connects a client that returns input-required results instead of
// answering them, so a test can retry with whatever it likes.
func manual(t *testing.T, g *Gate) *mcp.ClientSession {
	t.Helper()
	return serve(t, g, &mcp.ClientOptions{
		MultiRoundTrip: &mcp.MultiRoundTripOptions{Disabled: true},
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			t.Error("client was asked directly; the question must travel in the result")
			return &mcp.ElicitResult{Action: "cancel"}, nil
		},
	})
}

func first(t *testing.T, cs *mcp.ClientSession, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "confirm", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if !res.NeedsInput() || len(res.InputRequests) != 1 || res.RequestState == "" {
		t.Fatalf("first call = %+v, want an input-required result with state", res)
	}
	return res
}

func retry(t *testing.T, cs *mcp.ClientSession, args map[string]any, state string) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:           "confirm",
		Arguments:      args,
		InputResponses: mcp.InputResponseMap{requestID: &mcp.ElicitResult{Action: "accept"}},
		RequestState:   state,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestConfirm_StateIsTamperEvident(t *testing.T) {
	cs := manual(t, newGate(t))
	args := map[string]any{"text": "x"}
	state := first(t, cs, args).RequestState

	if res := retry(t, cs, args, state); res.NeedsInput() {
		t.Fatalf("retry with the issued state asked again: %+v", res)
	}
	for name, bad := range map[string]string{
		"forged":         "e30." + strings.Split(state, ".")[1],
		"other key":      first(t, manual(t, newGate(t)), args).RequestState,
		"garbage":        "not-a-state",
		"truncated sig":  state[:len(state)-4],
		"payload edited": strings.Replace(state, state[:4], "AAAA", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if res := retry(t, cs, args, bad); !res.NeedsInput() {
				t.Errorf("retry with %s state went ahead: %+v", name, res.StructuredContent)
			}
		})
	}
}

func TestConfirm_StateBoundToToolAndArguments(t *testing.T) {
	g := newGate(t)
	cs := manual(t, g)
	state := first(t, cs, map[string]any{"text": "x"}).RequestState

	if res := retry(t, cs, map[string]any{"text": "y"}, state); !res.NeedsInput() {
		t.Error("an answer for text=x confirmed text=y")
	}
	// Same arguments in another key order and spacing are the same call.
	if res := retry(t, cs, map[string]any{"text": "x"}, state); res.NeedsInput() {
		t.Error("an answer for text=x didn't confirm text=x")
	}
	// The state names the tool and the kind of question too.
	if g.verify(state, "link", "confirm", argsDigest([]byte(`{"text":"x"}`))) {
		t.Error("confirm state verified as a link")
	}
	if g.verify(state, "confirm", "other", argsDigest([]byte(`{"text":"x"}`))) {
		t.Error("state verified for another tool")
	}
	if argsDigest([]byte(`{"a":1,"b":2}`)) != argsDigest([]byte(`{ "b": 2, "a": 1 }`)) {
		t.Error("argument digest depends on key order or spacing")
	}
}

func TestConfirm_ExpiredStateAsksAgain(t *testing.T) {
	g := newGate(t)
	cs := manual(t, g)
	args := map[string]any{"text": "x"}
	state := first(t, cs, args).RequestState
	g.now = func() time.Time { return time.Now().Add(DefaultTTL + time.Minute) }
	if res := retry(t, cs, args, state); !res.NeedsInput() {
		t.Error("an expired answer went ahead")
	}
}

func TestConfirm_MissingAnswerAsksAgain(t *testing.T) {
	cs := manual(t, newGate(t))
	args := map[string]any{"text": "x"}
	state := first(t, cs, args).RequestState
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "confirm", Arguments: args, RequestState: state})
	if err != nil {
		t.Fatal(err)
	}
	if !res.NeedsInput() {
		t.Error("a retry without an answer went ahead")
	}
}

func TestNew_KeyLength(t *testing.T) {
	if _, err := New([]byte("short")); err == nil {
		t.Error("New accepted a short key")
	}
	if _, err := New([]byte(strings.Repeat("k", MinKeyLen))); err != nil {
		t.Errorf("New(%d bytes): %v", MinKeyLen, err)
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("TEST_ELICIT_KEY", "")
	if g, err := FromEnv("TEST"); err != nil || len(g.key) != MinKeyLen {
		t.Errorf("unset: gate = %v, err = %v; want a random key", g, err)
	}
	t.Setenv("TEST_ELICIT_KEY", "too-short")
	if _, err := FromEnv("TEST"); err == nil || !strings.Contains(err.Error(), "TEST_ELICIT_KEY") {
		t.Errorf("short key: err = %v, want one naming TEST_ELICIT_KEY", err)
	}
	key := strings.Repeat("s", 44)
	t.Setenv("TEST_ELICIT_KEY", key)
	a, err := FromEnv("TEST")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := FromEnv("TEST")
	// Two instances with the same key accept each other's state.
	state := a.sign("confirm", "tool", "args")
	if !b.verify(state, "confirm", "tool", "args") {
		t.Error("a second gate with the same key rejected the state")
	}
}
