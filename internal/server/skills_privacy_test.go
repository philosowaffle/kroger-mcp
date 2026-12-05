package server

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	skillfiles "github.com/philosowaffle/kroger-mcp/skills"
)

// This repository is public, so the skills it serves must be generic: nothing
// about a particular shopper. TestSkills_NoPersonalMarkers is the guard.

// genericMarkers are shapes that never belong in a public skill.
var genericMarkers = map[string]*regexp.Regexp{
	"email address":      regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`),
	"phone number":       regexp.MustCompile(`\(?\b\d{3}\)?[ .-]\d{3}[ .-]\d{4}\b`),
	"home or drive path": regexp.MustCompile(`(/home/|/Users/|[A-Za-z]:\\|\\\\[A-Za-z])`),
	"street address":     regexp.MustCompile(`\b\d{2,5} [A-Z][a-z]+ (St|Street|Ave|Avenue|Rd|Road|Blvd|Dr|Drive|Ln|Lane|Way|Pkwy)\b`),
	"link":               regexp.MustCompile(`https?://`),
}

// denylistEnv names extra markers to refuse: words that would identify the
// maintainer or their setup, kept in a CI secret so the markers themselves
// stay out of this public repository. One per line or comma-separated, matched
// case-insensitively. Unset, only the generic markers are checked.
const denylistEnv = "KROGER_MCP_SKILL_DENYLIST"

func denylist() []string {
	var out []string
	for _, f := range strings.FieldsFunc(os.Getenv(denylistEnv), func(r rune) bool { return r == '\n' || r == ',' }) {
		if f = strings.ToLower(strings.TrimSpace(f)); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// TestSkills_NoPersonalMarkers fails when a skill file contains an email,
// phone number, personal path, street address or link, or any marker from
// KROGER_MCP_SKILL_DENYLIST. A denylist hit reports only the file and line,
// never the marker, because CI logs on this repository are public.
func TestSkills_NoPersonalMarkers(t *testing.T) {
	deny := denylist()
	if len(deny) == 0 {
		t.Logf("%s unset: checking generic markers only", denylistEnv)
	}
	err := fs.WalkDir(skillfiles.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.Contains(path, "/") {
			return err
		}
		data, err := fs.ReadFile(skillfiles.FS, path)
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(bytes.NewReader(data))
		for n := 1; sc.Scan(); n++ {
			line := sc.Text()
			for what, re := range genericMarkers {
				if re.MatchString(line) {
					t.Errorf("%s:%d: looks like a %s; public skills must stay generic", path, n, what)
				}
			}
			lower := strings.ToLower(line)
			for _, m := range deny {
				if strings.Contains(lower, m) {
					t.Errorf("%s:%d: contains a denylisted marker (%s)", path, n, denylistEnv)
				}
			}
		}
		return sc.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestSkills_MarkerCheckCatches makes sure the check above would fire.
func TestSkills_MarkerCheckCatches(t *testing.T) {
	for _, bad := range []string{
		"mail shopper@example.com", "call 303-555-0100", "see /home/someone/notes.md",
		"deliver to 123 Main St", "open https://example.com",
	} {
		hit := false
		for _, re := range genericMarkers {
			hit = hit || re.MatchString(bad)
		}
		if !hit {
			t.Errorf("no marker matched %q", bad)
		}
	}
	for _, ok := range []string{`"2% milk, 1 gallon"`, "add_to_cart takes PICKUP or DELIVERY", "12 eggs and an 18-pack"} {
		for what, re := range genericMarkers {
			if re.MatchString(ok) {
				t.Errorf("%s matched generic text %q", what, ok)
			}
		}
	}
}
