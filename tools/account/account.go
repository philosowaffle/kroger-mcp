// Package account provides the Kroger account-linking tools: kroger_login and
// kroger_auth_status.
package account

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/philosowaffle/kroger-mcp/internal/elicit"
	"github.com/philosowaffle/kroger-mcp/internal/kroger"
)

// LoginResult is the output of kroger_login.
type LoginResult struct {
	// Status is "url" when URL is in this result for the shopper to open,
	// "opened" when the client showed the sign-in link itself and the shopper
	// chose to open it, or "declined" when the shopper kept the current link
	// or didn't open the sign-in page.
	Status       string `json:"status"`
	URL          string `json:"url,omitempty"`
	Instructions string `json:"instructions"`
	// Warning is set when URL is returned and an account is already linked:
	// completing this login replaces it.
	Warning string `json:"warning,omitempty"`
}

// StatusResult is the output of kroger_auth_status.
type StatusResult struct {
	Linked bool `json:"linked"`
	// ProfileID identifies the linked shopper; set only when Linked.
	ProfileID string `json:"profile_id,omitempty"`
	// PreferredLocationID is the store used when a tool call names none.
	PreferredLocationID string `json:"preferred_location_id,omitempty"`
	Message             string `json:"message"`
}

const (
	loginInstructions  = "Open this URL, sign in to Kroger and approve access. When the page says the account is linked, come back here; kroger_auth_status confirms it."
	openedInstructions = "The shopper chose to open the Kroger sign-in page. Once they've signed in and the page says the account is linked, kroger_auth_status confirms it."
	linkMessage        = "Sign in to Kroger (or King Soopers, Ralphs, etc.) and approve access so Claude can add items to your cart. The link expires in 15 minutes."
)

// AddTools registers the account tools. gate asks the shopper before
// kroger_login replaces a linked account, and presents the sign-in link
// through URL elicitation where the client supports it.
func AddTools(s *mcp.Server, c *kroger.Client, gate *elicit.Gate) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "kroger_login",
		Description: "Start linking the shopper's Kroger account, which add_to_cart needs. Gives the shopper a single-use sign-in link for their Kroger (or King Soopers, Ralphs, etc.) account, shown by the client when it supports it, otherwise returned as url to pass on. The link expires after 15 minutes. If an account is already linked, signing in replaces it: the shopper is asked first where the client supports it, and the result warns otherwise. Searching products and stores works without linking.",
		Annotations: &mcp.ToolAnnotations{Title: "Link Kroger account", DestructiveHint: new(false)},
	}, func(_ context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, LoginResult, error) {
		return login(req, c, gate)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "kroger_auth_status",
		Description: "Check whether a Kroger account is linked and which store is the default.",
		Annotations: &mcp.ToolAnnotations{Title: "Kroger account status", ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, StatusResult, error) {
		res := StatusResult{PreferredLocationID: c.ResolveLocationID("")}
		if !c.Linked() {
			res.Message = "No Kroger account is linked. Call kroger_login to link one."
			return nil, res, nil
		}
		p, err := c.GetProfile(ctx)
		if errors.Is(err, kroger.ErrNotLinked) {
			res.Message = "The Kroger link has expired. Call kroger_login to link again."
			return nil, res, nil
		}
		if err != nil {
			return nil, StatusResult{}, err
		}
		res.Linked = true
		res.ProfileID = p.ID
		res.Message = "A Kroger account is linked."
		return nil, res, nil
	})
}

// login runs kroger_login. Up to two questions can come before the link: a
// confirmation when an account is already linked, then the sign-in link
// itself. Both share one tool call, so each retry first checks whether it
// answers the link (which is only ever asked after the confirmation passed or
// wasn't needed), and otherwise works through the confirmation. A sign-in URL
// is minted only when it's about to be handed out.
func login(req *mcp.CallToolRequest, c *kroger.Client, gate *elicit.Gate) (*mcp.CallToolResult, LoginResult, error) {
	linked := c.Linked()
	profile := c.LinkedProfileID()

	msg := linkMessage
	if linked {
		msg += " This replaces the Kroger account linked now"
		if profile != "" {
			msg += " (profile " + profile + ")"
		}
		msg += "."
	}

	// Did this retry answer the link? The URL isn't needed to check.
	linkOutcome, _ := gate.Link(req, msg, "")
	switch linkOutcome {
	case elicit.Confirmed:
		return nil, LoginResult{Status: "opened", Instructions: openedInstructions}, nil
	case elicit.Declined:
		return nil, LoginResult{Status: "declined", Instructions: "The shopper didn't open the Kroger sign-in page. Call kroger_login again if they want to link an account."}, nil
	}

	if linked {
		question := "Replace the linked Kroger account"
		if profile != "" {
			question += " (profile " + profile + ")"
		}
		question += "? Cart adds will go to whichever account signs in next."
		outcome, res := gate.Confirm(req, question)
		if res != nil {
			return res, LoginResult{}, nil
		}
		if outcome == elicit.Declined {
			return nil, LoginResult{Status: "declined", Instructions: "The shopper kept the Kroger account linked now. Nothing changed."}, nil
		}
	}

	u, err := c.AuthorizeURL()
	if err != nil {
		return nil, LoginResult{}, err
	}
	if linkOutcome == elicit.Pending {
		_, res := gate.Link(req, msg, u)
		return res, LoginResult{}, nil
	}

	// The client can't show a link: hand out the URL, as before.
	res := LoginResult{Status: "url", URL: u, Instructions: loginInstructions}
	if linked {
		res.Warning = "A Kroger account is already linked. Signing in with this URL replaces it, and future cart adds go to whichever account signs in. Only continue if the shopper means to switch or re-link their own account."
		if profile != "" {
			res.Warning += " Currently linked profile: " + profile + "."
		}
	}
	return nil, res, nil
}
