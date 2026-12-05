package server

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/philosowaffle/kroger-mcp/internal/kroger"
	"github.com/philosowaffle/kroger-mcp/internal/kroger/krogertest"
)

type harness struct {
	fake   *krogertest.Server
	client *kroger.Client
	cs     *mcp.ClientSession
}

// newHarness connects an MCP client to New() over the SDK's in-memory
// transport, backed by a fake Kroger API.
func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

// newHarnessWith is newHarness with client options, e.g. an elicitation
// handler.
func newHarnessWith(t *testing.T, opts *mcp.ClientOptions) *harness {
	t.Helper()
	ctx := context.Background()
	fake := krogertest.New(t)
	kc, err := kroger.New(kroger.Config{
		ClientID:     krogertest.ClientID,
		ClientSecret: krogertest.ClientSecret,
		RedirectURI:  "http://localhost:8080/kroger/callback",
		DataDir:      t.TempDir(),
		BaseURL:      fake.URL,
	})
	if err != nil {
		t.Fatal(err)
	}

	clientT, serverT := mcp.NewInMemoryTransports()
	ss, err := New(kc).Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, opts)
	if err := skills.AddMethods(client); err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	return &harness{fake: fake, client: kc, cs: cs}
}

// call invokes a tool and decodes its structured output into out. It
// returns the tool's error text, or "" on success.
func (h *harness) call(t *testing.T, name string, args map[string]any, out any) string {
	t.Helper()
	res, err := h.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		return res.Content[0].(*mcp.TextContent).Text
	}
	if out != nil {
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s: decode output: %v", name, err)
		}
	}
	return ""
}

func (h *harness) mustCall(t *testing.T, name string, args map[string]any, out any) {
	t.Helper()
	if msg := h.call(t, name, args, out); msg != "" {
		t.Fatalf("%s returned tool error: %s", name, msg)
	}
}

// link completes the Kroger login the way the shopper would: kroger_login
// hands out a URL, and Kroger redirects back with its state.
func (h *harness) link(t *testing.T) {
	t.Helper()
	var login struct{ URL string }
	h.mustCall(t, "kroger_login", nil, &login)
	u, err := url.Parse(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.client.CompleteAuthorization(context.Background(), u.Query().Get("state"), "good-code"); err != nil {
		t.Fatal(err)
	}
}

func TestListTools(t *testing.T) {
	h := newHarness(t)
	res, err := h.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
	}
	sort.Strings(names)
	want := []string{"add_to_cart", "get_location", "get_product", "kroger_auth_status", "kroger_login", "list_chains", "list_departments", "search_locations", "search_products", "set_preferred_location"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("tools = %v, want %v", names, want)
	}
}

// TestListSkills pins the served skills and checks every file of each against
// its manifest, the way a client verifies what it reads. Add each new skill
// here. With no skills, the extension must not be advertised at all.
func TestListSkills(t *testing.T) {
	cs := newHarness(t).cs
	ctx := context.Background()
	want := []string{"kroger-cart-prep"}

	caps := cs.InitializeResult().Capabilities
	if _, ok := caps.Extensions[skills.ExtensionID]; ok != (len(want) > 0) {
		t.Fatalf("%s advertised = %v with %d skills", skills.ExtensionID, ok, len(want))
	}
	if len(want) == 0 {
		return
	}

	got := []string{}
	for entry, err := range skills.List(ctx, cs, nil, nil) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, entry.Frontmatter.Name())
		res, err := skills.Get(ctx, cs, &skills.GetSkillParams{URI: entry.URI})
		if err != nil {
			t.Fatalf("skills/get %s: %v", entry.URI, err)
		}
		manifest, _ := res.Skill.Resources.List()
		for _, r := range manifest {
			read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: r.URI})
			if err != nil {
				t.Fatalf("resources/read %s: %v", r.URI, err)
			}
			data := []byte(read.Contents[0].Text)
			if read.Contents[0].Blob != nil {
				data = read.Contents[0].Blob
			}
			verify := skills.VerifyResource(res.Skill, r.URI, data)
			if r.URI == entry.URI {
				verify = skills.VerifySkillMD(res.Skill, data)
			}
			if verify != nil {
				t.Errorf("%s: %v", r.URI, verify)
			}
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("skills = %v, want %v", got, want)
	}
	if _, err := skills.Get(ctx, cs, &skills.GetSkillParams{URI: "skill://missing/SKILL.md"}); err == nil {
		t.Error("skills/get of an unknown skill succeeded")
	}
}

