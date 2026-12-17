// Package skillassets embeds and renders the local API v1 skill templates.
package skillassets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
)

// DefaultOrigin identifies the HaveShu Plane CLI repository origin.
const DefaultOrigin = "yuemingist/plane-cli"

var placeholderRE = regexp.MustCompile(`@[A-Z_]+@`)

// Identity provides build metadata injected into rendered skill assets.
type Identity struct {
	Version string
	Commit  string
	Mode    string
	Origin  string
}

// Metadata describes the rendered skill bundle in skill-metadata.json.
type Metadata struct {
	SkillVersion      string            `json:"skill_version"`
	CLIVersion        string            `json:"cli_version"`
	SupportedCLIRange string            `json:"supported_cli_range"`
	SourceCommit      string            `json:"source_commit"`
	Snapshot          bool              `json:"snapshot"`
	Origin            string            `json:"origin"`
	Mode              string            `json:"mode"`
	FilesSHA256       map[string]string `json:"files_sha256"`
	ContentSHA256     string            `json:"content_sha256"`
}

// File represents one rendered asset file inside the skill bundle.
type File struct {
	Path   string `json:"path"`
	Data   []byte `json:"-"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
	Lines  int    `json:"lines"`
}

// Bundle contains the rendered skill tree and deterministic metadata manifest.
type Bundle struct {
	Metadata      Metadata
	MetadataBytes []byte
	Files         []File
	byPath        map[string]File
}

// Get returns a rendered file (including skill-metadata.json) by relative path.
func (b *Bundle) Get(relPath string) (File, bool) {
	f, ok := b.byPath[relPath]
	return f, ok
}

// AllFiles returns all bundle files including skill-metadata.json sorted by path.
func (b *Bundle) AllFiles() []File {
	out := make([]File, 0, len(b.byPath))
	for _, f := range b.byPath {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// ValidCommit reports whether commit is a non-empty hexadecimal git revision.
func ValidCommit(commit string) bool {
	if len(commit) < 7 || len(commit) > 64 {
		return false
	}
	for _, ch := range commit {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

// NormalizeMode maps a build mode to its embedded template root and canonical mode name.
func NormalizeMode(mode string) (string, string, error) {
	canonical := strings.TrimPrefix(strings.TrimSpace(mode), "env-")
	switch canonical {
	case "local-v1-readonly":
		return "skills/local-v1/readonly", canonical, nil
	case "local-v1-controlled":
		return "skills/local-v1/controlled", canonical, nil
	default:
		return "", "", errors.New("unsupported local build mode for skill assets")
	}
}

// ValidMemberPath enforces strict relative path safety for skill bundle members.
func ValidMemberPath(rel string) error {
	if !fs.ValidPath(rel) || rel == "." || strings.Contains(rel, "\\") {
		return fmt.Errorf("invalid skill member path: %q", rel)
	}
	for _, r := range rel {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("control character in skill member path: %q", rel)
		}
	}
	return nil
}

// ComputeContentSHA256 computes the deterministic digest across sorted non-metadata files.
func ComputeContentSHA256(filesSHA map[string]string) string {
	keys := make([]string, 0, len(filesSHA))
	for k := range filesSHA {
		if k == "skill-metadata.json" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00%s\n", k, filesSHA[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Render builds a deterministic, placeholder-free skill bundle for the given build identity.
func Render(id Identity) (*Bundle, error) {
	rootDir, canonicalMode, err := NormalizeMode(id.Mode)
	if err != nil {
		return nil, err
	}
	rawVersion, err := fs.ReadFile(embedded, "VERSION")
	if err != nil {
		return nil, err
	}
	skillVersion := strings.TrimSpace(string(rawVersion))
	if skillVersion == "" {
		return nil, errors.New("empty VERSION asset")
	}
	licenseBytes, err := fs.ReadFile(embedded, "LICENSE")
	if err != nil {
		return nil, err
	}
	sub, err := fs.Sub(embedded, rootDir)
	if err != nil {
		return nil, err
	}
	if _, err := fs.Stat(sub, "SKILL.md"); err != nil {
		return nil, fmt.Errorf("mode %s skill assets unavailable in this build: %w", canonicalMode, err)
	}

	cliVersion := strings.TrimPrefix(strings.TrimSpace(id.Version), "v")
	if cliVersion == "" {
		cliVersion = "dev"
	}
	commit := strings.TrimSpace(id.Commit)
	if commit == "" {
		commit = "unknown"
	}
	origin := strings.TrimSpace(id.Origin)
	if origin == "" {
		origin = DefaultOrigin
	}
	snapshot := cliVersion == "dev" || strings.Contains(cliVersion, "-")
	if !snapshot && cliVersion != skillVersion {
		return nil, fmt.Errorf("release CLI version %q differs from skill version %q", cliVersion, skillVersion)
	}

	replacer := strings.NewReplacer(
		"@VERSION@", skillVersion,
		"@CLI_VERSION@", cliVersion,
		"@COMMIT@", commit,
		"@MODE@", canonicalMode,
		"@ORIGIN@", origin,
	)

	seenLower := map[string]bool{}
	files := make([]File, 0, 10)
	addFile := func(rel string, data []byte) error {
		if err := ValidMemberPath(rel); err != nil {
			return err
		}
		lower := strings.ToLower(rel)
		if seenLower[lower] {
			return fmt.Errorf("duplicate or case-colliding skill path: %s", rel)
		}
		seenLower[lower] = true
		sum := sha256.Sum256(data)
		files = append(files, File{
			Path:   rel,
			Data:   data,
			SHA256: hex.EncodeToString(sum[:]),
			Bytes:  len(data),
			Lines:  bytes.Count(data, []byte{'\n'}),
		})
		return nil
	}

	if err := addFile("LICENSE", licenseBytes); err != nil {
		return nil, err
	}

	err = fs.WalkDir(sub, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("nonregular embedded skill file: %s", path)
		}
		raw, err := fs.ReadFile(sub, path)
		if err != nil {
			return err
		}
		rendered := []byte(replacer.Replace(string(raw)))
		if placeholderRE.Match(rendered) {
			return fmt.Errorf("unresolved placeholder in %s", path)
		}
		return addFile(path, rendered)
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	filesSHA := make(map[string]string, len(files))
	byPath := make(map[string]File, len(files)+1)
	for _, f := range files {
		filesSHA[f.Path] = f.SHA256
		byPath[f.Path] = f
	}

	meta := Metadata{
		SkillVersion:      skillVersion,
		CLIVersion:        cliVersion,
		SupportedCLIRange: "=" + cliVersion,
		SourceCommit:      commit,
		Snapshot:          snapshot,
		Origin:            origin,
		Mode:              canonicalMode,
		FilesSHA256:       filesSHA,
		ContentSHA256:     ComputeContentSHA256(filesSHA),
	}
	metaJSON, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, err
	}
	metaJSON = append(metaJSON, '\n')
	metaSum := sha256.Sum256(metaJSON)
	byPath["skill-metadata.json"] = File{
		Path:   "skill-metadata.json",
		Data:   metaJSON,
		SHA256: hex.EncodeToString(metaSum[:]),
		Bytes:  len(metaJSON),
		Lines:  bytes.Count(metaJSON, []byte{'\n'}),
	}

	return &Bundle{
		Metadata:      meta,
		MetadataBytes: metaJSON,
		Files:         files,
		byPath:        byPath,
	}, nil
}
