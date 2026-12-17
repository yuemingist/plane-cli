package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/foae/plane-cli/v2/internal/spec"
)

func TestLocalV1Plan(t *testing.T) {
	catalog := workItemCatalog(t)
	for _, mode := range []string{"1", "rw"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("PLANE_CLI_LOCAL", mode)
			p, err := newLocalPlan(catalog)
			if err != nil {
				t.Fatal(err)
			}
			if err = spec.CheckCatalog(p.Catalog); err != nil {
				t.Fatal(err)
			}
			var high, irreversible, read, write, required, optional, none, deletes int
			for _, d := range p.Catalog.Commands {
				name := strings.Join(d.Path, " ")
				op := p.operations[name]
				v := d.Versions["v1"]
				has := func(flag string) bool {
					return slices.ContainsFunc(v.Flags, func(f spec.Flag) bool { return f.Name == flag })
				}
				if d.SideEffect == "read" {
					read++
				} else if !d.Local {
					write++
				}
				if mode == "1" {
					raw, _ := json.Marshal(d)
					for _, word := range []string{"v2", "advanced-search", "create", "auth-mode", "expand", "project-page", "--allow-high-impact"} {
						if strings.Contains(string(raw), word) {
							t.Errorf("%s leaks %q", name, word)
						}
					}
				}
				if op.Policy.HighImpact {
					high++
					if op.Policy.Reversible == nil || !op.Policy.RequiresYes || !op.Policy.RequiresAllow || op.Policy.Recovery == "" {
						t.Fatal(name)
					}
					if !*op.Policy.Reversible {
						irreversible++
					}
				} else if op.Policy.Reversible != nil {
					t.Fatal(name)
				}
				if has("allow-high-impact") != op.Policy.HighImpact || has("if-match") != (op.Policy.Concurrency == "if-match") || has("if-unmodified-since") != (op.Policy.Concurrency == "if-unmodified-since") {
					t.Fatal(name)
				}
				if v.Method == "DELETE" {
					deletes++
					if d.SideEffect != "destructive" {
						t.Errorf("%s DELETE classified as %s", name, d.SideEffect)
					}
				}
				if op.Custom != nil && op.Custom.SideEffect == "write" {
					var schema fields
					if err := json.Unmarshal(v.Schema, &schema); err != nil {
						t.Fatal(err)
					}
					body, _ := schema["properties"].(fields)["body"].(fields)
					switch op.BodyMode {
					case "none":
						none++
						if has("body-file") || body != nil {
							t.Fatal(name)
						}
						continue
					case "required":
						required++
					case "optional":
						optional++
					default:
						t.Fatal(name)
					}
					if !has("body-file") || body["additionalProperties"] != false || len(body["properties"].(fields)) == 0 {
						t.Fatal(name)
					}
				}
				if op.Custom != nil && op.Custom.AllowAll && v.Pagination != "v1" {
					t.Fatal(name)
				}
				if op.Policy.SupportsTable != (len(v.TableColumns) > 0) || op.Policy.SupportsTable && !has("output") {
					t.Fatal(name)
				}
				for _, f := range v.Flags {
					if f.Name == "output" && strings.Contains(f.Description, "table") != op.Policy.SupportsTable {
						t.Fatal(name)
					}
				}
			}
			t.Logf("read=%d write=%d high=%d irreversible=%d DELETE=%d custom required=%d optional=%d none=%d", read, write, high, irreversible, deletes, required, optional, none)
			if mode == "1" && (read != 106 || write != 0 || high != 0) {
				t.Fail()
			}
			if mode == "rw" && (read != 108 || write != 123 || high != 44 || irreversible != 33 || required != 45 || optional != 1 || none != 23) {
				t.Fail()
			}

			// Verify profile set schema/help trimming in readonly and self-consistency of commands --side-effect for every leaf.
			profileSetRaw := localInvoke(t, catalog, []string{"schema", "profile", "set"}, 0)
			if mode == "1" {
				if strings.Contains(profileSetRaw, "controlled-write") || !strings.Contains(profileSetRaw, `"enum":["read-only"]`) {
					t.Fatalf("readonly profile set schema/help leaked controlled-write: %s", profileSetRaw)
				}
			} else if !strings.Contains(profileSetRaw, `"controlled-write"`) {
				t.Fatalf("controlled profile set missing controlled-write enum: %s", profileSetRaw)
			}

			skillInstallRaw := localInvoke(t, catalog, []string{"schema", "skill", "install"}, 0)
			if !strings.Contains(skillInstallRaw, `"requires_yes":true`) || !strings.Contains(skillInstallRaw, `"requires_confirmation":true`) {
				t.Fatalf("skill install policy must disclose confirmation: %s", skillInstallRaw)
			}

			bySideEffect := map[string]map[string]bool{}
			for _, d := range p.Catalog.Commands {
				if bySideEffect[d.SideEffect] != nil {
					continue
				}
				raw := localInvoke(t, catalog, []string{"commands", "--side-effect", d.SideEffect}, 0)
				var listed struct {
					Data []struct {
						Path []string `json:"path"`
					} `json:"data"`
				}
				if err := json.Unmarshal([]byte(raw), &listed); err != nil {
					t.Fatalf("unmarshal commands --side-effect %s: %v", d.SideEffect, err)
				}
				set := map[string]bool{}
				for _, entry := range listed.Data {
					set[strings.Join(entry.Path, " ")] = true
				}
				bySideEffect[d.SideEffect] = set
			}
			for _, d := range p.Catalog.Commands {
				cmdPath := strings.Join(d.Path, " ")
				if !bySideEffect[d.SideEffect][cmdPath] {
					t.Fatalf("command %q with side_effect=%q not returned by commands --side-effect %q", cmdPath, d.SideEffect, d.SideEffect)
				}
			}
		})
	}
}