func TestServerInstructions(t *testing.T) {
	h := newHarness(t)
	if got := h.cs.InitializeResult().Instructions; !strings.Contains(got, "add_to_cart") {
		t.Errorf("instructions missing workflow guidance: %q", got)
	}
}

// TestServerInfoVersion covers #29: serverInfo.version is the build-time
// Version, "dev" in an untagged build.
func TestServerInfoVersion(t *testing.T) {
	h := newHarness(t)
	info := h.cs.InitializeResult().ServerInfo
	if info.Name != Name || info.Version != Version {
		t.Errorf("serverInfo = %s %s, want %s %s", info.Name, info.Version, Name, Version)
	}
	if Version != "dev" {
		t.Errorf("Version = %q without ldflags, want dev", Version)
	}
}

func TestSearchLocationsAndSetPreferred(t *testing.T) {
	h := newHarness(t)

	var found struct{ Locations []kroger.Location }
	h.mustCall(t, "search_locations", map[string]any{"zip_code": "80218"}, &found)
	if len(found.Locations) != 1 || found.Locations[0].LocationID != krogertest.LocationID {
		t.Fatalf("locations = %+v", found.Locations)
	}

	if msg := h.call(t, "set_preferred_location", map[string]any{"location_id": "bogus"}, nil); !strings.Contains(msg, "404") {
		t.Errorf("unknown store: error = %q, want 404", msg)
	}
	if got := h.client.PreferredLocationID(); got != "" {
		t.Errorf("unknown store was saved: %q", got)
	}

	var set struct{ Location kroger.Location }
	h.mustCall(t, "set_preferred_location", map[string]any{"location_id": krogertest.LocationID}, &set)
	if set.Location.Name != "King Soopers - Speer" {
		t.Errorf("location = %+v", set.Location)
	}
	if got := h.client.PreferredLocationID(); got != krogertest.LocationID {
		t.Errorf("preferred = %q", got)
	}
}

func TestSearchLocationsRequiresZip(t *testing.T) {
	h := newHarness(t)
	if msg := h.call(t, "search_locations", map[string]any{}, nil); msg == "" {
		t.Error("want tool error without zip_code")
	}
}

func TestSearchProductsUsesPreferredStore(t *testing.T) {
	h := newHarness(t)

	var unscoped struct {
		LocationID string `json:"location_id"`
		Products   []kroger.Product
	}
	h.mustCall(t, "search_products", map[string]any{"term": "milk"}, &unscoped)
	if unscoped.LocationID != "" || unscoped.Products[0].RegularPrice != 0 {
		t.Errorf("unscoped search = %+v", unscoped)
	}

	if err := h.client.SetPreferredLocationID(krogertest.LocationID); err != nil {
		t.Fatal(err)
	}
	var scoped struct {
		LocationID string `json:"location_id"`
		Products   []kroger.Product
	}
	h.mustCall(t, "search_products", map[string]any{"term": "milk"}, &scoped)
	if scoped.LocationID != krogertest.LocationID {
		t.Errorf("location_id = %q", scoped.LocationID)
	}
	if p := scoped.Products[0]; p.UPC != krogertest.ProductID || p.RegularPrice != 4.29 || p.StockLevel != "HIGH" {
		t.Errorf("product = %+v", p)
	}

	var empty struct{ Products []kroger.Product }
	h.mustCall(t, "search_products", map[string]any{"term": "nothing"}, &empty)
	if len(empty.Products) != 0 {
		t.Errorf("products = %+v", empty.Products)
	}
}

