package skillassets

import (
	"strings"
	"testing"
)

func TestRenderIsolationAndHashes(t *testing.T) {
	commit := "0123456789abcdef0123456789abcdef01234567"
	for _, mode := range []string{"local-v1-readonly", "local-v1-controlled"} {
		b, err := Render(Identity{Version: "dev", Commit: commit, Mode: mode, Origin: DefaultOrigin})
		if err != nil {
			t.Fatalf("mode %s render: %v", mode, err)
		}
		if b.Metadata.Mode != mode || b.Metadata.SourceCommit != commit || !b.Metadata.Snapshot || b.Metadata.CLIVersion != "dev" {
			t.Fatalf("unexpected metadata: %+v", b.Metadata)
		}
		if b.Metadata.ContentSHA256 != ComputeContentSHA256(b.Metadata.FilesSHA256) {
			t.Fatalf("content_sha256 mismatch")
		}
		skill, ok := b.Get("SKILL.md")
		if !ok || strings.Contains(string(skill.Data), "@COMMIT@") || !strings.Contains(string(skill.Data), commit) {
			t.Fatalf("SKILL.md placeholder issue for %s", mode)
		}
		if _, ok := b.Get("LICENSE"); !ok {
			t.Fatalf("missing LICENSE")
		}
		if _, ok := b.Get("skill-metadata.json"); !ok {
			t.Fatalf("missing skill-metadata.json")
		}
	}
	if _, err := Render(Identity{Version: "dev", Commit: commit, Mode: "invalid"}); err == nil {
		t.Fatal("expected error for invalid mode")
	}
}