func TestLocalV1DisabledDifference(t *testing.T) {
	c := workItemCatalog(t)
	t.Setenv("PLANE_CLI_LOCAL", "rw")
	rw, err := newLocalPlan(c)
	if err != nil {
		t.Fatal(err)
	}
	old := localOnly
	localOnly = "1"
	t.Cleanup(func() { localOnly = old })
	ro, err := newLocalPlan(c)
	if err != nil {
		t.Fatal(err)
	}
	delta := 0
	for name := range rw.operations {
		if ro.operations[name] != nil {
			continue
		}
		delta++
		for _, args := range []string{"--profile p --role pm schema " + name, "--profile p --role pm " + name + " --dry-run"} {
			code, out, diag := invoke(t, c, strings.Fields(args), nil)
			if code != 7 || out != "" || !strings.Contains(diag, "operation_unavailable") || strings.Contains(diag, name) {
				t.Fatalf("%s => %d %s", args, code, diag)
			}
		}
		for _, args := range []string{"--profile=p --role=pm --output=json help " + name, "schema -- " + name, name + " --help", "--output json --profile p " + name + " --yes --allow-high-impact"} {
			if e := ro.diagnose(strings.Fields(args)); e == nil || e.Exit != 7 {
				t.Fatalf("%s: %v", args, e)
			}
		}
	}
	if delta != 125 {
		t.Fatalf("disabled delta=%d", delta)
	}
	t.Logf("%d paths × schema/dry-run returned 7; locked mode ignores rw environment", delta)
	for _, args := range []string{"schema worklog creat", "worklog creat", "worklog create --profile", "schema dashboard add-widgt", "--profile worklog create"} {
		localInvoke(t, c, strings.Fields(args), 2)
	}
	for _, args := range []string{
		"--profile foo worklog --role pm create --help",
		"help --profile p dashboard add-widget",
		"--output json schema -- worklog create",
		"-- worklog create",
		"worklog create --work-item " + item + " --duration-minutes 30 --date 2026-12-17 --yes",
		"work-item create --state " + item + " --name test --yes",
	} {
		localInvoke(t, c, strings.Fields(args), 7)
	}
}

func TestLocalV1ReadOnlyRejects(t *testing.T) {
	var netCalls atomic.Int32
	c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
		netCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	t.Setenv("PLANE_CLI_LOCAL", "1")
	roBanned := []string{"v2", "advanced-search", "create", "auth-mode", "expand", "project-page", "--allow-high-impact"}
	cases := [][]string{
		{"work-item", "update", "--id", item, "--priority", "low", "--if-unmodified-since", "2026-12-17T00:00:00Z", "--yes"},
		{"work-item", "update", "--id", item, "--body-file", "foo.json", "--yes"},
		{"dashboard", "add-widget", "--id", item, "--if-match", `"rev"`, "--yes"},
		{"dashboard", "add-widget", "--dashboard-id", item, "--if-match", `"rev"`, "--yes"},
	}
	for _, args := range cases {
		code, out, diag := invoke(t, c, args, nil)
		if code != 7 || out != "" || !strings.Contains(diag, `"operation_unavailable"`) {
			t.Fatalf("%v => code=%d out=%q diag=%q; want exit 7", args, code, out, diag)
		}
		for _, banned := range roBanned {
			if strings.Contains(diag, banned) {
				t.Fatalf("%v diagnostic leaked banned substring %q: %s", args, banned, diag)
			}
		}
	}
	if netCalls.Load() != 0 {
		t.Fatalf("read-only rejects made %d network requests, want 0", netCalls.Load())
	}
}

func TestLocalV1PolicyDiscovery(t *testing.T) {
	c := workItemCatalog(t)
	t.Setenv("PLANE_CLI_LOCAL", "rw")
	var listing struct {
		Data []struct {
			Path   []string        `json:"path"`
			Policy json.RawMessage `json:"policy"`
		} `json:"data"`
	}
	raw := localInvoke(t, c, []string{"commands", "--high-impact"}, 0)
	if json.Unmarshal([]byte(raw), &listing) != nil || len(listing.Data) != 44 {
		t.Fatal("incorrect high-impact set")
	}
	for _, entry := range listing.Data {
		var envelope struct {
			Data struct {
				Policy, Guardrails json.RawMessage
			} `json:"data"`
		}
		raw = localInvoke(t, c, append([]string{"schema"}, entry.Path...), 0)
		if json.Unmarshal([]byte(raw), &envelope) != nil || string(envelope.Data.Policy) != string(entry.Policy) || string(envelope.Data.Guardrails) != string(entry.Policy) {
			t.Fatal(entry.Path)
		}
	}
	raw = localInvoke(t, c, strings.Fields("commands work-item --search BULK --side-effect destructive"), 0)
	if !strings.Contains(raw, "bulk-delete") || strings.Contains(raw, "bulk-copy") {
		t.Fatal(raw)
	}
	for _, args := range []string{"state create --help", "label update --help", "work-item update --help", "commands --help"} {
		code, out, diag := invoke(t, c, strings.Fields(args), nil)
		if code != 0 || diag != "" || strings.Contains(out, "本机只读模式") || strings.Contains(out, "--group backlog") || strings.Contains(out, "--external-source external_id") {
			t.Fatal(args, out, diag)
		}
	}
}