func TestGetProduct(t *testing.T) {
	h := newHarness(t)
	var got struct{ Product kroger.Product }
	h.mustCall(t, "get_product", map[string]any{"product_id": krogertest.ProductID, "location_id": krogertest.LocationID}, &got)
	if got.Product.PromoPrice != 3.49 {
		t.Errorf("product = %+v", got.Product)
	}
}

func TestAccountAndCartFlow(t *testing.T) {
	h := newHarness(t)

	var status struct {
		Linked    bool
		ProfileID string `json:"profile_id"`
		Message   string
	}
	h.mustCall(t, "kroger_auth_status", nil, &status)
	if status.Linked || !strings.Contains(status.Message, "kroger_login") {
		t.Errorf("status before link = %+v", status)
	}

	items := map[string]any{"items": []any{map[string]any{"upc": krogertest.ProductID}}}
	if msg := h.call(t, "add_to_cart", items, nil); !strings.Contains(msg, "kroger_login") {
		t.Errorf("add_to_cart before link: error = %q, want pointer to kroger_login", msg)
	}

	h.link(t)

	h.mustCall(t, "kroger_auth_status", nil, &status)
	if !status.Linked || status.ProfileID != krogertest.ProfileID {
		t.Errorf("status after link = %+v", status)
	}

	var added struct{ Added []kroger.CartItem }
	h.mustCall(t, "add_to_cart", items, &added)
	want := kroger.CartItem{UPC: krogertest.ProductID, Quantity: 1, Modality: kroger.ModalityPickup}
	if len(added.Added) != 1 || added.Added[0] != want {
		t.Errorf("added = %+v, want [%+v]", added.Added, want)
	}
	if adds := h.fake.CartAdds(); len(adds) != 1 || adds[0].Items[0].Quantity != 1 {
		t.Errorf("cart API calls = %+v", adds)
	}

	bad := map[string]any{"items": []any{map[string]any{"upc": "1", "modality": "SHIP"}}}
	if msg := h.call(t, "add_to_cart", bad, nil); !strings.Contains(msg, "modality") {
		t.Errorf("bad modality: error = %q", msg)
	}
}

// TestKrogerLogin_WarnsWhenReplacingLink covers #25: a second kroger_login
// says it would replace the linked account.
func TestKrogerLogin_WarnsWhenReplacingLink(t *testing.T) {
	h := newHarness(t)
	var login struct{ Warning string }
	h.mustCall(t, "kroger_login", nil, &login)
	if login.Warning != "" {
		t.Errorf("warning before any link = %q", login.Warning)
	}

	h.link(t)
	h.mustCall(t, "kroger_login", nil, &login)
	if !strings.Contains(login.Warning, "replaces") || !strings.Contains(login.Warning, krogertest.ProfileID) {
		t.Errorf("warning = %q, want replace notice naming %s", login.Warning, krogertest.ProfileID)
	}
}

// elicitor answers a test client's elicitations: answers[mode] is the action
// for that mode ("" leaves the mode unsupported). It records every question
// and links an account when the shopper "opens" a sign-in URL.
type elicitor struct {
	t       *testing.T
	h       *harness
	answers map[string]string
	asked   []*mcp.ElicitParams
}

