package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	skillassets "github.com/foae/plane-cli/v2"
)

func TestLocalPackagedSkill(t *testing.T) {
	id3 := "33333333-3333-4333-8333-333333333333"
	id4 := "44444444-4444-4444-8444-444444444444"
	commit := "0123456789abcdef0123456789abcdef01234567"
	// Synthetic non-production leak-detection fixtures (no real internal endpoints or workspace identifiers).
	privRE := regexp.MustCompile(`198\.51\.100\.|203\.0\.113\.|corp-internal-ws|\.secrets/|EXAMPLE_PRIVATE_MARKER`)
	if !privRE.MatchString("https://198.51.100.10/api corp-internal-ws") {
		t.Fatal("synthetic privacy leak detector self-check failed")
	}
	roBanned := []string{"v2", "advanced-search", "create", "auth-mode", "expand", "project-page", "--allow-high-impact", "--yes"}

	for _, tc := range []struct {
		envMode, buildMode string
		minRecipes         int
	}{
		{"1", "local-v1-readonly", 35},
		{"rw", "local-v1-controlled", 25},
	} {
		t.Run(tc.buildMode, func(t *testing.T) {
			root := privateTempDir(t)
			exportParent := filepath.Join(root, "export")
			installParent := filepath.Join(root, "install")
			cfgDir := filepath.Join(root, "cfg")

			var mu sync.Mutex
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls++
				mu.Unlock()
				if tc.envMode == "1" && r.Method != http.MethodGet {
					t.Errorf("read-only skill recipe sent %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("X-Api-Key") != canary {
					t.Errorf("unexpected X-Api-Key header: %q", r.Header.Get("X-Api-Key"))
				}
				w.Header().Set("Content-Type", "application/json")
				p := r.URL.Path
				switch {
				case p == "/api/v1/users/me/":
					fmt.Fprintf(w, `{"id":"%s","is_active":true}`, id3)
				case p == projects:
					fmt.Fprintf(w, `{"results":[{"id":"%s","name":"Demo"}],"next_page_results":false}`, approved)
				case p == projectPath:
					fmt.Fprintf(w, `{"id":"%s","name":"Demo","is_member":true,"member_role":20}`, approved)
				case p == projectPath+"summary/":
					fmt.Fprintf(w, `{"id":"%s","counts":{"total":1}}`, approved)
				case p == items && r.Method == http.MethodPost:
					w.WriteHeader(http.StatusCreated)
					fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"ExampleTask"}`, item, approved)
				case strings.HasSuffix(p, "/comments/") && r.Method == http.MethodPost:
					w.WriteHeader(http.StatusCreated)
					fmt.Fprintf(w, `{"id":"%s","project":"%s"}`, id3, approved)
				case strings.HasSuffix(p, "/issue-time-logs/") && r.Method == http.MethodPost:
					w.WriteHeader(http.StatusCreated)
					fmt.Fprintf(w, `{"id":"%s","project":"%s"}`, id3, approved)
				case r.Method == http.MethodPatch:
					fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"UpdatedTask"}`, item, approved)
				case p == projectPath+"overview/", p == projectPath+"sla/", p == projectPath+"analytics/", p == projectPath+"analytics/stats/", p == projectPath+"analytics/advance/", p == projectPath+"reports/summary/", p == projectPath+"reports/breakdown/", p == projectPath+"pages/summary/", p == projectPath+"wiki/tree/", p == projectPath+"due-date-reminder-settings/", p == "/api/v1/workspaces/demo/users/notifications/unread/", p == "/api/v1/workspaces/demo/users/notifications/default-view/", p == "/api/v1/users/me/notification-preferences/", p == "/api/v1/users/me/settings/", p == "/api/v1/users/me/profile/":
					fmt.Fprint(w, `{"ok":true}`)
				case strings.HasSuffix(p, "/branch-name/"):
					fmt.Fprintf(w, `{"id":"%s","branch_name":"feat/demo"}`, item)
				case strings.HasSuffix(p, "/sla/"), strings.HasSuffix(p, "/issue-property-values/"), strings.HasSuffix(p, "/issue-time-logs/"):
					fmt.Fprint(w, `[]`)
				case p == projectPath+"issue-time-logs/project-summary/", p == "/api/v1/workspaces/demo/issue-time-logs/workspace-summary/":
					fmt.Fprint(w, `{"total_minutes":30}`)
				case strings.HasSuffix(p, "/relations/"):
					fmt.Fprintf(w, `{"blocking":[{"issue_id":"%s","project_id":"%s"}]}`, id3, approved)
				case p == "/api/v1/workspaces/demo/work-items/search/":
					fmt.Fprintf(w, `{"issues":[{"id":"%s","sequence_id":1,"name":"Example","project_id":"%s"}]}`, item, approved)
				case p == "/api/v1/workspaces/demo/search/":
					fmt.Fprint(w, `{"issues":[]}`)
				case p == "/api/v1/workspaces/demo/users/notifications/":
					fmt.Fprintf(w, `[{"id":"%s","title":"Notice","read_at":null,"created_at":"2026-12-17T00:00:00Z"}]`, id3)
				case strings.HasSuffix(p, "/members/"), strings.HasSuffix(p, "/project-members/"), strings.HasSuffix(p, "/estimate-points/"), strings.HasSuffix(p, "/work-item-types/"), strings.HasSuffix(p, "/workflows/"), strings.HasSuffix(p, "/issue-properties/"), strings.HasSuffix(p, "/wiki/collections/"), strings.HasSuffix(p, "/recurrence/"), strings.HasSuffix(p, "/views/"), strings.HasSuffix(p, "/page-templates/"), strings.HasSuffix(p, "/project-templates/"), strings.HasSuffix(p, "/automations/"), strings.HasSuffix(p, "/webhooks/"):
					fmt.Fprintf(w, `[{"id":"%s","project":"%s","name":"Item"}]`, id3, approved)
				case strings.HasSuffix(p, "/estimates/"):
					fmt.Fprintf(w, `{"id":"%s","project":"%s"}`, id3, approved)
				case p == projectPath+"cycles/" && r.URL.Query().Get("cycle_view") == "current":
					fmt.Fprintf(w, `[{"id":"%s","project":"%s","name":"Current"}]`, id3, approved)
				case r.Method == http.MethodGet && (strings.HasSuffix(p, "/work-items/"+item+"/") || strings.HasPrefix(p, "/api/v1/workspaces/demo/work-items/")):
					fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"Example","sequence_id":1}`, item, approved)
				default:
					fmt.Fprintf(w, `{"results":[{"id":"%s","project":"%s","project_id":"%s","name":"Example","sequence_id":1}],"next_page_results":false}`, item, approved, approved)
				}
			}))
			defer server.Close()

			t.Setenv("HOME", root)
			t.Setenv("PLANE_CLI_LOCAL", tc.envMode)
			t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
			t.Setenv("PLANE_CLI_API_KEY", canary)
			c := workItemCatalog(t)
			b := Build{Version: "dev", Commit: commit}

			// Export and install the embedded skill.
			code, out, diag := invokeWithBuild(t, c, []string{"skill", "export", "--dir", exportParent}, nil, b)
			if code != 0 || diag != "" || !strings.Contains(out, `"action":"exported"`) {
				t.Fatalf("skill export failed: %d %s %s", code, out, diag)
			}
			code, out, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", installParent, "--yes"}, nil, b)
			if code != 0 || diag != "" || !strings.Contains(out, `"action":"installed"`) {
				t.Fatalf("skill install failed: %d %s %s", code, out, diag)
			}
			code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", installParent, "--check"}, nil, b)
			if code != 0 || diag != "" {
				t.Fatalf("skill install --check failed: %d %s", code, diag)
			}

			skillDir := filepath.Join(installParent, "plane-cli")
			metaRaw, err := os.ReadFile(filepath.Join(skillDir, "skill-metadata.json"))
			if err != nil {
				t.Fatal(err)
			}
			var meta skillassets.Metadata
			if err := json.Unmarshal(metaRaw, &meta); err != nil {
				t.Fatal(err)
			}
			if meta.Origin != skillassets.DefaultOrigin || meta.Mode != tc.buildMode || meta.SourceCommit != commit || !meta.Snapshot || meta.CLIVersion != "dev" {
				t.Fatalf("unexpected skill metadata: %+v", meta)
			}
			if meta.ContentSHA256 != skillassets.ComputeContentSHA256(meta.FilesSHA256) {
				t.Fatal("content_sha256 mismatch")
			}

			entry, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md"))
			if err != nil {
				t.Fatal(err)
			}
			if lines := strings.Count(string(entry), "\n"); lines > 200 {
				t.Fatalf("SKILL.md lines=%d > 200", lines)
			}
			if approxTokens := (len(entry) + 3) / 4; approxTokens > 2000 {
				t.Fatalf("SKILL.md approx tokens=%d > 2000", approxTokens)
			}
			if !strings.Contains(string(entry), "On mismatch, stop") || !strings.Contains(string(entry), "offline help/schema") {
				t.Fatal("SKILL.md missing mismatch recovery contract")
			}

			// Walk every file for zero private leaks and readonly forbidden words.
			if err := filepath.WalkDir(skillDir, func(path string, d os.DirEntry, werr error) error {
				if werr != nil || d.IsDir() {
					return werr
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if hits := privRE.FindAllString(string(raw), -1); len(hits) > 0 {
					t.Fatalf("%s leaked private words: %v", path, hits)
				}
				if tc.envMode == "1" {
					lower := strings.ToLower(string(raw))
					for _, word := range roBanned {
						if strings.Contains(lower, word) {
							t.Fatalf("readonly skill %s leaked %q", path, word)
						}
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			recipes := packagedSkillRecipes(t, skillDir)
			if len(recipes) < tc.minRecipes {
				t.Fatalf("expected >= %d recipes, got %d", tc.minRecipes, len(recipes))
			}

			// Seed profile & fixture files for executing every sh recipe.
			profileMode := "read-only"
			if tc.envMode == "rw" {
				profileMode = "controlled-write"
			}
			localInvoke(t, c, []string{"profile", "set", "dev-pm", "--base-url", server.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", profileMode, "--default"}, 0)
			if tc.envMode == "rw" {
				localInvoke(t, c, []string{"profile", "set", "dev-ro", "--base-url", server.URL, "--workspace", "demo", "--project", approved, "--role", "qa", "--mode", "read-only"}, 0)
			}
			_ = os.WriteFile(filepath.Join(root, "item.json"), []byte(`{"name":"ExampleTask"}`), 0o600)
			_ = os.WriteFile(filepath.Join(root, "update.json"), []byte(`{"priority":"low"}`), 0o600)
			_ = os.WriteFile(filepath.Join(root, "bulk.json"), []byte(`{"issue_ids":["`+item+`"]}`), 0o600)
			t.Chdir(root)

			repl := strings.NewReplacer(
				"$BASE_URL", server.URL,
				"$WORKSPACE", "demo",
				"$PROJECT", approved,
				"$STATE", id3,
				"$ITEM", item,
				"$IDENT", "DEMO-1",
				"$CYCLE", id3,
				"$MODULE", id3,
				"$MILESTONE", id3,
				"$ESTIMATE", id3,
				"$ANCHOR", "demo-anchor",
			)

			for _, rec := range recipes {
				if strings.Contains(rec.command, "--allow-high-impact") {
					t.Fatalf("recipe must not hardcode --allow-high-impact: %s:%d %s", rec.file, rec.line, rec.command)
				}
				t.Run(fmt.Sprintf("%s:%d", rec.file, rec.line), func(t *testing.T) {
					words := strings.Fields(rec.command)
					args := make([]string, 0, len(words)-1)
					for _, w := range words[1:] {
						args = append(args, repl.Replace(strings.Trim(w, "\"")))
					}
					mu.Lock()
					before := calls
					mu.Unlock()
					code, out, errout := invokeWithBuild(t, c, args, nil, b)
					if code != 0 || errout != "" {
						t.Fatalf("recipe %q failed: code=%d out=%s err=%s", rec.command, code, out, errout)
					}
					if strings.Contains(out+errout, canary) {
						t.Fatal("credential canary leaked in recipe output")
					}
					mu.Lock()
					after := calls
					mu.Unlock()
					offline := args[0] == "version" || args[0] == "commands" || args[0] == "schema" || args[0] == "profile" || args[0] == "skill" || strings.Contains(rec.command, "--help") || strings.Contains(rec.command, "--dry-run")
					if offline && !(args[0] == "profile" && slices.Contains(args, "--online")) {
						if after != before {
							t.Fatalf("offline recipe %q sent %d requests", rec.command, after-before)
						}
					} else if after <= before {
						t.Fatalf("online recipe %q sent 0 requests", rec.command)
					}
				})
			}
			_ = id4
		})
	}
}

func TestLocalSkillInstallSafetyAndChecks(t *testing.T) {
	if slices.Contains(HandlerIDs(), "skill-show") || slices.Contains(HandlerIDs(), "skill-export") || slices.Contains(HandlerIDs(), "skill-install") {
		t.Fatal("skill handlers must never enter general HandlerIDs()")
	}

	root := privateTempDir(t)
	t.Setenv("HOME", root)
	t.Setenv("PLANE_CLI_LOCAL", "1")
	c := workItemCatalog(t)
	commitA := "0123456789abcdef0123456789abcdef01234567"
	commitB := "fedcba9876543210fedcba9876543210fedcba98"
	buildA := Build{Version: "dev", Commit: commitA}
	buildB := Build{Version: "dev", Commit: commitB}

	// Verify skill commands appear in commands and schema with local_effect.
	raw := localInvoke(t, c, []string{"commands", "skill"}, 0)
	if !strings.Contains(raw, `"local_effect":"none"`) || !strings.Contains(raw, `"local_effect":"local_file_write"`) {
		t.Fatalf("missing local_effect in skill commands: %s", raw)
	}

	// skill show --list / --reference / --raw / mutexes.
	code, out, diag := invokeWithBuild(t, c, []string{"skill", "show", "--list"}, nil, buildA)
	if code != 0 || diag != "" || !strings.Contains(out, `"SKILL.md"`) || !strings.Contains(out, `"skill-metadata.json"`) {
		t.Fatalf("skill show --list failed: %d %s %s", code, out, diag)
	}
	code, out, diag = invokeWithBuild(t, c, []string{"skill", "show", "--reference", "reading-data", "--raw"}, nil, buildA)
	if code != 0 || diag != "" || !strings.Contains(out, "# Reading projects") {
		t.Fatalf("skill show --reference --raw failed: %d %s %s", code, out, diag)
	}
	for _, bad := range [][]string{
		{"skill", "show", "--list", "--raw"},
		{"skill", "show", "--reference", "reading-data", "--file", "SKILL.md"},
		{"skill", "show", "--file", "../VERSION"},
		{"skill", "show", "--file", "nonexistent.md"},
	} {
		code, _, _ := invokeWithBuild(t, c, bad, nil, buildA)
		if code != 2 {
			t.Fatalf("%v => %d; want 2", bad, code)
		}
	}

	// Missing/unknown commit refuses install.
	skillsRoot := filepath.Join(root, "skills")
	code, _, _ = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--yes"}, nil, Build{Version: "dev", Commit: "unknown"})
	if code != 1 {
		t.Fatalf("expected exit 1 on unknown commit, got %d", code)
	}

	// Reject /, $HOME, .., and symlink parent/target.
	for _, badDir := range []string{"/", root, root + "/a/../b"} {
		code, _, _ := invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", badDir, "--yes"}, nil, buildA)
		if code != 2 {
			t.Fatalf("bad skills-dir %q => %d; want 2", badDir, code)
		}
	}
	realTarget := filepath.Join(root, "real-target")
	symSkills := filepath.Join(root, "sym-skills")
	_ = os.MkdirAll(realTarget, 0o755)
	_ = os.Symlink(realTarget, symSkills)
	code, _, _ = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", symSkills, "--yes"}, nil, buildA)
	if code != 1 {
		t.Fatalf("expected symlink rejection exit 1, got %d", code)
	}

	// Dry-run and missing --yes checks, then install & idempotency.
	code, out, _ = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--dry-run"}, nil, buildA)
	if code != 0 || !strings.Contains(out, `"action":"would_install"`) {
		t.Fatalf("dry-run failed: %d %s", code, out)
	}
	if _, err := os.Stat(skillsRoot); !os.IsNotExist(err) {
		t.Fatalf("dry-run created directory %s", skillsRoot)
	}
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot}, nil, buildA)
	if code != 2 || !strings.Contains(diag, `"confirmation_required"`) {
		t.Fatalf("missing --yes => %d %s", code, diag)
	}
	code, out, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--yes"}, nil, buildA)
	if code != 0 || diag != "" || !strings.Contains(out, `"action":"installed"`) {
		t.Fatalf("install failed: %d %s %s", code, out, diag)
	}
	// Idempotent repeat without --yes or --overwrite succeeds.
	code, out, _ = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot}, nil, buildA)
	if code != 0 || !strings.Contains(out, `"action":"up_to_date"`) {
		t.Fatalf("idempotent install failed: %d %s", code, out)
	}

	// Drift detection (--check exits 1; install refuses without --overwrite --yes).
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--check"}, nil, buildB)
	if code != 1 || !strings.Contains(diag, `"skill_drift"`) {
		t.Fatalf("drift --check failed: %d %s", code, diag)
	}
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--yes"}, nil, buildB)
	if code != 2 || !strings.Contains(diag, `"skill_conflict"`) {
		t.Fatalf("expected conflict exit 2, got %d %s", code, diag)
	}
	code, _, _ = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--overwrite"}, nil, buildB)
	if code != 2 {
		t.Fatalf("expected missing --yes exit 2 on overwrite, got %d", code)
	}
	code, out, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--overwrite", "--yes"}, nil, buildB)
	if code != 0 || diag != "" || !strings.Contains(out, `"action":"updated"`) {
		t.Fatalf("overwrite update failed: %d %s %s", code, out, diag)
	}

	// Cross-mode replacement refuses silent overwrite, succeeds with --overwrite --yes.
	t.Setenv("PLANE_CLI_LOCAL", "rw")
	code, _, _ = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--yes"}, nil, buildB)
	if code != 2 {
		t.Fatalf("cross-mode silent overwrite should exit 2, got %d", code)
	}
	code, out, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--overwrite", "--yes"}, nil, buildB)
	if code != 0 || diag != "" || !strings.Contains(out, `"action":"updated"`) {
		t.Fatalf("cross-mode explicit overwrite failed: %d %s %s", code, out, diag)
	}

	// Modified registered file (even with --overwrite --yes) refuses overwrite and keeps user edit.
	if err := os.WriteFile(filepath.Join(skillsRoot, "plane-cli", "SKILL.md"), []byte("# user local edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--check"}, nil, buildA)
	if code != 1 || !strings.Contains(diag, `"skill_modified"`) {
		t.Fatalf("modified registered file --check should exit 1 skill_modified, got %d %s", code, diag)
	}
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--overwrite", "--yes"}, nil, buildA)
	if code != 2 || !strings.Contains(diag, `"skill_conflict"`) {
		t.Fatalf("modified registered file should refuse overwrite, got %d %s", code, diag)
	}
	if data, err := os.ReadFile(filepath.Join(skillsRoot, "plane-cli", "SKILL.md")); err != nil || string(data) != "# user local edit\n" {
		t.Fatalf("modified SKILL.md altered: %v %q", err, data)
	}

	// Missing registered file refuses overwrite and fails --check cleanly.
	missingRoot := filepath.Join(root, "skills-missing")
	if code, _, diag := invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", missingRoot, "--yes"}, nil, buildA); code != 0 {
		t.Fatalf("setup missing test install failed: %d %s", code, diag)
	}
	if err := os.Remove(filepath.Join(missingRoot, "plane-cli", "LICENSE")); err != nil {
		t.Fatal(err)
	}
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", missingRoot, "--check"}, nil, buildA)
	if code != 1 || !strings.Contains(diag, `"skill_modified"`) {
		t.Fatalf("missing registered file --check should exit 1 skill_modified, got %d %s", code, diag)
	}
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", missingRoot, "--overwrite", "--yes"}, nil, buildB)
	if code != 2 || !strings.Contains(diag, `"skill_conflict"`) {
		t.Fatalf("missing registered file should refuse overwrite even on upgrade, got %d %s", code, diag)
	}

	// Extra unmanaged user file refuses overwrite EVEN WITH --overwrite --yes.
	_ = os.RemoveAll(skillsRoot)
	if code, _, diag := invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--yes"}, nil, buildA); code != 0 {
		t.Fatalf("re-install for extra file check failed: %d %s", code, diag)
	}
	extraFile := filepath.Join(skillsRoot, "plane-cli", "custom-user-notes.md")
	_ = os.WriteFile(extraFile, []byte("keep me"), 0o600)
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--overwrite", "--yes"}, nil, buildA)
	if code != 2 || !strings.Contains(diag, `"skill_conflict"`) {
		t.Fatalf("unmanaged extra file should refuse overwrite, got %d %s", code, diag)
	}
	if data, err := os.ReadFile(extraFile); err != nil || string(data) != "keep me" {
		t.Fatalf("user file altered: %v %q", err, data)
	}

	// Export refuses existing dir without --overwrite, succeeds with --overwrite.
	exportRoot := filepath.Join(root, "exp")
	code, _, _ = invokeWithBuild(t, c, []string{"skill", "export", "--dir", exportRoot}, nil, buildA)
	if code != 0 {
		t.Fatalf("export failed: %d", code)
	}
	code, _, _ = invokeWithBuild(t, c, []string{"skill", "export", "--dir", exportRoot}, nil, buildA)
	if code != 2 {
		t.Fatalf("repeat export without --overwrite should exit 2, got %d", code)
	}
	code, _, _ = invokeWithBuild(t, c, []string{"skill", "export", "--dir", exportRoot, "--overwrite"}, nil, buildA)
	if code != 0 {
		t.Fatalf("export --overwrite failed: %d", code)
	}
}

func TestLocalSkillRollbackPaths(t *testing.T) {
	root := privateTempDir(t)
	t.Setenv("HOME", root)
	t.Setenv("PLANE_CLI_LOCAL", "1")
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)
	buildA := Build{Version: "dev", Commit: "0123456789abcdef0123456789abcdef01234567"}
	buildB := Build{Version: "dev", Commit: "fedcba9876543210fedcba9876543210fedcba98"}

	origRename := testSkillDirOps.rename
	t.Cleanup(func() { testSkillDirOps.rename = origRename })

	// 1. Replace fails after backup; rollback succeeds cleanly and restores buildA.
	skillsRoot := filepath.Join(root, "skills-rb-ok")
	if code, _, diag := invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--yes"}, nil, buildA); code != 0 {
		t.Fatalf("setup buildA install failed: %d %s", code, diag)
	}
	step := 0
	testSkillDirOps.rename = func(r *os.Root, oldname, newname string) error {
		step++
		if step == 2 && newname == "plane-cli" {
			return errors.New("injected replace failure")
		}
		return origRename(r, oldname, newname)
	}
	code, _, diag := invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--overwrite", "--yes"}, nil, buildB)
	if code != 1 || !strings.Contains(diag, `"configuration_error"`) || !strings.Contains(diag, "original directory restored") || strings.Contains(diag, canary) {
		t.Fatalf("rollback-restored install unexpected result: code=%d diag=%s", code, diag)
	}
	testSkillDirOps.rename = origRename
	if code, _, checkDiag := invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsRoot, "--check"}, nil, buildA); code != 0 {
		t.Fatalf("restored buildA skill failed --check: %d %s", code, checkDiag)
	}
	entries, err := os.ReadDir(skillsRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".plane-cli.") {
			t.Fatalf("unexpected leftover temp/backup dir after restore: %s", entry.Name())
		}
	}

	// 2. Replace fails AND rollback fails; error reports backup path without leaking secrets and preserves recoverable backup.
	skillsFailRoot := filepath.Join(root, "skills-rb-fail")
	if code, _, diag := invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsFailRoot, "--yes"}, nil, buildA); code != 0 {
		t.Fatalf("setup buildA second install failed: %d %s", code, diag)
	}
	step = 0
	testSkillDirOps.rename = func(r *os.Root, oldname, newname string) error {
		step++
		if step == 2 {
			return errors.New("injected replace failure")
		}
		if step == 3 {
			return errors.New("injected rollback failure")
		}
		return origRename(r, oldname, newname)
	}
	code, _, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", skillsFailRoot, "--overwrite", "--yes"}, nil, buildB)
	if code != 1 || !strings.Contains(diag, `"configuration_error"`) || !strings.Contains(diag, "rollback from .plane-cli.bak.") || !strings.Contains(diag, "injected rollback failure") || !strings.Contains(diag, `"recovery":"`) || strings.Contains(diag, canary) {
		t.Fatalf("double-failure rollback unexpected result: code=%d diag=%s", code, diag)
	}
	if _, err := os.Stat(filepath.Join(skillsFailRoot, "plane-cli")); !os.IsNotExist(err) {
		t.Fatalf("expected plane-cli absent when rollback failed, got %v", err)
	}
	failEntries, err := os.ReadDir(skillsFailRoot)
	if err != nil {
		t.Fatal(err)
	}
	var bakDir string
	for _, entry := range failEntries {
		if strings.HasPrefix(entry.Name(), ".plane-cli.bak.") {
			bakDir = filepath.Join(skillsFailRoot, entry.Name())
		}
		if strings.HasPrefix(entry.Name(), ".plane-cli.tmp.") {
			t.Fatalf("expected tmp dir cleaned up on rollback failure, found %s", entry.Name())
		}
	}
	if bakDir == "" {
		t.Fatal("expected recoverable .plane-cli.bak.* directory to remain on disk")
	}
	if _, err := os.Stat(filepath.Join(bakDir, "skill-metadata.json")); err != nil {
		t.Fatalf("backup metadata missing: %v", err)
	}
}
