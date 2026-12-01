// Package skillsfs serves a folder of skills over MCP with the Skills extension
// (io.modelcontextprotocol/skills).
//
// A skill is a directory holding SKILL.md (YAML frontmatter with name and
// description, then the instructions) and any supporting files. Load reads
// every top-level directory of an fs.FS, usually the repo's embedded skills/
// folder, as one skill. Register serves each file as a skill://<name>/<path>
// resource and the catalog through the go-sdk extensions/skills package, which
// answers skills/list and skills/get.
//
// Content is fixed at build time, so each skill publishes a static manifest:
// the SHA-256 digest and size of every file, which clients use to verify what
// they read.
package skillsfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.yaml.in/yaml/v3"
)

// SkillFile is the file every skill directory must have.
const SkillFile = "SKILL.md"

// Catalog is a loaded set of skills, ready to register on a server.
type Catalog struct {
	entries []*skills.Skill
	files   []*file
}

type file struct {
	resource *mcp.Resource
	data     []byte
	text     bool
}

// Load reads every top-level directory of fsys as a skill. Top-level files
// (such as the Go file that embeds the folder) are ignored. A directory
// without SKILL.md, frontmatter without name or description, or a name that
// doesn't match its directory is an error. Hidden files and directories are
// skipped, as go:embed skips them.
func Load(fsys fs.FS) (*Catalog, error) {
	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("skills: %w", err)
	}
	c := &Catalog{}
	for _, d := range dirs {
		if !d.IsDir() || hidden(d.Name()) {
			continue
		}
		if err := c.load(fsys, d.Name()); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (c *Catalog) load(fsys fs.FS, dir string) error {
	md, err := fs.ReadFile(fsys, path.Join(dir, SkillFile))
	if err != nil {
		return fmt.Errorf("skills: %s has no %s: %w", dir, SkillFile, err)
	}
	fm, err := ParseFrontmatter(md)
	if err != nil {
		return fmt.Errorf("skills: %s/%s: %w", dir, SkillFile, err)
	}
	if name := fm.Name(); name != dir {
		return fmt.Errorf("skills: %s/%s: frontmatter name %q must match its directory %q", dir, SkillFile, name, dir)
	}
	if fm.Description() == "" {
		return fmt.Errorf("skills: %s/%s: frontmatter needs a description", dir, SkillFile)
	}

	root := uri(dir, SkillFile)
	manifest := []*skills.Resource{}
	err = fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir && hidden(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, dir+"/")
		f := newFile(dir, rel, data, fm.Description())
		c.files = append(c.files, f)
		manifest = append(manifest, &skills.Resource{
			URI:    f.resource.URI,
			Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data)),
			Size:   int64(len(data)),
		})
		return nil
	})
	if err != nil {
		return fmt.Errorf("skills: %s: %w", dir, err)
	}
	// SKILL.md first, then the supporting files in path order.
	slices.SortFunc(manifest, func(a, b *skills.Resource) int {
		switch {
		case a.URI == root:
			return -1
		case b.URI == root:
			return 1
		}
		return strings.Compare(a.URI, b.URI)
	})
	c.entries = append(c.entries, &skills.Skill{
		URI:         root,
		Frontmatter: fm,
		Resources:   skills.StaticResources(manifest...),
	})
	return nil
}

func newFile(name, rel string, data []byte, description string) *file {
	mt := mimeType(rel, data)
	r := &mcp.Resource{URI: uri(name, rel), Name: name + "/" + rel, MIMEType: mt, Size: int64(len(data))}
	if rel == SkillFile {
		r.Name, r.Description = name, description
	}
	return &file{resource: r, data: data, text: isText(mt, data)}
}

// uri builds skill://<name>/<rel>, escaping each path segment as needed.
func uri(name, rel string) string {
	return (&url.URL{Scheme: "skill", Host: name, Path: "/" + rel}).String()
}

func hidden(name string) bool { return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") }

func mimeType(name string, data []byte) string {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".md", ".markdown":
		return "text/markdown"
	case "":
	default:
		if mt := mime.TypeByExtension(ext); mt != "" {
			return mt
		}
	}
	if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
		return "text/plain"
	}
	return "application/octet-stream"
}

// isText reports whether a file is served as text rather than base64 blob.
// Text is served byte for byte, so the digest holds either way.
func isText(mt string, data []byte) bool {
	base, _, _ := strings.Cut(mt, ";")
	textual := strings.HasPrefix(base, "text/") || strings.HasSuffix(base, "+json") || strings.HasSuffix(base, "+xml") ||
		slices.Contains([]string{"application/json", "application/yaml", "application/x-yaml", "application/xml", "application/toml"}, base)
	return textual && utf8.Valid(data)
}

// Len is the number of skills in the catalog.
func (c *Catalog) Len() int { return len(c.entries) }

// Skills returns the catalog's entries, SKILL.md URIs in directory order.
func (c *Catalog) Skills() []*skills.Skill { return slices.Clone(c.entries) }

// Advertise declares the Skills extension in caps, when the catalog has any
// skills. Pass caps as ServerOptions.Capabilities. Setting Capabilities drops
// the SDK's default logging capability, so set Logging there too if wanted.
// The resources capability the extension needs comes with Register.
func (c *Catalog) Advertise(caps *mcp.ServerCapabilities) {
	if c.Len() > 0 {
		caps.AddExtension(skills.ExtensionID, nil)
	}
}

// Register serves every file as a resource and the catalog through skills/list
// and skills/get, within the spec's baseline limits (512 files, 16 MiB per
// skill). An empty catalog registers nothing. Call it once, before the server
// connects.
func (c *Catalog) Register(s *mcp.Server) error {
	if c.Len() == 0 {
		return nil
	}
	for _, f := range c.files {
		s.AddResource(f.resource, f.read)
	}
	return skills.Add(s, c.entries, &skills.ServerOptions{Limits: skills.BaselineLimits()})
}

func (f *file) read(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	content := &mcp.ResourceContents{URI: f.resource.URI, MIMEType: f.resource.MIMEType}
	if f.text {
		content.Text = string(f.data)
	} else {
		content.Blob = f.data
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{content}}, nil
}

// ParseFrontmatter reads the YAML frontmatter at the start of a SKILL.md the
// way the Skills extension does, so skills.VerifySkillMD matches the entry:
// timestamps stay strings and every value is JSON-compatible.
func ParseFrontmatter(md []byte) (skills.Frontmatter, error) {
	text := bytes.ReplaceAll(md, []byte("\r\n"), []byte("\n"))
	body, ok := bytes.CutPrefix(text, []byte("---\n"))
	if !ok {
		return nil, fmt.Errorf("must begin with YAML frontmatter (---)")
	}
	end := bytes.Index(body, []byte("\n---\n"))
	if end < 0 && bytes.HasSuffix(body, []byte("\n---")) {
		end = len(body) - len("\n---")
	}
	if end < 0 {
		return nil, fmt.Errorf("frontmatter has no closing ---")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(body[:end], &doc); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	keepTimestampsAsStrings(&doc)
	var fields map[string]any
	if err := doc.Decode(&fields); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("frontmatter is empty")
	}
	// A JSON round trip leaves only JSON values, and fails on anything else.
	b, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("frontmatter is not JSON-compatible: %w", err)
	}
	var fm skills.Frontmatter
	if err := json.Unmarshal(b, &fm); err != nil {
		return nil, err
	}
	return fm, nil
}

func keepTimestampsAsStrings(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" {
		n.Tag = "!!str"
	}
	for _, child := range n.Content {
		keepTimestampsAsStrings(child)
	}
}