func (e *elicitor) options() *mcp.ClientOptions {
	caps := &mcp.ElicitationCapabilities{}
	if e.answers["form"] != "" {
		caps.Form = &mcp.FormElicitationCapabilities{}
	}
	if e.answers["url"] != "" {
		caps.URL = &mcp.URLElicitationCapabilities{}
	}
	return &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Elicitation: caps},
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			p := req.Params
			e.asked = append(e.asked, p)
			action := e.answers[p.Mode]
			if p.Mode == "url" && action == "accept" {
				u, err := url.Parse(p.URL)
				if err != nil {
					return nil, err
				}
				if err := e.h.client.CompleteAuthorization(context.Background(), u.Query().Get("state"), "good-code"); err != nil {
					return nil, err
				}
			}
			if p.Mode == "form" && action == "accept" {
				return &mcp.ElicitResult{Action: action, Content: map[string]any{"confirm": true}}, nil
			}
			return &mcp.ElicitResult{Action: action}, nil
		},
	}
}

func (e *elicitor) modes() []string {
	var m []string
	for _, p := range e.asked {
		m = append(m, p.Mode)
	}
	return m
}

// TestKrogerLogin_Elicitation covers #68: re-linking asks first, the sign-in
// link goes through URL elicitation, and clients that can't be asked get the
// URL and warning as before.
func TestKrogerLogin_Elicitation(t *testing.T) {
	tests := []struct {
		name        string
		linkedFirst bool
		answers     map[string]string
		wantStatus  string
		wantModes   []string
		wantURL     bool
		wantWarning bool
		// wantLinked is whether an account is linked afterwards.
		wantLinked bool
	}{
		{"first link via URL elicitation", false, map[string]string{"form": "accept", "url": "accept"}, "opened", []string{"url"}, false, false, true},
		{"first link, link declined", false, map[string]string{"form": "accept", "url": "decline"}, "declined", []string{"url"}, false, false, false},
		{"re-link confirmed, then link opened", true, map[string]string{"form": "accept", "url": "accept"}, "opened", []string{"form", "url"}, false, false, true},
		{"re-link declined keeps the current link", true, map[string]string{"form": "decline", "url": "accept"}, "declined", []string{"form"}, false, false, true},
		{"re-link canceled keeps the current link", true, map[string]string{"form": "cancel", "url": "accept"}, "declined", []string{"form"}, false, false, true},
		{"re-link, link declined", true, map[string]string{"form": "accept", "url": "decline"}, "declined", []string{"form", "url"}, false, false, true},
		{"form only: confirm, then URL in result", true, map[string]string{"form": "accept"}, "url", []string{"form"}, true, true, true},
		{"URL only: replace notice in the link", true, map[string]string{"url": "accept"}, "opened", []string{"url"}, false, false, true},
		{"no elicitation: URL and warning as before", true, nil, "url", nil, true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := &elicitor{t: t, answers: tt.answers}
			var opts *mcp.ClientOptions
			if tt.answers != nil {
				opts = e.options()
			}
			h := newHarnessWith(t, opts)
			e.h = h
			if tt.linkedFirst {
				// Link directly, without the tool, so no question is asked.
				u, err := h.client.AuthorizeURL()
				if err != nil {
					t.Fatal(err)
				}
				pu, _ := url.Parse(u)
				if err := h.client.CompleteAuthorization(context.Background(), pu.Query().Get("state"), "good-code"); err != nil {
					t.Fatal(err)
				}
			}

			var out struct {
				Status       string
				URL          string
				Instructions string
				Warning      string
			}
			h.mustCall(t, "kroger_login", nil, &out)

			if out.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", out.Status, tt.wantStatus)
			}
			if got := strings.Join(e.modes(), ","); got != strings.Join(tt.wantModes, ",") {
				t.Errorf("asked = %v, want %v", e.modes(), tt.wantModes)
			}
			if (out.URL != "") != tt.wantURL {
				t.Errorf("url = %q, want present %v", out.URL, tt.wantURL)
			}
			if (out.Warning != "") != tt.wantWarning {
				t.Errorf("warning = %q, want present %v", out.Warning, tt.wantWarning)
			}
			if out.Instructions == "" {
				t.Error("no instructions")
			}
			if h.client.Linked() != tt.wantLinked {
				t.Errorf("linked = %v, want %v", h.client.Linked(), tt.wantLinked)
			}
			for _, p := range e.asked {
				if tt.linkedFirst && !strings.Contains(p.Message, krogertest.ProfileID) {
					t.Errorf("%s question %q doesn't name the linked profile %s", p.Mode, p.Message, krogertest.ProfileID)
				}
				if p.Mode == "url" && !strings.Contains(p.URL, "/connect/oauth2/authorize?") {
					t.Errorf("link URL = %q, want the Kroger authorize URL", p.URL)
				}
			}
		})
	}
}