func TestLocalV1CustomPaginationAndFilters(t *testing.T) {
	id3 := "33333333-3333-4333-8333-333333333333"
	id4 := "44444444-4444-4444-8444-444444444444"
	var lastQuery string
	var searchQueries []string
	var notifQueries []string
	var notifBareMode atomic.Bool
	var allCalls atomic.Int32

	c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
		allCalls.Add(1)
		switch {
		case r.URL.Path == items:
			lastQuery = r.URL.RawQuery
			fmt.Fprint(w, lastPage)
		case r.URL.Path == projectPath+"epics/",
			r.URL.Path == projectPath+"workflows/"+id3+"/change-history/",
			r.URL.Path == "/api/v1/public/anchor/demo-anchor/view/issues/":
			if r.URL.Query().Get("cursor") == "p2" {
				fmt.Fprintf(w, `{"results":[{"id":"%s","project_id":"%s","name":"p2"}],"next_page_results":false,"next_cursor":"p3"}`, id3, approved)
				return
			}
			fmt.Fprintf(w, `{"results":[{"id":"%s","project_id":"%s","name":"p1"}],"next_page_results":true,"next_cursor":"p2"}`, item, approved)
		case r.URL.Path == "/api/v1/workspaces/demo/search/results/":
			searchQueries = append(searchQueries, r.URL.RawQuery)
			if r.URL.Query().Get("q") == "" {
				t.Errorf("search results missing wire key q: %s", r.URL.RawQuery)
			}
			if r.URL.Query().Get("cursor") == "p2" {
				fmt.Fprintf(w, `{"results":[{"id":"%s","project_id":"%s"}],"next_page_results":false,"next_cursor":"p3"}`, id3, approved)
				return
			}
			fmt.Fprintf(w, `{"results":[{"id":"%s","project_id":"%s"}],"next_page_results":true,"next_cursor":"p2"}`, item, approved)
		case r.URL.Path == "/api/v1/workspaces/demo/users/notifications/":
			notifQueries = append(notifQueries, r.URL.RawQuery)
			if notifBareMode.Load() || r.URL.RawQuery == "" {
				fmt.Fprintf(w, `[{"id":"%s","title":"通知"}]`, item)
				return
			}
			if r.URL.Query().Get("cursor") == "50:1:0" {
				fmt.Fprintf(w, `{"results":[{"id":"%s","title":"通知2"}],"next_page_results":false,"next_cursor":"50:2:0"}`, id3)
				return
			}
			fmt.Fprintf(w, `{"results":[{"id":"%s","title":"通知1"}],"next_page_results":true,"next_cursor":"50:1:0"}`, item)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	// All 5 AllowAll custom endpoints succeed with --all --max-pages 2 in read-only mode (no --yes).
	for _, args := range [][]string{
		{"epic", "list", "--all", "--max-pages", "2"},
		{"workflow", "list-change-history", "--id", id3, "--all", "--max-pages", "2"},
		{"search", "results", "--search", "bug", "--all", "--max-pages", "2"},
		{"published-view", "list-items", "--anchor", "demo-anchor", "--all", "--max-pages", "2"},
		{"notification", "list", "--all", "--max-pages", "2"},
	} {
		out := localInvoke(t, c, args, 0)
		if !strings.Contains(out, `"pages":2`) || !strings.Contains(out, `"complete":true`) {
			t.Fatalf("%v missing 2-page aggregation: %s", args, out)
		}
	}
	if len(searchQueries) != 2 || searchQueries[0] != "q=bug" || !strings.Contains(searchQueries[1], "q=bug") || !strings.Contains(searchQueries[1], "cursor=p2") {
		t.Fatalf("unexpected search results queries: %v", searchQueries)
	}
	if len(notifQueries) != 2 || !strings.Contains(notifQueries[0], "cursor=50%3A0%3A0") || !strings.Contains(notifQueries[0], "per_page=50") {
		t.Fatalf("unexpected notification --all queries: %v", notifQueries)
	}

	// Notification list dual-shape checks.
	notifQueries = nil
	out := localInvoke(t, c, []string{"notification", "list"}, 0)
	if !strings.Contains(out, "通知") || notifQueries[0] != "" {
		t.Fatalf("bare notification list failed: %s %v", out, notifQueries)
	}
	localInvoke(t, c, []string{"notification", "list", "--per-page", "20"}, 0)
	if !strings.Contains(notifQueries[1], "cursor=20%3A0%3A0") || !strings.Contains(notifQueries[1], "per_page=20") {
		t.Fatalf("notification --per-page failed to pair cursor: %v", notifQueries[1])
	}
	localInvoke(t, c, []string{"notification", "list", "--cursor", "invalid"}, 2)
	localInvoke(t, c, []string{"notification", "list", "--cursor", "50:1:0", "--per-page", "20"}, 2)

	// Verify cursor vs --per-page conflict blocking across N:offset:limit v1 endpoints (both read-only & controlled, live & dry-run, 0 HTTP calls),
	// matching acceptance, and opaque-cursor exclusion for search results.
	for _, localModeVal := range []string{"1", "rw"} {
		t.Setenv("PLANE_CLI_LOCAL", localModeVal)
		before := allCalls.Load()
		for _, conflictArgs := range [][]string{
			{"work-item", "list", "--cursor", "50:1:0", "--per-page", "20"},
			{"work-item", "list", "--cursor", "50:1:0", "--per-page", "20", "--dry-run"},
			{"epic", "list", "--cursor", "50:1:0", "--per-page", "20"},
			{"epic", "list", "--cursor", "50:1:0", "--per-page", "20", "--dry-run"},
			{"workflow", "list-change-history", "--id", id3, "--cursor", "50:1:0", "--per-page", "20"},
			{"published-view", "list-items", "--anchor", "demo-anchor", "--cursor", "50:1:0", "--per-page", "20"},
			{"notification", "list", "--cursor", "50:1:0", "--per-page", "20"},
			{"notification", "list", "--cursor", "50:1:0", "--per-page", "20", "--dry-run"},
		} {
			localInvoke(t, c, conflictArgs, 2)
		}
		if allCalls.Load() != before {
			t.Fatalf("mode=%s cursor conflict made %d network requests, want 0", localModeVal, allCalls.Load()-before)
		}
		for _, matchArgs := range [][]string{
			{"work-item", "list", "--cursor", "50:1:0", "--per-page", "50"},
			{"epic", "list", "--cursor", "50:1:0", "--per-page", "50"},
			{"workflow", "list-change-history", "--id", id3, "--cursor", "50:1:0", "--per-page", "50"},
			{"published-view", "list-items", "--anchor", "demo-anchor", "--cursor", "50:1:0", "--per-page", "50"},
			{"notification", "list", "--cursor", "50:1:0", "--per-page", "50"},
			{"search", "results", "--search", "bug", "--cursor", "50:1:0", "--per-page", "20"},
		} {
			localInvoke(t, c, matchArgs, 0)
		}
	}
	t.Setenv("PLANE_CLI_LOCAL", "1")

	notifBareMode.Store(true)
	localInvoke(t, c, []string{"notification", "list", "--all", "--max-pages", "2"}, 5)

	// work-item list defaults --scope to project, rejects workspace, validates -in and filters.
	localInvoke(t, c, []string{
		"work-item", "list",
		"--blocked-by-in", item + "," + id3,
		"--blocking-in", id3,
		"--relates-to-in", item,
		"--parent-id-in", id3,
		"--workflow-id-in", id4,
		"--state", id3,
		"--priority", "high",
		"--assignee", item,
		"--label", id4,
	}, 0)
	for _, wantParam := range []string{
		"blocked_by__in=" + item + "%2C" + id3,
		"blocking__in=" + id3,
		"relates_to__in=" + item,
		"parent_id__in=" + id3,
		"workflow_id__in=" + id4,
		"state=" + id3,
		"priority=high",
		"assignee=" + item,
		"label=" + id4,
	} {
		if !strings.Contains(lastQuery, wantParam) {
			t.Fatalf("work-item list query missing %q: %s", wantParam, lastQuery)
		}
	}
	for _, bad := range []string{
		"work-item list --scope workspace",
		"work-item list --blocked-by-in not-a-uuid",
		"work-item list --state not-a-uuid",
		"work-item list --priority critical",
	} {
		localInvoke(t, c, strings.Fields(bad), 2)
	}
}

func TestLocalV1BulkPartialFailure(t *testing.T) {
	id3 := "33333333-3333-4333-8333-333333333333"
	var mode atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/bulk-copy/"):
			if mode.Load() == 1 {
				fmt.Fprint(w, `{"ok":true}`)
				return
			}
			fmt.Fprintf(w, `{"created":[{"source_id":"%s","new_issue_id":"%s","sequence_id":7}],"failed":[{"issue_id":"%s","reason":"forbidden"},{"issue_id":"%s","reason":"raw internal error"}]}`, item, id3, item, id3)
		case strings.HasSuffix(r.URL.Path, "/bulk-transfer/"):
			if mode.Load() == 1 {
				fmt.Fprint(w, `{"ok":true}`)
				return
			}
			fmt.Fprintf(w, `{"transferred":1,"failed":[{"issue_id":"%s","reason":"parent_not_transferred"}]}`, id3)
		case strings.HasSuffix(r.URL.Path, "/bulk-edit/"):
			if mode.Load() == 1 {
				fmt.Fprint(w, `{"ok":true}`)
				return
			}
			fmt.Fprintf(w, `{"updated":2,"failed":[{"issue_id":"%s","reason":"update_failed"}]}`, id3)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)

	cfgDir := filepath.Join(privateTempDir(t), "bulk-cfg")
	t.Setenv("PLANE_CLI_LOCAL", "rw")
	t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)
	localInvoke(t, c, []string{"profile", "set", "rw-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

	tmp := privateTempDir(t)
	copyFile := filepath.Join(tmp, "copy.json")
	xferFile := filepath.Join(tmp, "xfer.json")
	editFile := filepath.Join(tmp, "edit.json")
	_ = os.WriteFile(copyFile, []byte(`{"issue_ids":["`+item+`","`+id3+`"]}`), 0o600)
	_ = os.WriteFile(xferFile, []byte(`{"issue_ids":["`+item+`","`+id3+`"],"target_project_id":"`+id3+`"}`), 0o600)
	_ = os.WriteFile(editFile, []byte(`{"issue_ids":["`+item+`","`+id3+`"],"fields":{"priority":"high"}}`), 0o600)

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"work-item", "bulk-copy", "--body-file", copyFile, "--yes", "--allow-high-impact"}, `"reason":"unknown"`},
		{[]string{"work-item", "bulk-transfer", "--body-file", xferFile, "--yes", "--allow-high-impact"}, `"transferred":1`},
		{[]string{"work-item", "bulk-edit", "--body-file", editFile, "--yes", "--allow-high-impact"}, `"updated":2`},
	} {
		code, out, diag := invoke(t, c, tc.args, nil)
		if code != 6 || !strings.Contains(out, `"status":"partial"`) || !strings.Contains(out, tc.want) || strings.Contains(out, "raw internal error") || !strings.Contains(diag, `"code":"partial_failure"`) || !strings.Contains(diag, `"recovery":"`) {
			t.Fatalf("%v => code=%d out=%s diag=%s", tc.args, code, out, diag)
		}
	}

	auditRaw, err := os.ReadFile(filepath.Join(cfgDir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(auditRaw), `"outcome":"partial"`) != 3 || strings.Contains(string(auditRaw), `"outcome":"completed"`) {
		t.Fatalf("unexpected bulk partial audit: %s", auditRaw)
	}

	mode.Store(1)
	for _, args := range [][]string{
		{"work-item", "bulk-copy", "--body-file", copyFile, "--yes", "--allow-high-impact"},
		{"work-item", "bulk-transfer", "--body-file", xferFile, "--yes", "--allow-high-impact"},
		{"work-item", "bulk-edit", "--body-file", editFile, "--yes", "--allow-high-impact"},
	} {
		code, _, diag := invoke(t, c, args, nil)
		if code != 5 || !strings.Contains(diag, `"outcome_unknown":true`) {
			t.Fatalf("malformed bulk %v => code=%d diag=%s", args, code, diag)
		}
	}
}

