package skillsfs

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const greetingMD = "---\nname: greeting\ndescription: Greet the user.\nmetadata:\n  owner: bailey\nupdated: 2026-11-30\n---\n# Greeting\n"

// connect registers fsys on a fresh server and returns a client session with
// the Skills methods added.
func connect(t *testing.T, fsys fstest.MapFS) *mcp.ClientSession {
	t.Helper()
	c, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	caps := &mcp.ServerCapabilities{}
	c.Advertise(caps)
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{Capabilities: caps})
	if err := c.Register(s); err != nil {
		t.Fatalf("Register: %v", err)
	}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil)
	if err := skills.AddMethods(client); err != nil {
		t.Fatal(err)
	}
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestLoad_RejectsInvalidSkills(t *testing.T) {
	tests := []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{"no SKILL.md", fstest.MapFS{"greeting/notes.md": {Data: []byte("x")}}, "has no SKILL.md"},
		{"no frontmatter", fstest.MapFS{"greeting/SKILL.md": {Data: []byte("# Greeting\n")}}, "must begin with YAML frontmatter"},
		{"unclosed frontmatter", fstest.MapFS{"greeting/SKILL.md": {Data: []byte("---\nname: greeting\n")}}, "no closing"},
		{"name doesn't match directory", fstest.MapFS{"greeting/SKILL.md": {Data: []byte("---\nname: hello\ndescription: Hi.\n---\n")}}, `must match its directory "greeting"`},
		{"missing name", fstest.MapFS{"greeting/SKILL.md": {Data: []byte("---\ndescription: Hi.\n---\n")}}, "must match its directory"},
		{"missing description", fstest.MapFS{"greeting/SKILL.md": {Data: []byte("---\nname: greeting\n---\n")}}, "needs a description"},
		{"non-string keys", fstest.MapFS{"greeting/SKILL.md": {Data: []byte("---\nname: greeting\ndescription: Hi.\nx:\n  1: a\n---\n")}}, "JSON-compatible"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.fsys)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestRegister_RejectsInvalidName(t *testing.T) {
	c, err := Load(fstest.MapFS{"Greeting/SKILL.md": {Data: []byte("---\nname: Greeting\ndescription: Hi.\n---\n")}})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	if err := c.Register(s); err == nil || !strings.Contains(err.Error(), "lowercase") {
		t.Fatalf("Register error = %v, want an invalid-name error", err)
	}
}

func TestLoad_SkipsTopLevelFilesAndHidden(t *testing.T) {
	c, err := Load(fstest.MapFS{
		"skills.go":                {Data: []byte("package skills")},
		".hidden/SKILL.md":         {Data: []byte("not a skill")},
		"greeting/SKILL.md":        {Data: []byte(greetingMD)},
		"greeting/.DS_Store":       {Data: []byte{0}},
		"greeting/_draft/notes.md": {Data: []byte("draft")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Len() != 1 {
		t.Fatalf("Len = %d, want 1", c.Len())
	}
	res, _ := c.Skills()[0].Resources.List()
	if len(res) != 1 || res[0].URI != "skill://greeting/SKILL.md" {
		t.Errorf("manifest = %+v, want only SKILL.md", res)
	}
}

func TestEmptyCatalog_AdvertisesAndRegistersNothing(t *testing.T) {
	c, err := Load(fstest.MapFS{"skills.go": {Data: []byte("package skills")}})
	if err != nil {
		t.Fatal(err)
	}
	caps := &mcp.ServerCapabilities{}
	c.Advertise(caps)
	if len(caps.Extensions) != 0 {
		t.Errorf("extensions = %v, want none", caps.Extensions)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{Capabilities: caps})
	if err := c.Register(s); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	if r := cs.InitializeResult().Capabilities.Resources; r != nil {
		t.Errorf("resources capability = %+v, want none", r)
	}
}

func TestServe_VerifiesEveryFile(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 0xff}
	cs := connect(t, fstest.MapFS{
		"greeting/SKILL.md":            {Data: []byte(greetingMD)},
		"greeting/reference/a b.md":    {Data: []byte("# Spaced name\n")},
		"greeting/assets/logo.png":     {Data: png},
		"greeting/scripts/run":         {Data: []byte("#!/bin/sh\necho hi\n")},
		"farewell/SKILL.md":            {Data: []byte("---\nname: farewell\ndescription: Say goodbye.\n---\nBye.\n")},
		"farewell/templates/card.json": {Data: []byte(`{"text":"bye"}`)},
	})
	ctx := context.Background()

	if _, ok := cs.InitializeResult().Capabilities.Extensions[skills.ExtensionID]; !ok {
		t.Fatalf("capabilities don't declare %s", skills.ExtensionID)
	}
	if cs.InitializeResult().Capabilities.Resources == nil {
		t.Fatal("skills declared without the resources capability")
	}

	var names []string
	wantMIME := map[string]string{
		"skill://greeting/SKILL.md":            "text/markdown",
		"skill://greeting/assets/logo.png":     "image/png",
		"skill://greeting/scripts/run":         "text/plain",
		"skill://farewell/templates/card.json": "application/json",
	}
	for entry, err := range skills.List(ctx, cs, nil, nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, entry.Frontmatter.Name())
		got, err := skills.Get(ctx, cs, &skills.GetSkillParams{URI: entry.URI})
		if err != nil {
			t.Fatalf("skills/get %s: %v", entry.URI, err)
		}
		manifest, ok := got.Skill.Resources.List()
		if !ok || manifest[0].URI != entry.URI {
			t.Fatalf("%s: manifest must be static and start with SKILL.md: %+v", entry.URI, manifest)
		}
		for _, r := range manifest {
			read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: r.URI})
			if err != nil {
				t.Fatalf("resources/read %s: %v", r.URI, err)
			}
			content := read.Contents[0]
			data := []byte(content.Text)
			if content.Blob != nil {
				data = content.Blob
			}
			if err := skills.VerifyResource(got.Skill, r.URI, data); err != nil {
				t.Errorf("VerifyResource %s: %v", r.URI, err)
			}
			if r.URI == entry.URI {
				if err := skills.VerifySkillMD(got.Skill, data); err != nil {
					t.Errorf("VerifySkillMD %s: %v", r.URI, err)
				}
			}
			if want, ok := wantMIME[r.URI]; ok && content.MIMEType != want {
				t.Errorf("%s MIME = %q, want %q", r.URI, content.MIMEType, want)
			}
			if r.URI == "skill://greeting/assets/logo.png" && (content.Blob == nil || !bytes.Equal(content.Blob, png)) {
				t.Errorf("logo.png should be served as its exact bytes in a blob")
			}
		}
	}
	if strings.Join(names, ",") != "farewell,greeting" {
		t.Errorf("skills = %v, want farewell,greeting", names)
	}
}

func TestServe_UnknownURIs(t *testing.T) {
	cs := connect(t, fstest.MapFS{"greeting/SKILL.md": {Data: []byte(greetingMD)}})
	ctx := context.Background()
	if _, err := skills.Get(ctx, cs, &skills.GetSkillParams{URI: "skill://missing/SKILL.md"}); err == nil {
		t.Error("skills/get of an unknown skill succeeded")
	}
	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://greeting/missing.md"}); err == nil {
		t.Error("resources/read of an unknown file succeeded")
	}
}

func TestParseFrontmatter_KeepsTimestampsAsStrings(t *testing.T) {
	fm, err := ParseFrontmatter([]byte(greetingMD))
	if err != nil {
		t.Fatal(err)
	}
	if fm["updated"] != "2026-11-30" {
		t.Errorf("updated = %#v, want the string as written", fm["updated"])
	}
	if fm.Name() != "greeting" || fm.Description() != "Greet the user." {
		t.Errorf("frontmatter = %v", fm)
	}
}