func TestExpiredLinkReportedByStatus(t *testing.T) {
	h := newHarness(t)
	h.link(t)
	h.fake.RejectRefresh = true
	h.fake.ExpiresIn = 0
	// Force a refresh by linking again with a token that is already expired.
	h.link(t)

	var status struct {
		Linked  bool
		Message string
	}
	h.mustCall(t, "kroger_auth_status", nil, &status)
	if status.Linked || !strings.Contains(status.Message, "expired") {
		t.Errorf("status = %+v", status)
	}
}

func TestProductDetailLevels(t *testing.T) {
	h := newHarness(t)

	var lite struct {
		Detail   string
		Products []map[string]any
	}
	h.mustCall(t, "search_products", map[string]any{"term": "milk", "location_id": krogertest.LocationID}, &lite)
	if lite.Detail != "lite" || lite.Products[0]["upc"] != krogertest.ProductID {
		t.Fatalf("lite search = %+v", lite)
	}
	if _, ok := lite.Products[0]["images"]; ok {
		t.Error("lite result includes images")
	}

	var full struct {
		Detail   string
		Products []map[string]any
	}
	h.mustCall(t, "search_products", map[string]any{"term": "milk", "detail": "full"}, &full)
	if full.Detail != "full" || full.Products[0]["images"] == nil || full.Products[0]["productId"] != krogertest.ProductID {
		t.Fatalf("full search = %+v", full)
	}

	// Full details for something just searched come from the cache.
	var got struct {
		Detail  string
		Product map[string]any
	}
	h.mustCall(t, "get_product", map[string]any{"product_id": krogertest.ProductID, "location_id": krogertest.LocationID, "detail": "full"}, &got)
	if got.Detail != "full" || got.Product["temperature"] == nil {
		t.Errorf("get_product full = %+v", got)
	}
	if n := len(h.fake.Queries("/products/" + krogertest.ProductID)); n != 0 {
		t.Errorf("get_product hit the API %d times; want cache hit", n)
	}

	if msg := h.call(t, "search_products", map[string]any{"term": "milk", "detail": "everything"}, nil); !strings.Contains(msg, "detail") {
		t.Errorf("bad detail: error = %q", msg)
	}
}

func TestSearchProductsFilters(t *testing.T) {
	h := newHarness(t)
	var res struct{ Products []kroger.Product }
	h.mustCall(t, "search_products", map[string]any{"product_ids": []string{krogertest.ProductID}, "fulfillment": "curbside"}, &res)
	if len(res.Products) != 1 {
		t.Fatalf("products = %+v", res.Products)
	}
	qs := h.fake.Queries("/products")
	q := qs[len(qs)-1]
	if q.Get("filter.productId") != krogertest.ProductID || q.Get("filter.fulfillment") != "csp" {
		t.Errorf("query = %v", q)
	}
	if msg := h.call(t, "search_products", map[string]any{}, nil); !strings.Contains(msg, "one of term") {
		t.Errorf("empty search: error = %q", msg)
	}
}

func TestSearchProducts_BrandAlone(t *testing.T) {
	h := newHarness(t)
	var res struct{ Products []kroger.Product }
	h.mustCall(t, "search_products", map[string]any{"brand": "Kroger"}, &res)
	if len(res.Products) != 1 {
		t.Fatalf("products = %+v", res.Products)
	}
	qs := h.fake.Queries("/products")
	if q := qs[len(qs)-1]; q.Get("filter.term") != "Kroger" || q.Get("filter.brand") != "Kroger" {
		t.Errorf("query = %v", q)
	}
}