func TestLocalV1ShortcutsAndBodyEquivalence(t *testing.T) {
	id3 := "33333333-3333-4333-8333-333333333333"
	id4 := "44444444-4444-4444-8444-444444444444"
	var bodies []map[string]any
	var epicPatchCalls atomic.Int32
	var epicPatchStatus atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Errorf("invalid body json: %v", err)
			}
			bodies = append(bodies, obj)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/relations/"):
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `[{"id":"%s"}]`, id3)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/relations/remove/"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/milestone/"),
			strings.HasSuffix(r.URL.Path, "/cycle-issues/"),
			strings.HasSuffix(r.URL.Path, "/transfer-issues/"),
			strings.HasSuffix(r.URL.Path, "/module-issues/"):
			fmt.Fprint(w, `{"ok":true}`)
		case r.Method == "PATCH" && strings.Contains(r.URL.Path, "/epics/"):
			epicPatchCalls.Add(1)
			if epicPatchStatus.Load() == http.StatusOK {
				fmt.Fprintf(w, `{"id":"%s","project":"%s"}`, id3, approved)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "POST":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"id":"%s","project":"%s"}`, id3, approved)
		case r.Method == "PATCH" || r.Method == "PUT":
			fmt.Fprintf(w, `{"id":"%s","project":"%s"}`, item, approved)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)

	cfgDir := filepath.Join(privateTempDir(t), "shortcut-cfg")
	t.Setenv("PLANE_CLI_LOCAL", "rw")
	t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)
	localInvoke(t, c, []string{"profile", "set", "rw-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

	tmp := privateTempDir(t)
	wiFile := filepath.Join(tmp, "wi.json")
	wiJSON := map[string]any{
		"name":             "快捷创建",
		"priority":         "high",
		"state":            id3,
		"type_id":          id4,
		"assignees":        []string{item, id3},
		"labels":           []string{id4},
		"start_date":       "2026-12-01",
		"target_date":      "2026-12-17",
		"parent":           item,
		"estimate_point":   id3,
		"external_id":      "ext-1",
		"external_source":  "jira",
		"description_html": "<p>第一行</p><p>第二行 &amp; &lt;x&gt;</p>",
		"is_draft":         false,
	}
	rawWi, _ := json.Marshal(wiJSON)
	_ = os.WriteFile(wiFile, rawWi, 0o600)

	localInvoke(t, c, []string{
		"work-item", "create",
		"--name", "快捷创建",
		"--priority", "high",
		"--state", id3,
		"--type-id", id4,
		"--assignees", item + "," + id3,
		"--labels", id4,
		"--start-date", "2026-12-01",
		"--target-date", "2026-12-17",
		"--parent", item,
		"--estimate-point", id3,
		"--external-id", "ext-1",
		"--external-source", "jira",
		"--description", "第一行\n第二行 & <x>",
		"--is-draft=false",
		"--yes",
	}, 0)
	localInvoke(t, c, []string{"work-item", "create", "--body-file", wiFile, "--yes"}, 0)
	if len(bodies) != 2 || !reflect.DeepEqual(bodies[0], bodies[1]) {
		t.Fatalf("shortcut vs body-file mismatch: %#v", bodies)
	}

	// Update: legacy type migrates to type_id, read-only fields & --is-draft rejected.
	legacyFile := filepath.Join(tmp, "legacy.json")
	_ = os.WriteFile(legacyFile, []byte(`{"type":"`+id4+`"}`), 0o600)
	localInvoke(t, c, []string{"work-item", "update", "--id", item, "--body-file", legacyFile, "--yes"}, 0)
	if last := bodies[len(bodies)-1]; last["type_id"] != id4 || last["type"] != nil {
		t.Fatalf("legacy type migration failed: %#v", last)
	}
	conflictTypeFile := filepath.Join(tmp, "conflict-type.json")
	_ = os.WriteFile(conflictTypeFile, []byte(`{"type":"`+id4+`","type_id":"`+id3+`"}`), 0o600)
	localInvoke(t, c, []string{"work-item", "update", "--id", item, "--body-file", conflictTypeFile, "--yes"}, 2)
	for _, roField := range []string{"created_by", "deleted_at", "archived_at", "completed_at", "last_activity_at", "sequence_id", "sort_order", "description_stripped", "is_draft"} {
		roFile := filepath.Join(tmp, roField+".json")
		_ = os.WriteFile(roFile, []byte(`{"`+roField+`":"x"}`), 0o600)
		localInvoke(t, c, []string{"work-item", "update", "--id", item, "--body-file", roFile, "--yes"}, 2)
	}
	localInvoke(t, c, []string{"work-item", "update", "--id", item, "--is-draft", "--yes"}, 2)

	// Comment, worklog, cycle, module, milestone, relation, sticky shortcuts.
	bodies = nil
	wlFile := filepath.Join(tmp, "wl.json")
	_ = os.WriteFile(wlFile, []byte(`{"duration_minutes":30,"date":"2026-12-17","description":"调研"}`), 0o600)
	localInvoke(t, c, []string{"worklog", "create", "--work-item", item, "--duration-minutes", "30", "--date", "2026-12-17", "--description", "调研", "--yes"}, 0)
	localInvoke(t, c, []string{"worklog", "create", "--work-item", item, "--body-file", wlFile, "--yes"}, 0)
	if len(bodies) != 2 || !reflect.DeepEqual(bodies[0], bodies[1]) {
		t.Fatalf("worklog shortcut vs body-file mismatch: %#v", bodies)
	}

	for _, args := range [][]string{
		{"work-item-comment", "create", "--work-item", item, "--comment", "a\nb & <c>", "--yes"},
		{"cycle", "create", "--name", "C1", "--start-date", "2026-12-01", "--end-date", "2026-12-15", "--owned-by", item, "--timezone", "UTC", "--yes"},
		{"cycle", "add-work-items", "--id", item, "--issues", item + "," + id3, "--yes"},
		{"cycle", "transfer-work-items", "--id", item, "--new-cycle-id", id3, "--yes", "--allow-high-impact"},
		{"module", "create", "--name", "M1", "--status", "planned", "--lead", item, "--members", item + "," + id3, "--yes"},
		{"module", "add-work-items", "--id", item, "--issues", item, "--yes"},
		{"milestone", "create", "--title", "MS1", "--target-date", "2026-12-30", "--yes"},
		{"work-item", "set-milestone", "--work-item", item, "--milestone-id", id3, "--yes"},
		{"work-item-relation", "create", "--work-item", item, "--relation-type", "blocking", "--issues", id3, "--yes"},
		{"work-item-relation", "remove", "--work-item", item, "--related-issue", id3, "--yes"},
		{"sticky", "create", "--name", "S1", "--description", "note\n2", "--yes"},
	} {
		localInvoke(t, c, args, 0)
	}

	// Mutual exclusion runs before opening --body-file; empty CSV & invalid dates exit 2.
	for _, bad := range [][]string{
		{"work-item", "create", "--body-file", filepath.Join(tmp, "missing-file.json"), "--name", "x", "--yes"},
		{"work-item", "create", "--description", "a", "--description-html", "<p>a</p>", "--name", "x", "--yes"},
		{"work-item-comment", "create", "--work-item", item, "--comment", "a", "--comment-html", "<p>a</p>", "--yes"},
		{"work-item", "create", "--name", "x", "--assignees", "", "--yes"},
		{"work-item", "create", "--name", "x", "--labels", "", "--yes"},
		{"work-item", "create", "--name", "x", "--start-date", "2026-02-30", "--yes"},
		{"work-item", "create", "--name", "x", "--start-date", "2026-12-20", "--target-date", "2026-12-10", "--yes"},
	} {
		code, _, diag := invoke(t, c, bad, nil)
		if code != 2 || !strings.Contains(diag, `"recovery":"`) {
			t.Fatalf("%v => code=%d diag=%s", bad, code, diag)
		}
	}

	// Body schema precision checks for worklog, epic, recurrence, automation, and issue-property.
	writeJSON := func(name, content string) string {
		p := filepath.Join(tmp, name)
		_ = os.WriteFile(p, []byte(content), 0o600)
		return p
	}
	localInvoke(t, c, []string{"worklog", "create", "--work-item", item, "--duration-minutes", "15", "--date", "2026-12-17", "--description", "", "--yes"}, 0)
	localInvoke(t, c, []string{"epic", "create", "--body-file", writeJSON("epic-ok.json", `{"name":"EpicA","description_json":{"type":"doc"},"state_id":"`+id3+`","parent_id":"`+id4+`"}`), "--yes"}, 0)

	// Verify epic update contract (204 void): schema accuracy, 204 success + audit completed + single PATCH, and unexpected 200 rejected with exit 5.
	epicSchema := localInvoke(t, c, []string{"schema", "epic", "update"}, 0)
	if !strings.Contains(epicSchema, `"accepted_statuses":[204]`) || !strings.Contains(epicSchema, `"response_shape":"void"`) {
		t.Fatalf("unexpected epic update schema: %s", epicSchema)
	}
	localInvoke(t, c, []string{"epic", "update", "--id", id3, "--body-file", writeJSON("epic-upd-ok.json", `{"description_json":{"type":"doc"}}`), "--yes"}, 0)
	if epicPatchCalls.Load() != 1 {
		t.Fatalf("expected 1 epic PATCH call, got %d", epicPatchCalls.Load())
	}
	epicAudit, err := os.ReadFile(filepath.Join(cfgDir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(epicAudit), `"command":"epic update"`) || !strings.Contains(string(epicAudit), `"outcome":"completed"`) || !strings.Contains(string(epicAudit), `"http_status":204`) {
		t.Fatalf("expected completed 204 audit for epic update: %s", epicAudit)
	}
	epicPatchStatus.Store(http.StatusOK)
	code, _, diag := invoke(t, c, []string{"epic", "update", "--id", id3, "--body-file", writeJSON("epic-upd-200.json", `{"name":"EpicBad200"}`), "--yes"}, nil)
	if code != 5 || !strings.Contains(diag, `"invalid_response"`) || !strings.Contains(diag, `"outcome_unknown":true`) {
		t.Fatalf("expected unexpected 200 on epic update to exit 5, got code=%d diag=%s", code, diag)
	}
	localInvoke(t, c, []string{"recurrence", "set", "--work-item", item, "--body-file", writeJSON("rec-ok.json", `{"enabled":true,"paused":true,"interval":1,"frequency":"weekly"}`), "--yes"}, 0)
	localInvoke(t, c, []string{"automation", "create", "--body-file", writeJSON("auto-ok1.json", `{"name":"A1","trigger":{"state_id":"`+id3+`"},"actions":[{"type":"add_label","label_id":"`+id4+`"}]}`), "--yes", "--allow-high-impact"}, 0)
	localInvoke(t, c, []string{"automation", "create", "--body-file", writeJSON("auto-ok2.json", `{"name":"A2","trigger":{"type":"issue_created"},"actions":[{"type":"notify_assignees"}]}`), "--yes", "--allow-high-impact"}, 0)
	for _, tc := range []struct {
		args []string
	}{
		{[]string{"worklog", "create", "--work-item", item, "--body-file", writeJSON("wl-null.json", `{"duration_minutes":10,"date":"2026-12-17","description":null}`), "--yes"}},
		{[]string{"epic", "create", "--body-file", writeJSON("epic-desc.json", `{"name":"EpicBad","description":"text"}`), "--yes"}},
		{[]string{"epic", "create", "--body-file", writeJSON("epic-pv.json", `{"name":"EpicBadPV","issue_property_values":{}}`), "--yes"}},
		{[]string{"recurrence", "set", "--work-item", item, "--body-file", writeJSON("rec-false.json", `{"enabled":false,"interval":1,"frequency":"weekly"}`), "--yes"}},
		{[]string{"automation", "create", "--body-file", writeJSON("auto-empty.json", `{"name":"A3","trigger":{},"actions":[{"type":"notify_assignees"}]}`), "--yes", "--allow-high-impact"}},
		{[]string{"automation", "create", "--body-file", writeJSON("auto-ev-state.json", `{"name":"A4","trigger":{"type":"issue_created","state_id":"`+id3+`"},"actions":[{"type":"notify_assignees"}]}`), "--yes", "--allow-high-impact"}},
		{[]string{"issue-property", "update", "--id", id3, "--body-file", writeJSON("ip-immutable.json", `{"property_type":"text"}`), "--yes"}},
	} {
		localInvoke(t, c, tc.args, 2)
	}
}