func TestLocationTools(t *testing.T) {
	h := newHarness(t)

	var near struct{ Locations []kroger.Location }
	h.mustCall(t, "search_locations", map[string]any{"latitude": 39.73, "longitude": -104.97, "department_ids": []string{krogertest.DepartmentID}}, &near)
	if len(near.Locations) != 1 {
		t.Fatalf("locations = %+v", near.Locations)
	}
	qs := h.fake.Queries("/locations")
	if q := qs[len(qs)-1]; q.Get("filter.latLong.near") != "39.73,-104.97" || q.Get("filter.department") != krogertest.DepartmentID {
		t.Errorf("query = %v", q)
	}

	var lite struct {
		Detail   string
		Location map[string]any
	}
	h.mustCall(t, "get_location", map[string]any{"location_id": krogertest.LocationID}, &lite)
	if lite.Detail != "lite" || lite.Location["name"] != "King Soopers - Speer" || lite.Location["hours"] != nil {
		t.Errorf("lite location = %+v", lite)
	}
	var full struct {
		Detail   string
		Location map[string]any
	}
	h.mustCall(t, "get_location", map[string]any{"location_id": krogertest.LocationID, "detail": "full"}, &full)
	if full.Detail != "full" || full.Location["hours"] == nil || full.Location["departments"] == nil {
		t.Errorf("full location = %+v", full)
	}

	var chains struct{ Chains []kroger.Chain }
	h.mustCall(t, "list_chains", nil, &chains)
	if len(chains.Chains) != 2 {
		t.Errorf("chains = %+v", chains.Chains)
	}
	h.mustCall(t, "list_chains", map[string]any{"name": krogertest.Chain}, &chains)
	if len(chains.Chains) != 1 || chains.Chains[0].Name != krogertest.Chain {
		t.Errorf("one chain = %+v", chains.Chains)
	}

	var deps struct{ Departments []kroger.Department }
	h.mustCall(t, "list_departments", nil, &deps)
	if len(deps.Departments) != 2 {
		t.Errorf("departments = %+v", deps.Departments)
	}
	h.mustCall(t, "list_departments", map[string]any{"department_id": krogertest.DepartmentID}, &deps)
	if len(deps.Departments) != 1 || deps.Departments[0].Name != "Pharmacy" {
		t.Errorf("one department = %+v", deps.Departments)
	}
	if msg := h.call(t, "list_departments", map[string]any{"department_id": "99"}, nil); !strings.Contains(msg, "404") {
		t.Errorf("unknown department: error = %q", msg)
	}
}

func TestSearchProducts_QuotaExhaustedMessage(t *testing.T) {
	h := newHarness(t)
	h.fake.FailNext("/products", 1, 429, "")
	msg := h.call(t, "search_products", map[string]any{"term": "milk"}, nil)
	for _, want := range []string{"quota", "try again later", "right away"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error = %q, want mention of %q", msg, want)
		}
	}
}

// TestCartPrepSkill_StatesLimits checks kroger-cart-prep tells Claude the cart
// is add-only and that the job ends with a filled cart, never an order.
func TestCartPrepSkill_StatesLimits(t *testing.T) {
	cs := newHarness(t).cs
	read, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "skill://kroger-cart-prep/SKILL.md"})
	if err != nil {
		t.Fatal(err)
	}
	text := read.Contents[0].Text
	for _, want := range []string{
		"can't read the cart", "check out", "Never say an order was placed",
		"kroger_auth_status", "kroger_login", "set_preferred_location",
		"substitution", "add_to_cart", "from another tool",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("kroger-cart-prep skill doesn't mention %q", want)
		}
	}
}