func TestLocalV1ProfileDoctorAndProdTransport(t *testing.T) {
	id3 := "33333333-3333-4333-8333-333333333333"
	var memberMode atomic.Int32
	var onlineCalls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		onlineCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/users/me/":
			if memberMode.Load() == 3 {
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"error":"invalid token"}`)
				return
			}
			fmt.Fprintf(w, `{"id":"%s","is_active":true}`, id3)
		case "/api/v1/workspaces/demo/projects/" + approved + "/":
			switch memberMode.Load() {
			case 1:
				fmt.Fprintf(w, `{"id":"%s"}`, approved)
			case 2:
				fmt.Fprintf(w, `{"id":"%s","is_member":false}`, approved)
			default:
				fmt.Fprintf(w, `{"id":"%s","is_member":true,"member_role":20}`, approved)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)

	home := privateTempDir(t)
	cfgDir := filepath.Join(privateTempDir(t), "doc-cfg")
	t.Setenv("HOME", home)
	t.Setenv("PLANE_CLI_LOCAL", "1")
	t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)

	// Readonly profile set still blocks controlled-write with exit 7 at runtime despite trimmed schema.
	localInvoke(t, c, []string{"profile", "set", "bad-rw", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write"}, 7)

	// Prod transport rules.
	code, _, diag := invoke(t, c, []string{"profile", "set", "bad-prod", "--environment", "prod", "--allow-prod", "--base-url", "http://192.0.2.10:8000", "--workspace", "demo", "--project", approved, "--role", "qa"}, nil)
	if code != 1 || !strings.Contains(diag, "ssh -N -L 127.0.0.1:18080") {
		t.Fatalf("expected prod HTTP rejection with SSH recovery, got %d %s", code, diag)
	}
	localInvoke(t, c, []string{"profile", "set", "good-https", "--environment", "prod", "--allow-prod", "--base-url", "https://plane.example.com", "--workspace", "demo", "--project", approved, "--role", "qa"}, 0)
	localInvoke(t, c, []string{"profile", "set", "good-dev", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--default"}, 0)

	// Offline doctor: 0 HTTP calls, no key echo, missing skill warns (exit 0).
	out := localInvoke(t, c, []string{"profile", "doctor"}, 0)
	if onlineCalls.Load() != 0 || strings.Contains(out, canary) || !strings.Contains(out, `"skill_missing"`) {
		t.Fatalf("unexpected offline doctor: calls=%d out=%s", onlineCalls.Load(), out)
	}

	// Matching installed skill passes; drifted commit warns.
	homeSkills := filepath.Join(home, ".agents", "skills")
	commitA := "0123456789abcdef0123456789abcdef01234567"
	commitB := "fedcba9876543210fedcba9876543210fedcba98"
	code, out, diag = invokeWithBuild(t, c, []string{"skill", "install", "--skills-dir", homeSkills, "--yes"}, nil, Build{Version: "dev", Commit: commitA})
	if code != 0 || diag != "" || !strings.Contains(out, `"action":"installed"`) {
		t.Fatalf("skill install for doctor failed: %d %s %s", code, out, diag)
	}
	code, out, diag = invokeWithBuild(t, c, []string{"profile", "doctor"}, nil, Build{Version: "dev", Commit: commitA})
	if code != 0 || diag != "" || !strings.Contains(out, `"installed":1`) || strings.Contains(out, `"skill_drift"`) {
		t.Fatalf("expected matched skill manifest, got %d %s %s", code, out, diag)
	}
	code, out, _ = invokeWithBuild(t, c, []string{"profile", "doctor"}, nil, Build{Version: "dev", Commit: commitB})
	if code != 0 || !strings.Contains(out, `"skill_drift"`) {
		t.Fatalf("expected skill_drift warn, got %d %s", code, out)
	}

	// Table output works cleanly.
	code, out, diag = invoke(t, c, []string{"profile", "doctor", "--output", "table"}, nil)
	if code != 0 || diag != "" || !strings.Contains(out, "ID\tSTATUS\tCODE\tMESSAGE\tRECOVERY") {
		t.Fatalf("doctor table failed: %d %s %s", code, out, diag)
	}
	localInvoke(t, c, []string{"profile", "doctor", "--online", "--offline"}, 2)

	// Online doctor scenarios.
	out = localInvoke(t, c, []string{"profile", "doctor", "--online"}, 0)
	if onlineCalls.Load() != 2 || !strings.Contains(out, `"membership":"active"`) {
		t.Fatalf("online doctor failed: calls=%d out=%s", onlineCalls.Load(), out)
	}
	memberMode.Store(1)
	out = localInvoke(t, c, []string{"profile", "doctor", "--online"}, 0)
	if !strings.Contains(out, `"membership_unknown"`) {
		t.Fatalf("expected membership_unknown warn: %s", out)
	}
	memberMode.Store(2)
	localInvoke(t, c, []string{"profile", "doctor", "--online"}, 3)
	memberMode.Store(3)
	localInvoke(t, c, []string{"profile", "doctor", "--online"}, 3)

	// Missing key returns exit 3 with diagnostics and makes 0 online calls.
	onlineCalls.Store(0)
	t.Setenv("PLANE_CLI_API_KEY", "")
	code, _, diag = invoke(t, c, []string{"profile", "doctor", "--online"}, nil)
	if code != 3 || onlineCalls.Load() != 0 || !strings.Contains(diag, `"diagnostics":`) {
		t.Fatalf("missing key doctor failed: code=%d calls=%d diag=%s", code, onlineCalls.Load(), diag)
	}

	// Connection refused distinguishes dev :8000 vs prod tunnel in recovery.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()
	t.Setenv("PLANE_CLI_API_KEY", canary)
	localInvoke(t, c, []string{"profile", "set", "dead-dev", "--base-url", "http://" + closedAddr, "--workspace", "demo", "--project", approved, "--role", "pm"}, 0)
	localInvoke(t, c, []string{"profile", "set", "dead-prod", "--environment", "prod", "--allow-prod", "--base-url", "http://" + closedAddr, "--workspace", "demo", "--project", approved, "--role", "pm"}, 0)
	code, _, diag = invoke(t, c, []string{"profile", "doctor", "dead-dev", "--online"}, nil)
	if code != 4 || !strings.Contains(diag, ":8000") {
		t.Fatalf("dead-dev recovery mismatch: %d %s", code, diag)
	}
	code, _, diag = invoke(t, c, []string{"profile", "doctor", "dead-prod", "--online"}, nil)
	if code != 4 || !strings.Contains(diag, "SSH") {
		t.Fatalf("dead-prod recovery mismatch: %d %s", code, diag)
	}
}

func TestLocalV1RecoveryAndTables(t *testing.T) {
	id3 := "33333333-3333-4333-8333-333333333333"
	var errMode atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, items):
			switch errMode.Load() {
			case 0:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"code":"workflow_transition_not_allowed","detail":"ignored prose"}`)
			case 1:
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `<html>secret</html>`)
			default:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"code":"unknown_custom_code"}`)
			}
		case strings.Contains(r.URL.Path, "/wiki/"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
		case r.URL.Path == "/api/v1/workspaces/demo/work-items/search/":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"issues":[{"id":"%s","sequence_id":7,"name":"搜索项","project__identifier":"DEMO","project_id":"%s"}]}`, item, approved)
		case strings.HasSuffix(r.URL.Path, "/relations/"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"blocking":[{"issue_id":"%s","project_id":"%s"}]}`, id3, approved)
		case strings.HasSuffix(r.URL.Path, "/attachments/"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"results":[{"id":"%s","project_id":"%s","attributes":{"name":"spec.pdf","size":1024},"created_at":"2026-12-17T00:00:00Z"}],"next_page_results":false}`, item, approved)
		case strings.HasSuffix(r.URL.Path, "/issue-time-logs/"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `[{"id":"%s","date":"2026-12-17","duration_minutes":45,"description":"编码"}]`, item)
		case r.URL.Path == "/api/v1/workspaces/demo/users/notifications/":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("cursor") == "50:1:0" {
				fmt.Fprintf(w, `{"results":[{"id":"%s","title":"通知B","read_at":null,"created_at":"2026-12-17T00:00:00Z"}],"next_page_results":false,"next_cursor":"50:2:0"}`, id3)
				return
			}
			if r.URL.Query().Get("per_page") != "" {
				fmt.Fprintf(w, `{"results":[{"id":"%s","title":"通知A","read_at":null,"created_at":"2026-12-17T00:00:00Z"}],"next_page_results":true,"next_cursor":"50:1:0"}`, item)
				return
			}
			fmt.Fprintf(w, `[{"id":"%s","title":"通知A","read_at":null,"created_at":"2026-12-17T00:00:00Z"}]`, item)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)

	cfgDir := filepath.Join(privateTempDir(t), "tbl-cfg")
	t.Setenv("PLANE_CLI_LOCAL", "rw")
	t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)
	localInvoke(t, c, []string{"profile", "set", "rw-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

	// Bounded safe local problem code & HTML/unknown filtering.
	code, _, diag := invoke(t, c, []string{"work-item", "update", "--id", item, "--name", "x", "--yes"}, nil)
	if code != 5 || !strings.Contains(diag, `"upstream_code":"workflow_transition_not_allowed"`) || !strings.Contains(diag, "workflow list-transitions") {
		t.Fatalf("expected workflow transition recovery: %d %s", code, diag)
	}
	for _, m := range []int32{1, 2} {
		errMode.Store(m)
		code, _, diag = invoke(t, c, []string{"work-item", "update", "--id", item, "--name", "x", "--yes"}, nil)
		if code != 5 || strings.Contains(diag, "upstream_code") || strings.Contains(diag, "secret") {
			t.Fatalf("expected dropped unsafe upstream code: mode=%d %d %s", m, code, diag)
		}
	}

	// Wiki 404 recovery.
	code, _, diag = invoke(t, c, []string{"wiki", "list-pages"}, nil)
	if code != 5 || !strings.Contains(diag, "Wiki") {
		t.Fatalf("expected Wiki recovery: %d %s", code, diag)
	}

	// Table outputs for core & custom read commands + profile list.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"work-item", "search", "--project-id", approved, "--workspace-search", "false", "--search", "x", "--limit", "5", "--output", "table"}, "搜索项"},
		{[]string{"work-item-relation", "list", "--work-item", item, "--output", "table"}, "blocking\t" + id3},
		{[]string{"attachment", "list", "--work-item", item, "--output", "table"}, "spec.pdf\t1024"},
		{[]string{"worklog", "list", "--work-item", item, "--output", "table"}, "2026-12-17\t45\t编码"},
		{[]string{"notification", "list", "--output", "table"}, "通知A"},
		{[]string{"notification", "list", "--all", "--max-pages", "2", "--output", "table"}, "通知B"},
		{[]string{"profile", "list", "--output", "table"}, "rw-pm"},
	} {
		code, out, diag := invoke(t, c, tc.args, nil)
		if code != 0 || diag != "" || !strings.Contains(out, tc.want) {
			t.Fatalf("%v table failed: code=%d out=%s diag=%s", tc.args, code, out, diag)
		}
	}
}

func invokeWithBuild(t *testing.T, c spec.Catalog, args []string, stdin io.Reader, build Build) (int, string, string) {
	t.Helper()
	var out, errBuf strings.Builder
	code := run(t.Context(), args, Streams{In: stdin, Out: &out, Err: &errBuf}, build, c, nil)
	return code, out.String(), errBuf.String()
}
