package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

const (
	approved    = "11111111-1111-4111-8111-111111111111"
	item        = "22222222-2222-4222-8222-222222222222"
	projects    = "/api/v1/workspaces/demo/projects/"
	projectPath = projects + approved + "/"
	items       = projectPath + "work-items/"
	searchArgs  = "work-item search --project-id " + approved + " --workspace-search false --search 中文 --limit 5"
	sample      = `{"id":"` + item + `","name":"中文","sequence_id":23,"project_id":"` + approved + `"}`
	lastPage    = `{"results":[` + sample + `],"next_page_results":false,"next_cursor":"1:2:0"}`
	canary      = "synthetic-mock-only-key"
)

func localFixture(t *testing.T, handler http.HandlerFunc) spec.Catalog {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	t.Setenv("PLANE_CLI_LOCAL", "1")
	t.Setenv("PLANE_CLI_LOCAL_WORKSPACE", "demo")
	t.Setenv("PLANE_CLI_LOCAL_PROJECT", approved)
	t.Setenv("PLANE_CLI_LOCAL_BASE_URL", s.URL)
	t.Setenv("PLANE_CLI_API_KEY", canary)
	t.Setenv("PLANE_CLI_CONFIG_DIR", privateTempDir(t))
	return workItemCatalog(t)
}

func localInvoke(t *testing.T, c spec.Catalog, args []string, want int) string {
	t.Helper()
	code, out, diagnostic := invoke(t, c, args, nil)
	if code != want || strings.Contains(out+diagnostic, canary) {
		t.Fatalf("%v exit %d; expected %d; diagnostic %s", args, code, want, diagnostic)
	}
	if want == 0 {
		if diagnostic != "" || !json.Valid([]byte(out)) || !strings.Contains(out, `"status":"completed"`) {
			t.Fatalf("unexpected output %q %q", out, diagnostic)
		}
	} else if out != "" || !json.Valid([]byte(diagnostic)) || !strings.Contains(diagnostic, `"error"`) {
		t.Fatalf("unexpected failure output %q %q", out, diagnostic)
	}
	return out
}

func TestLocalV1Reads(t *testing.T) {
	for _, tt := range []struct{ args, path, query, body string }{
		{"project list", projects, "", `{"results":[{"id":"` + approved + `","name":"中文"}],"next_page_results":false}`},
		{"work-item list --scope project --per-page 1", items, "per_page=1", lastPage},
		{"work-item get --id " + item, items + item + "/", "", sample},
		{searchArgs, "/api/v1/workspaces/demo/work-items/search/", "limit=5&project_id=" + approved + "&search=" + url.QueryEscape("中文") + "&workspace_search=false", `{"issues":[` + sample + `]}`},
		{"work-item-comment list --work-item " + item, items + item + "/comments/", "", lastPage},
		{"cycle list", projectPath + "cycles/", "", lastPage},
		{"cycle list --cycle-view current", projectPath + "cycles/", "cycle_view=current", `[` + sample + `]`},
		{"module list", projectPath + "modules/", "", lastPage},
	} {
		t.Run(tt.args, func(t *testing.T) {
			var calls atomic.Int32
			c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.URL.Path != tt.path || r.URL.RawQuery != tt.query || r.Header.Get("X-Api-Key") != canary || r.ContentLength != 0 {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				fmt.Fprint(w, tt.body)
			})
			out := localInvoke(t, c, strings.Fields(tt.args), 0)
			if calls.Load() != 1 || !strings.Contains(out, "中文") || !strings.Contains(out, `"api_version":"v1"`) {
				t.Fatal(out)
			}
		})
	}
}

func TestLocalV1Denials(t *testing.T) {
	var calls atomic.Int32
	c := localFixture(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) })
	for _, d := range c.Commands {
		if !d.Local && d.SideEffect != "read" && d.SideEffect != "none" {
			localInvoke(t, c, append(append([]string{}, d.Path...), "--yes"), 7)
		}
	}
	for _, args := range []string{"auth login", "project-page list", "workspace-page list", "work-item advanced-search", "commands --api-version v2", "work-item list --api-version=v2 --help", "schema work-item create", "update check", "--profile dev-pm --role pm work-item create --yes", "--profile=dev-qa --role qa work-item-comment create --work-item " + item + " --yes"} {
		localInvoke(t, c, strings.Fields(args), 7)
	}
	for _, args := range []string{"project list --all", "module list --all --max-pages 11", "cycle list --cycle-view current --all --max-pages 2", "work-item list --scope workspace", "project list --fields id", "work-item get --id ABC-1", strings.Replace(searchArgs, approved, item, 1), strings.Replace(searchArgs, "false", "true", 1), strings.Replace(searchArgs, "5", "0", 1), "work-item search --search x"} {
		localInvoke(t, c, strings.Fields(args), 2)
	}
	blank := strings.Fields(searchArgs)
	blank[7] = "  "
	localInvoke(t, c, blank, 2)
	for _, args := range []string{"project list --base-url http://127.0.0.1:1", "project list --workspace other", "module list --project " + item} {
		localInvoke(t, c, strings.Fields(args), 1)
	}
	t.Setenv("PLANE_CLI_API_KEY", "")
	localInvoke(t, c, []string{"project", "list"}, 3)
	localInvoke(t, c, []string{"project", "list", "--dry-run"}, 0)
	t.Setenv("PLANE_CLI_LOCAL_BASE_URL", "https://plane.invalid")
	localInvoke(t, c, []string{"project", "list"}, 1)
	if calls.Load() != 0 {
		t.Fatal("blocked invocation reached mock")
	}
}

func TestLocalV1Discovery(t *testing.T) {
	c := localFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("offline command sent request") })
	for _, args := range []string{"commands", "schema work-item list", "schema commands", "schema work-item search"} {
		out := localInvoke(t, c, strings.Fields(args), 0)
		for _, denied := range []string{"v2", "advanced-search", "create", "auth-mode", "expand", "project-page"} {
			if strings.Contains(out, denied) {
				t.Fatalf("unexpected %s: %s", denied, out)
			}
		}
	}
	code, out, diagnostic := invoke(t, c, []string{"work-item", "list", "--help"}, nil)
	if code != 0 || diagnostic != "" || strings.Contains(out, "v2") || !strings.Contains(out, "v1") {
		t.Fatal(out, diagnostic)
	}
}

func TestLocalV1FinalRequest(t *testing.T) {
	r := config.Resolved{Connection: config.Connection{Workspace: "demo", Project: approved, BaseURL: "http://127.0.0.1:8000"}}
	root, group, list := &cobra.Command{Use: "plane-cli"}, &cobra.Command{Use: "project"}, &cobra.Command{Use: "list"}
	root.AddCommand(group)
	group.AddCommand(list)
	valid := r.BaseURL + projects
	if checkLocalRequest(list, r, "GET", valid, nil) != nil {
		t.Fatal("approved path rejected")
	}
	for _, target := range []string{valid + "?expand=members", valid + "extra/", r.BaseURL + "/api/v2/workspaces/demo/projects/", "https://plane.invalid" + projects} {
		if checkLocalRequest(list, r, "GET", target, nil) == nil {
			t.Error("unapproved final URL")
		}
	}
	if checkLocalRequest(list, r, "POST", valid, nil) == nil || checkLocalRequest(list, r, "GET", valid, []byte("{}")) == nil {
		t.Error("accepted write or body")
	}
}

func TestLocalV1Table(t *testing.T) {
	c := localFixture(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, lastPage) })
	code, out, diag := invoke(t, c, strings.Fields("work-item list --scope project --output table"), nil)
	if code != 0 || diag != "" || !strings.Contains(out, "中文") || !strings.Contains(out, "SEQUENCE_ID") {
		t.Fatal(code, out, diag)
	}
}

func TestLocalV1Pages(t *testing.T) {
	for _, tt := range []struct {
		name, second string
		code         int
	}{
		{"last", lastPage, 0},
		{"repeat", `{"results":[],"next_page_results":true,"next_cursor":"1:1:0"}`, 5},
		{"malformed", `{"results":null,"next_page_results":false}`, 5},
		{"cross-project", strings.Replace(lastPage, approved, item, 1), 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != items {
					t.Error(r.URL)
				}
				if calls.Add(1) == 1 {
					fmt.Fprint(w, `{"results":[`+sample+`],"next_page_results":true,"next_cursor":"1:1:0"}`)
					return
				}
				if r.URL.Query().Get("cursor") != "1:1:0" {
					t.Error(r.URL)
				}
				fmt.Fprint(w, tt.second)
			})
			out := localInvoke(t, c, strings.Fields("work-item list --scope project --all --max-pages 2"), tt.code)
			if calls.Load() != 2 || (tt.code == 0 && strings.Count(out, "中文") != 2) {
				t.Fatal(out)
			}
		})
	}
}

func TestLocalV1Errors(t *testing.T) {
	for _, tt := range []struct {
		status, code int
		body         string
	}{
		{401, 3, canary}, {403, 3, canary}, {404, 5, canary}, {429, 5, canary}, {503, 5, canary}, {302, 5, canary}, {200, 5, "not JSON"},
		{200, 5, `{"issues":[` + sample + `,` + strings.Replace(sample, approved, item, 1) + `]}`},
		{200, 5, `{"issues":[` + sample + `],"extra":"` + canary + `"}`},
		{200, 5, `{"issues":[` + sample + `],"extra":"synthetic-mock-only-\u006bey"}`},
		{200, 5, `{"results":[]}`}, {200, 5, `{"issues":null}`}, {200, 0, `{"issues":[]}`}, {0, 4, ""},
	} {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			var calls atomic.Int32
			c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tt.status == 0 {
					time.Sleep(150 * time.Millisecond)
					return
				}
				if tt.status == 302 {
					w.Header().Set("Location", "/not-allowed")
				}
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			})
			args := strings.Fields(searchArgs)
			if tt.status == 0 {
				args = append(args, "--request-timeout", "50ms")
			}
			localInvoke(t, c, args, tt.code)
			if calls.Load() != 1 {
				t.Fatal("unexpected retry or redirect")
			}
		})
	}
}

func TestLocalV1DailyProfileAndRole(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != projects || r.Header.Get("X-Api-Key") != canary {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"results":[{"id":"`+approved+`","name":"有数测试"}],"next_page_results":false}`)
	}))
	t.Cleanup(s.Close)

	t.Setenv("PLANE_CLI_LOCAL", "1")
	t.Setenv("PLANE_CLI_CONFIG_DIR", filepath.Join(privateTempDir(t), "haveshu-cfg"))
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)

	// Missing daily config fails closed with exit 1 and zero network calls.
	localInvoke(t, c, []string{"project", "list"}, 1)
	if calls.Load() != 0 {
		t.Fatal("missing config triggered HTTP request")
	}

	// Reject cloud host when saving profile, even with --allow-prod.
	localInvoke(t, c, []string{"profile", "set", "bad", "--base-url", "https://app.plane.so", "--workspace", "demo", "--project", approved, "--role", "pm"}, 1)
	localInvoke(t, c, []string{"profile", "set", "bad-cloud", "--environment", "prod", "--allow-prod", "--base-url", "https://app.plane.so", "--workspace", "demo", "--project", approved, "--role", "pm"}, 1)

	// Reject environment=prod without explicit --allow-prod, succeed with --allow-prod on self-hosted URL.
	localInvoke(t, c, []string{"profile", "set", "bad-prod", "--environment", "prod", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm"}, 1)
	prodOut := localInvoke(t, c, []string{"profile", "set", "prod-qa", "--environment", "prod", "--allow-prod", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "qa"}, 0)
	if !strings.Contains(prodOut, `"prod_approved":true`) {
		t.Fatalf("expected prod_approved=true in output: %s", prodOut)
	}
	localInvoke(t, c, []string{"--profile", "prod-qa", "--role", "qa", "project", "list"}, 0)
	if calls.Load() != 1 {
		t.Fatalf("expected 1 HTTP call from prod-qa, got %d", calls.Load())
	}
	calls.Store(0)

	// Reject v2 when saving profile.
	localInvoke(t, c, []string{"profile", "set", "bad", "--api-version", "v2", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm"}, 7)

	// Save valid dev read-only profile.
	out := localInvoke(t, c, []string{"profile", "set", "dev-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--default"}, 0)
	if !strings.Contains(out, `"credentials_in_file":false`) || strings.Contains(out, canary) {
		t.Fatalf("unexpected profile set output: %s", out)
	}

	// Profile list and show work without exposing secrets.
	listOut := localInvoke(t, c, []string{"profile", "list"}, 0)
	if !strings.Contains(listOut, `"dev-pm"`) || strings.Contains(listOut, canary) {
		t.Fatalf("unexpected profile list output: %s", listOut)
	}
	showOut := localInvoke(t, c, []string{"profile", "show"}, 0)
	if !strings.Contains(showOut, `"role":"pm"`) || !strings.Contains(showOut, `"api_key_present":true`) || strings.Contains(showOut, canary) {
		t.Fatalf("unexpected profile show output: %s", showOut)
	}

	// Same command works with default profile, and with --profile / --role before or after subcommand.
	for _, args := range [][]string{
		{"project", "list"},
		{"--profile", "dev-pm", "--role", "pm", "project", "list"},
		{"project", "list", "--profile", "dev-pm", "--role", "pm"},
	} {
		out := localInvoke(t, c, args, 0)
		if !strings.Contains(out, "有数测试") {
			t.Fatalf("%v failed: %s", args, out)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 HTTP calls, got %d", calls.Load())
	}

	// Wrong role, wrong workspace, wrong base-url send zero requests.
	for _, bad := range [][]string{
		{"--role", "qa", "project", "list"},
		{"project", "list", "--workspace", "other"},
		{"project", "list", "--base-url", "https://app.plane.so"},
		{"project", "list", "--profile", "missing"},
	} {
		localInvoke(t, c, bad, 1)
	}
	if calls.Load() != 3 {
		t.Fatalf("wrong target/role triggered HTTP request: %d", calls.Load())
	}

	// Profile remove requires --yes.
	localInvoke(t, c, []string{"profile", "remove", "dev-pm"}, 2)
	localInvoke(t, c, []string{"profile", "remove", "dev-pm", "--yes"}, 0)
	localInvoke(t, c, []string{"project", "list"}, 1)
}

func TestLocalV1TestLauncherIsolationAndRateLimit(t *testing.T) {
	var calls atomic.Int32
	c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":"rate_limited"}`)
			return
		}
		fmt.Fprint(w, `{"results":[{"id":"`+approved+`","name":"限流重试通过"}],"next_page_results":false}`)
	})

	// Mixing daily --profile with test launcher env is rejected.
	localInvoke(t, c, []string{"--profile", "dev-pm", "project", "list"}, 1)
	if calls.Load() != 0 {
		t.Fatal("mixed test launcher and profile triggered HTTP request")
	}

	// --retry-on-429 retries once cleanly on read.
	out := localInvoke(t, c, []string{"project", "list", "--retry-on-429"}, 0)
	if calls.Load() != 2 || !strings.Contains(out, "限流重试通过") {
		t.Fatalf("expected 2 calls and success, got calls=%d out=%s", calls.Load(), out)
	}

	// Help contains Chinese guidance and API v1 only without forbidden v2 mention.
	code, helpOut, diag := invoke(t, c, []string{"work-item", "list", "--help"}, nil)
	if code != 0 || diag != "" || !strings.Contains(helpOut, "本机只读模式") || !strings.Contains(helpOut, "API v1 only") || strings.Contains(helpOut, "v2") {
		t.Fatalf("unexpected help output code=%d diag=%s out=%s", code, diag, helpOut)
	}

	mode, origin := LocalBuildMetadata()
	if mode != "env-local-v1-readonly" || origin != "yuemingist/plane-cli" {
		t.Fatalf("unexpected metadata mode=%q origin=%q", mode, origin)
	}
}

func TestLocalV1S12ContextReadsAndIsolation(t *testing.T) {
	id3 := "33333333-3333-4333-8333-333333333333"
	for _, tt := range []struct{ args, path, body string }{
		{"user me", "/api/v1/users/me/", `{"id":"` + id3 + `","email":"pm@example.invalid","display_name":"中文用户"}`},
		{"project get --id " + approved, projectPath, `{"id":"` + approved + `","name":"中文项目"}`},
		{"project summary --id " + approved, projectPath + "summary/", `{"id":"` + approved + `","name":"中文","identifier":"CLIA","counts":{"issues":12}}`},
		{"member workspace list", "/api/v1/workspaces/demo/members/", `[{"id":"` + id3 + `","display_name":"中文成员","role":20}]`},
		{"member project list", projectPath + "project-members/", `[{"id":"` + id3 + `","display_name":"中文项目成员"}]`},
		{"member project get --id " + id3, projectPath + "project-members/" + id3 + "/", `{"id":"44444444-4444-4444-8444-444444444444","display_name":"中文项目成员"}`},
		{"state list --scope project", projectPath + "states/", `{"results":[{"id":"` + id3 + `","project":"` + approved + `","name":"中文状态"}],"next_page_results":false}`},
		{"state get --scope project --id " + id3, projectPath + "states/" + id3 + "/", `{"id":"` + id3 + `","project":"` + approved + `","name":"中文状态"}`},
		{"label list", projectPath + "labels/", `{"results":[{"id":"` + id3 + `","project":"` + approved + `","name":"中文标签"}],"next_page_results":false}`},
		{"label get --id " + id3, projectPath + "labels/" + id3 + "/", `{"id":"` + id3 + `","project":"` + approved + `","name":"中文标签"}`},
		{"estimate get", projectPath + "estimates/", `{"id":"` + id3 + `","project":"` + approved + `","name":"中文估算"}`},
		{"estimate point list --estimate " + id3, projectPath + "estimates/" + id3 + "/estimate-points/", `[{"id":"` + id3 + `","project":"` + approved + `","value":"3"}]`},
		{"work-item get-by-identifier --identifier CLIA-1", "/api/v1/workspaces/demo/work-items/CLIA-1/", `{"id":"` + item + `","project":"` + approved + `","sequence_id":1,"name":"中文编号项"}`},
		{"work-item-comment get --work-item " + item + " --id " + id3, items + item + "/comments/" + id3 + "/", `{"id":"` + id3 + `","project":"` + approved + `","comment_html":"<p>中文评论</p>"}`},
		{"work-item-activity list --work-item " + item, items + item + "/activities/", `{"results":[{"id":"` + id3 + `","project":"` + approved + `","verb":"created","comment":"中文活动"}],"next_page_results":false}`},
		{"work-item-activity get --work-item " + item + " --id " + id3, items + item + "/activities/" + id3 + "/", `{"id":"` + id3 + `","project":"` + approved + `","verb":"created","comment":"中文活动"}`},
		{"work-item-link list --work-item " + item, items + item + "/links/", `{"results":[{"id":"` + id3 + `","project":"` + approved + `","title":"中文链接"}],"next_page_results":false}`},
		{"work-item-link get --work-item " + item + " --id " + id3, items + item + "/links/" + id3 + "/", `{"id":"` + id3 + `","project":"` + approved + `","title":"中文链接"}`},
		{"work-item-relation list --work-item " + item, items + item + "/relations/", `{"blocking":[],"blocked_by":[],"relates_to":[{"project_id":"` + approved + `","issue_id":"` + id3 + `"}]}`},
	} {
		t.Run(tt.args, func(t *testing.T) {
			var calls atomic.Int32
			c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.URL.Path != tt.path {
					t.Errorf("unexpected request %s %s (want %s)", r.Method, r.URL.Path, tt.path)
				}
				fmt.Fprint(w, tt.body)
			})
			out := localInvoke(t, c, strings.Fields(tt.args), 0)
			if calls.Load() != 1 || !strings.Contains(out, `"api_version":"v1"`) {
				t.Fatal(out)
			}
		})
	}

	// Cross-project identifier and unauthorized target denials.
	t.Run("isolation-denials", func(t *testing.T) {
		var calls atomic.Int32
		c := localFixture(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			fmt.Fprintf(w, `{"id":"%s","project":"%s","sequence_id":1}`, item, id3)
		})
		// Request-level denials never leave the process.
		for _, args := range []string{
			"project get --id " + id3,
			"project summary --id " + id3,
			"state list --scope workspace",
			"work-item get-by-identifier --identifier ../bad",
			"estimate point list --estimate bad-uuid",
		} {
			localInvoke(t, c, strings.Fields(args), 2)
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 calls for local denials, got %d", calls.Load())
		}
		// Cross-project response on identifier lookup is rejected before output (exit 5).
		localInvoke(t, c, []string{"work-item", "get-by-identifier", "--identifier", "OTHER-1"}, 5)
	})
}

func TestLocalV1ProfileAggregateAllPages(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != items {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if calls.Add(1) == 1 {
			fmt.Fprint(w, `{"results":[{"id":"`+item+`","project":"`+approved+`","sequence_id":1,"name":"页1"}],"next_page_results":true,"next_cursor":"1:1:0"}`)
			return
		}
		if r.URL.Query().Get("cursor") != "1:1:0" {
			t.Fatalf("unexpected cursor %s", r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"results":[{"id":"33333333-3333-4333-8333-333333333333","project":"`+approved+`","sequence_id":2,"name":"页2"}],"next_page_results":false,"next_cursor":"1:2:0"}`)
	}))
	t.Cleanup(s.Close)

	t.Setenv("PLANE_CLI_LOCAL", "1")
	t.Setenv("PLANE_CLI_CONFIG_DIR", filepath.Join(privateTempDir(t), "haveshu-cfg"))
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)
	localInvoke(t, c, []string{"profile", "set", "dev-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--default"}, 0)

	// BUG-S1.1-01 regression: --all must pass resolved profile project to page 2+ checks without PLANE_CLI_LOCAL_PROJECT.
	out := localInvoke(t, c, []string{"work-item", "list", "--scope", "project", "--all", "--max-pages", "3"}, 0)
	if calls.Load() != 2 || !strings.Contains(out, "页1") || !strings.Contains(out, "页2") {
		t.Fatalf("expected 2 paginated calls, got calls=%d out=%s", calls.Load(), out)
	}
}

func TestLocalV1ControlledWriteSafetyAndS2Ops(t *testing.T) {
	// 1. Strict read-only mode refuses controlled-write profile creation & writes.
	t.Run("readonly-refuses-controlled-profile", func(t *testing.T) {
		t.Setenv("PLANE_CLI_LOCAL", "1")
		t.Setenv("PLANE_CLI_CONFIG_DIR", filepath.Join(privateTempDir(t), "ro-cfg"))
		c := workItemCatalog(t)
		localInvoke(t, c, []string{"profile", "set", "bad-rw", "--base-url", "http://127.0.0.1:8000", "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write"}, 7)
	})

	// 2. Controlled-write mode enforces read-only profile guard, dry-run, --yes, concurrency check, no blind retry, and audit.jsonl.
	t.Run("controlled-write-s2-lifecycle", func(t *testing.T) {
		var calls atomic.Int32
		var simulateTimeout atomic.Bool
		updatedTS := "2026-12-17T05:00:00Z"
		id3 := "33333333-3333-4333-8333-333333333333"
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if simulateTimeout.Load() {
				time.Sleep(150 * time.Millisecond)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/comments/"+id3+"/"):
				fmt.Fprintf(w, `{"id":"%s","project":"%s","updated_at":"%s"}`, id3, approved, updatedTS)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/comments/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","comment_html":"<p>评论</p>"}`, id3, approved)
			case r.Method == "PATCH" && strings.HasSuffix(r.URL.Path, "/comments/"+id3+"/"):
				fmt.Fprintf(w, `{"id":"%s","project":"%s","comment_html":"<p>改</p>"}`, id3, approved)
			case r.Method == "POST" && r.URL.Path == items:
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"新建项"}`, id3, approved)
			case r.Method == "PATCH" && r.URL.Path == items+item+"/":
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"改项"}`, item, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/links/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","title":"链接"}`, id3, approved)
			case r.Method == "PATCH" && strings.HasSuffix(r.URL.Path, "/links/"+id3+"/"):
				fmt.Fprintf(w, `{"id":"%s","project":"%s","title":"新链接"}`, id3, approved)
			case r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "/links/"+id3+"/"):
				w.WriteHeader(http.StatusNoContent)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/relations/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `[{"id":"%s","project_id":"%s","relation_type":"blocking"}]`, id3, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/relations/remove/"):
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(s.Close)

		cfgDir := filepath.Join(privateTempDir(t), "rw-cfg")
		t.Setenv("PLANE_CLI_LOCAL", "rw")
		t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
		t.Setenv("PLANE_CLI_API_KEY", canary)
		c := workItemCatalog(t)

		localInvoke(t, c, []string{"profile", "set", "ro-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm"}, 0)
		localInvoke(t, c, []string{"profile", "set", "rw-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

		// read-only profile on rw binary still fails closed with exit 7 and 0 HTTP calls.
		localInvoke(t, c, []string{"--profile", "ro-pm", "work-item-comment", "create", "--work-item", item, "--comment-html", "<p>x</p>", "--yes"}, 7)
		if calls.Load() != 0 {
			t.Fatalf("read-only profile made HTTP request")
		}

		// Missing --yes fails with exit 2 and 0 HTTP calls.
		localInvoke(t, c, []string{"work-item-comment", "create", "--work-item", item, "--comment-html", "<p>x</p>"}, 2)
		if calls.Load() != 0 {
			t.Fatalf("missing --yes triggered HTTP request")
		}

		// --dry-run succeeds with 0 HTTP calls.
		dryOut := localInvoke(t, c, []string{"work-item-comment", "create", "--work-item", item, "--comment-html", "<p>preview</p>", "--dry-run"}, 0)
		if calls.Load() != 0 || !strings.Contains(dryOut, `"dry_run":true`) {
			t.Fatalf("dry-run failed: calls=%d out=%s", calls.Load(), dryOut)
		}

		// Comment create with --yes executes once.
		localInvoke(t, c, []string{"work-item-comment", "create", "--work-item", item, "--comment-html", "<p>评论</p>", "--yes"}, 0)
		if calls.Load() != 1 {
			t.Fatalf("expected 1 call, got %d", calls.Load())
		}

		// Concurrency check mismatch aborts before PATCH (1 GET, 0 PATCH).
		localInvoke(t, c, []string{"work-item-comment", "update", "--work-item", item, "--id", id3, "--comment-html", "<p>改</p>", "--if-unmodified-since", "2026-01-01T00:00:00Z", "--yes"}, 1)
		if calls.Load() != 2 {
			t.Fatalf("expected only preflight GET call, got total calls=%d", calls.Load())
		}

		// Concurrency check match runs GET + PATCH.
		localInvoke(t, c, []string{"work-item-comment", "update", "--work-item", item, "--id", id3, "--comment-html", "<p>改</p>", "--if-unmodified-since", updatedTS, "--yes"}, 0)
		if calls.Load() != 4 {
			t.Fatalf("expected GET + PATCH, got total calls=%d", calls.Load())
		}

		// Work-item CRUD + link CRUD + relation create/remove.
		bodyFile := filepath.Join(t.TempDir(), "rel.json")
		if err := os.WriteFile(bodyFile, []byte(`{"relation_type":"blocking","issues":["`+id3+`"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		remFile := filepath.Join(t.TempDir(), "rem.json")
		if err := os.WriteFile(remFile, []byte(`{"related_issue":"`+id3+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"work-item", "create", "--name", "新建项", "--yes"},
			{"work-item", "update", "--id", item, "--name", "改项", "--yes"},
			{"work-item-link", "create", "--work-item", item, "--title", "链接", "--url", "https://example.invalid", "--yes"},
			{"work-item-link", "update", "--work-item", item, "--id", id3, "--title", "新链接", "--yes"},
			{"work-item-link", "delete", "--work-item", item, "--id", id3, "--yes", "--allow-high-impact"},
			{"work-item-relation", "create", "--work-item", item, "--body-file", bodyFile, "--yes"},
			{"work-item-relation", "remove", "--work-item", item, "--body-file", remFile, "--yes"},
		} {
			localInvoke(t, c, args, 0)
		}

		// Mutation timeout never blindly retries (exactly 1 HTTP attempt).
		before := calls.Load()
		simulateTimeout.Store(true)
		localInvoke(t, c, []string{"work-item-comment", "create", "--work-item", item, "--comment-html", "<p>超时</p>", "--request-timeout", "50ms", "--yes"}, 4)
		if calls.Load() != before+1 {
			t.Fatalf("expected exactly 1 attempt on write timeout (no retry), got %d", calls.Load()-before)
		}

		// Verify audit.jsonl recorded entries without leaking secrets.
		auditBytes, err := os.ReadFile(filepath.Join(cfgDir, "audit.jsonl"))
		if err != nil {
			t.Fatalf("audit.jsonl missing: %v", err)
		}
		auditText := string(auditBytes)
		if strings.Contains(auditText, canary) || !strings.Contains(auditText, `"outcome":"conflict"`) || !strings.Contains(auditText, `"environment":"dev"`) || !strings.Contains(auditText, `"outcome":"outcome_unknown"`) || !strings.Contains(auditText, `"dry_run":true`) {
			t.Fatalf("unexpected audit log contents: %s", auditText)
		}
	})

	t.Run("controlled-write-s3-ops", func(t *testing.T) {
		id3 := "33333333-3333-4333-8333-333333333333"
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/estimates/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"S3"}`, id3, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/estimate-points/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `[{"id":"%s","project":"%s","value":"5"}]`, id3, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/milestones/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"M1"}`, id3, approved)
			case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/milestone/"):
				fmt.Fprintf(w, `{"issue_id":"%s","milestone_id":"%s"}`, item, id3)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/stickies/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","name":"S1"}`, id3)
			case r.Method == "PATCH" && strings.HasSuffix(r.URL.Path, "/stickies/"+id3+"/"):
				fmt.Fprintf(w, `{"id":"%s","name":"S2"}`, id3)
			case r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "/stickies/"+id3+"/"):
				w.WriteHeader(http.StatusNoContent)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/transfer-issues/"):
				fmt.Fprint(w, `{"message":"Success"}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(s.Close)

		cfgDir := filepath.Join(privateTempDir(t), "s3-cfg")
		t.Setenv("PLANE_CLI_LOCAL", "rw")
		t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
		t.Setenv("PLANE_CLI_API_KEY", canary)
		c := workItemCatalog(t)
		localInvoke(t, c, []string{"profile", "set", "s3-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

		tmp := t.TempDir()
		estFile := filepath.Join(tmp, "est.json")
		ptFile := filepath.Join(tmp, "pt.json")
		mileFile := filepath.Join(tmp, "mile.json")
		msFile := filepath.Join(tmp, "ms.json")
		trFile := filepath.Join(tmp, "tr.json")
		_ = os.WriteFile(estFile, []byte(`{"name":"S3","type":"points"}`), 0o600)
		_ = os.WriteFile(ptFile, []byte(`{"estimate_points":[{"key":0,"value":"5"}]}`), 0o600)
		_ = os.WriteFile(mileFile, []byte(`{"title":"M1"}`), 0o600)
		_ = os.WriteFile(msFile, []byte(`{"milestone_id":"`+id3+`"}`), 0o600)
		_ = os.WriteFile(trFile, []byte(`{"new_cycle_id":"`+id3+`"}`), 0o600)

		for _, args := range [][]string{
			{"estimate", "create", "--body-file", estFile, "--yes"},
			{"estimate", "point", "create", "--estimate", id3, "--body-file", ptFile, "--yes"},
			{"milestone", "create", "--body-file", mileFile, "--yes"},
			{"work-item", "set-milestone", "--work-item", item, "--body-file", msFile, "--yes"},
			{"cycle", "transfer-work-items", "--id", id3, "--body-file", trFile, "--yes", "--allow-high-impact"},
			{"sticky", "create", "--name", "S1", "--yes"},
			{"sticky", "update", "--id", id3, "--name", "S2", "--yes"},
			{"sticky", "delete", "--id", id3, "--yes", "--allow-high-impact"},
		} {
			localInvoke(t, c, args, 0)
		}
	})

	t.Run("controlled-write-s4-ops", func(t *testing.T) {
		id3 := "33333333-3333-4333-8333-333333333333"
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/work-items/"):
				if r.URL.Query().Get("blocked_by") != item {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				fmt.Fprintf(w, `{"results":[{"id":"%s","project":"%s","sequence_id":1}],"next_page_results":false,"next_cursor":"1:1:0"}`, item, approved)
			case r.Method == "GET" && (strings.HasSuffix(r.URL.Path, "/work-item-types/") ||
				strings.HasSuffix(r.URL.Path, "/workflows/") ||
				strings.HasSuffix(r.URL.Path, "/issue-properties/") ||
				strings.HasSuffix(r.URL.Path, "/properties/") ||
				strings.HasSuffix(r.URL.Path, "/issue-property-values/")):
				fmt.Fprint(w, `[]`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/work-item-types/enable/"):
				fmt.Fprint(w, `{"enabled":true}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/work-item-types/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"Bug"}`, id3, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/mark-default/"):
				fmt.Fprintf(w, `{"id":"%s","is_default":true}`, id3)
			case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/states/"):
				fmt.Fprint(w, `{"state_ids":[]}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/epics/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"Epic1"}`, id3, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/epics/"+item+"/issues/"):
				fmt.Fprint(w, `{"sub_issues":[]}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/workflows/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","is_active":true}`, id3, approved)
			case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/transitions/"):
				fmt.Fprint(w, `[]`)
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/change-history/"):
				fmt.Fprint(w, `{"results":[],"next_page_results":false,"next_cursor":"1:1:0"}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/issue-properties/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"Env"}`, id3, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/work-item-types/"+id3+"/properties/"):
				fmt.Fprint(w, `[]`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/issue-property-values/"):
				fmt.Fprint(w, `[]`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/bulk-copy/"):
				fmt.Fprintf(w, `{"created":[{"source_id":"%s","new_issue_id":"%s","sequence_id":42}],"failed":[]}`, item, id3)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/bulk-transfer/"):
				fmt.Fprint(w, `{"transferred":1,"failed":[]}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/bulk-edit/"):
				fmt.Fprint(w, `{"updated":1,"failed":[]}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/vote/"):
				fmt.Fprint(w, `{"ok":true}`)
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/branch-name/"):
				fmt.Fprintf(w, `{"id":"%s","project_id":"%s","branch_name":"clia-1"}`, item, approved)
			case r.Method == "GET" && (strings.HasSuffix(r.URL.Path, "/overview/") || strings.HasSuffix(r.URL.Path, "/sla/")):
				fmt.Fprint(w, `{"ok":true}`)
			case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/sla/"):
				fmt.Fprint(w, `{"enabled":true}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(s.Close)

		cfgDir := filepath.Join(privateTempDir(t), "s4-cfg")
		t.Setenv("PLANE_CLI_LOCAL", "rw")
		t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
		t.Setenv("PLANE_CLI_API_KEY", canary)
		c := workItemCatalog(t)
		localInvoke(t, c, []string{"profile", "set", "s4-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

		tmp := t.TempDir()
		emptyObj := filepath.Join(tmp, "empty.json")
		typeFile := filepath.Join(tmp, "type.json")
		statesFile := filepath.Join(tmp, "states.json")
		epicSubFile := filepath.Join(tmp, "epicsub.json")
		trFile := filepath.Join(tmp, "tr.json")
		propFile := filepath.Join(tmp, "prop.json")
		bindFile := filepath.Join(tmp, "bind.json")
		valsFile := filepath.Join(tmp, "vals.json")
		bulkFile := filepath.Join(tmp, "bulk.json")
		voteFile := filepath.Join(tmp, "vote.json")
		slaFile := filepath.Join(tmp, "sla.json")
		_ = os.WriteFile(emptyObj, []byte(`{}`), 0o600)
		_ = os.WriteFile(typeFile, []byte(`{"name":"Bug","is_active":true}`), 0o600)
		_ = os.WriteFile(statesFile, []byte(`{"state_ids":[]}`), 0o600)
		_ = os.WriteFile(epicSubFile, []byte(`{"sub_issue_ids":["`+id3+`"]}`), 0o600)
		_ = os.WriteFile(trFile, []byte(`{"transitions":[]}`), 0o600)
		_ = os.WriteFile(propFile, []byte(`{"name":"Env","property_type":"text"}`), 0o600)
		_ = os.WriteFile(bindFile, []byte(`{"property_ids":["`+id3+`"]}`), 0o600)
		_ = os.WriteFile(valsFile, []byte(`{"values":{"`+id3+`":"prod"}}`), 0o600)
		_ = os.WriteFile(bulkFile, []byte(`{"issue_ids":["`+item+`"],"fields":{"priority":"high"}}`), 0o600)
		copyFile := filepath.Join(tmp, "copy.json")
		_ = os.WriteFile(copyFile, []byte(`{"issue_ids":["`+item+`"]}`), 0o600)
		_ = os.WriteFile(voteFile, []byte(`{"vote":1}`), 0o600)
		_ = os.WriteFile(slaFile, []byte(`{"enabled":true,"targets":{}}`), 0o600)

		for _, args := range [][]string{
			{"work-item-type", "enable", "--yes"},
			{"work-item-type", "list"},
			{"work-item-type", "create", "--body-file", typeFile, "--yes"},
			{"work-item-type", "mark-default", "--id", id3, "--yes", "--allow-high-impact"},
			{"work-item-type", "set-states", "--id", id3, "--body-file", statesFile, "--yes", "--allow-high-impact"},
			{"epic", "create", "--name", "Epic1", "--yes"},
			{"epic", "set-work-items", "--work-item", item, "--body-file", epicSubFile, "--yes"},
			{"workflow", "enable", "--yes"},
			{"workflow", "set-transitions", "--id", id3, "--body-file", trFile, "--yes", "--allow-high-impact"},
			{"workflow", "list-change-history", "--id", id3},
			{"issue-property", "create", "--body-file", propFile, "--yes"},
			{"issue-property", "bind", "--type-id", id3, "--body-file", bindFile, "--yes"},
			{"work-item", "set-property-values", "--work-item", item, "--body-file", valsFile, "--yes"},
			{"work-item", "list", "--scope", "project", "--blocked-by", item},
			{"work-item", "bulk-edit", "--body-file", bulkFile, "--yes", "--allow-high-impact"},
			{"work-item", "bulk-copy", "--body-file", copyFile, "--yes", "--allow-high-impact"},
			{"work-item", "vote", "--work-item", item, "--body-file", voteFile, "--yes"},
			{"work-item", "branch-name", "--work-item", item},
			{"project", "overview"},
			{"project", "set-sla", "--body-file", slaFile, "--yes"},
			{"work-item", "get-sla", "--work-item", item},
		} {
			localInvoke(t, c, args, 0)
		}
	})

	t.Run("controlled-write-s5-ops", func(t *testing.T) {
		id3 := "33333333-3333-4333-8333-333333333333"
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/search/"):
				fmt.Fprint(w, `{"issues":[]}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/views/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"V1"}`, id3, approved)
			case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/views/"+id3+"/members/"):
				fmt.Fprint(w, `{"members":[]}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/views/"+id3+"/publish/"):
				fmt.Fprint(w, `{"published":true,"anchor":"pub_anchor_1"}`)
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/public/anchor/pub_anchor_1/view/meta/"):
				fmt.Fprint(w, `{"read_only":true}`)
			case r.Method == "GET" && (strings.HasSuffix(r.URL.Path, "/pages/") || strings.HasSuffix(r.URL.Path, "/wiki/tree/") || strings.HasSuffix(r.URL.Path, "/pages-summary/")):
				fmt.Fprint(w, `{"results":[]}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/page-templates/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"Tpl1"}`, id3, approved)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/page-templates/"+id3+"/instantiate/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","name":"Page1"}`, item)
			case r.Method == "POST" && (strings.HasSuffix(r.URL.Path, "/notifications/"+id3+"/read/") || strings.HasSuffix(r.URL.Path, "/notifications/mark-all-read/")):
				fmt.Fprint(w, `{"ok":true}`)
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/users/notifications/"):
				if r.URL.Query().Get("cursor") != "" {
					fmt.Fprint(w, `{"results":[],"next_page_results":false,"next_cursor":"1:1:0"}`)
				} else {
					fmt.Fprint(w, `[]`)
				}
			case r.Method == "GET" && (strings.HasSuffix(r.URL.Path, "/notifications/unread/") || strings.HasSuffix(r.URL.Path, "/notification-preferences/") || strings.HasSuffix(r.URL.Path, "/users/me/settings/") || strings.HasSuffix(r.URL.Path, "/due-date-reminder-settings/")):
				fmt.Fprint(w, `{"ok":true}`)
			case r.Method == "PATCH" && (strings.HasSuffix(r.URL.Path, "/notification-preferences/") || strings.HasSuffix(r.URL.Path, "/due-date-reminder-settings/")):
				fmt.Fprint(w, `{"enabled":true}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(s.Close)

		cfgDir := filepath.Join(privateTempDir(t), "s5-cfg")
		t.Setenv("PLANE_CLI_LOCAL", "rw")
		t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
		t.Setenv("PLANE_CLI_API_KEY", canary)
		c := workItemCatalog(t)
		localInvoke(t, c, []string{"profile", "set", "s5-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

		tmp := t.TempDir()
		viewFile := filepath.Join(tmp, "v.json")
		memFile := filepath.Join(tmp, "m.json")
		tplFile := filepath.Join(tmp, "t.json")
		instFile := filepath.Join(tmp, "i.json")
		prefFile := filepath.Join(tmp, "p.json")
		remFile := filepath.Join(tmp, "r.json")
		_ = os.WriteFile(viewFile, []byte(`{"name":"V1","access":1,"filters":{}}`), 0o600)
		_ = os.WriteFile(memFile, []byte(`{"member_ids":["`+id3+`"]}`), 0o600)
		_ = os.WriteFile(tplFile, []byte(`{"name":"Tpl1","page_title":"Page1","description_html":"<p>Template</p>"}`), 0o600)
		_ = os.WriteFile(instFile, []byte(`{"project_id":"`+approved+`"}`), 0o600)
		_ = os.WriteFile(prefFile, []byte(`{"due_date_reminder_email":false}`), 0o600)
		_ = os.WriteFile(remFile, []byte(`{"enabled":true,"lead_days":3}`), 0o600)

		for _, args := range [][]string{
			{"search", "global", "--search", "Auth"},
			{"saved-view", "create", "--body-file", viewFile, "--yes"},
			{"saved-view", "share-set", "--view-id", id3, "--body-file", memFile, "--yes", "--allow-high-impact"},
			{"saved-view", "publish", "--view-id", id3, "--yes", "--allow-high-impact"},
			{"published-view", "get-meta", "--anchor", "pub_anchor_1"},
			{"page", "list"},
			{"page", "summary"},
			{"wiki", "tree"},
			{"page-template", "create", "--body-file", tplFile, "--yes"},
			{"page-template", "instantiate", "--template-id", id3, "--body-file", instFile, "--yes", "--allow-high-impact"},
			{"notification", "list"},
			{"notification", "list", "--cursor", "10:0:0", "--per-page", "10"},
			{"notification", "unread"},
			{"notification", "mark-read", "--id", id3, "--yes"},
			{"notification", "mark-all-read", "--yes"},
			{"notification", "preference-set", "--body-file", prefFile, "--yes"},
			{"user", "settings"},
			{"reminder", "set", "--body-file", remFile, "--yes"},
		} {
			localInvoke(t, c, args, 0)
		}
	})

	t.Run("controlled-write-s6-ops", func(t *testing.T) {
		id3 := "33333333-3333-4333-8333-333333333333"
		gotIfMatch := ""
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/issue-time-logs/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","duration_minutes":60}`, id3)
			case r.Method == "GET" && (strings.HasSuffix(r.URL.Path, "/issue-time-logs/summary/") ||
				strings.HasSuffix(r.URL.Path, "/m2-reports/summary/") ||
				strings.HasSuffix(r.URL.Path, "/m2-reports/breakdown/") ||
				strings.HasSuffix(r.URL.Path, "/m2-reports/work-items/") ||
				strings.HasSuffix(r.URL.Path, "/default-analytics/") ||
				strings.HasSuffix(r.URL.Path, "/recurring-work-items/")):
				fmt.Fprint(w, `{"total_minutes":60}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/custom-dashboards/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","revision":1}`, id3)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/custom-dashboards/"+id3+"/widgets/"):
				gotIfMatch = r.Header.Get("If-Match")
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"widget":{"id":"%s"},"revision":2}`, item)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/data/"):
				fmt.Fprint(w, `{"data":{}}`)
			case r.Method == "POST" && (strings.HasSuffix(r.URL.Path, "/export-issues/") || strings.HasSuffix(r.URL.Path, "/issue-time-logs/exports/")):
				w.WriteHeader(http.StatusAccepted)
				fmt.Fprint(w, `{"status":"queued"}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/automations/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","project":"%s","name":"Rule1"}`, id3, approved)
			case r.Method == "GET" && (strings.HasSuffix(r.URL.Path, "/automations/") || strings.HasSuffix(r.URL.Path, "/runs/") || strings.HasSuffix(r.URL.Path, "/webhooks/") || strings.HasSuffix(r.URL.Path, "/webhook-logs/"+id3+"/")):
				fmt.Fprint(w, `[]`)
			case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/recurrence/"):
				fmt.Fprint(w, `{"enabled":true}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/webhooks/"):
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","url":"https://webhook.example.com/hook"}`, id3)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/regenerate/"):
				fmt.Fprint(w, `{"secret_key":"rotated"}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(s.Close)

		cfgDir := filepath.Join(privateTempDir(t), "s6-cfg")
		t.Setenv("PLANE_CLI_LOCAL", "rw")
		t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
		t.Setenv("PLANE_CLI_API_KEY", canary)
		c := workItemCatalog(t)
		localInvoke(t, c, []string{"profile", "set", "s6-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

		tmp := t.TempDir()
		tlFile := filepath.Join(tmp, "tl.json")
		dbFile := filepath.Join(tmp, "db.json")
		wdFile := filepath.Join(tmp, "wd.json")
		exFile := filepath.Join(tmp, "ex.json")
		auFile := filepath.Join(tmp, "au.json")
		reFile := filepath.Join(tmp, "re.json")
		whFile := filepath.Join(tmp, "wh.json")
		_ = os.WriteFile(tlFile, []byte(`{"duration_minutes":60,"date":"2026-12-17"}`), 0o600)
		_ = os.WriteFile(dbFile, []byte(`{"name":"Board","project_ids":["`+approved+`"]}`), 0o600)
		_ = os.WriteFile(wdFile, []byte(`{"title":"KPI","type":"counter","config":{"metric":"issue_count"}}`), 0o600)
		_ = os.WriteFile(exFile, []byte(`{"provider":"csv","project_ids":["`+approved+`"]}`), 0o600)
		_ = os.WriteFile(auFile, []byte(`{"name":"Rule1","enabled":false,"trigger":{"type":"issue_created"},"actions":[{"type":"notify_assignees"}]}`), 0o600)
		_ = os.WriteFile(reFile, []byte(`{"enabled":true,"frequency":"weekly","interval":1}`), 0o600)
		_ = os.WriteFile(whFile, []byte(`{"url":"https://webhook.example.com/hook","is_active":false}`), 0o600)

		for _, args := range [][]string{
			{"worklog", "create", "--work-item", item, "--body-file", tlFile, "--yes"},
			{"worklog", "workspace-summary", "--date-from", "2026-12-17", "--date-to", "2026-12-17"},
			{"report", "summary", "--project-ids", approved},
			{"report", "breakdown", "--project-ids", approved, "--group-by", "priority"},
			{"report", "drill", "--project-ids", approved, "--group-by", "priority", "--bucket", "none"},
			{"analytic", "get"},
			{"dashboard", "create", "--body-file", dbFile, "--yes"},
			{"dashboard", "add-widget", "--dashboard-id", id3, "--if-match", `"1"`, "--body-file", wdFile, "--yes"},
			{"dashboard", "widget-data", "--dashboard-id", id3, "--widget-id", item, "--yes"},
			{"automation", "create", "--body-file", auFile, "--yes", "--allow-high-impact"},
			{"automation", "list-runs", "--rule-id", id3},
			{"recurrence", "set", "--work-item", item, "--body-file", reFile, "--yes"},
			{"webhook", "create", "--body-file", whFile, "--yes", "--allow-high-impact"},
			{"webhook", "regenerate-secret", "--id", id3, "--yes", "--allow-high-impact"},
			{"webhook", "list-logs", "--webhook-id", id3},
		} {
			localInvoke(t, c, args, 0)
		}
		code, out, diag := invoke(t, c, []string{"export", "worklogs", "--body-file", exFile, "--yes"}, nil)
		if code != 0 || !strings.Contains(out, `"status":"accepted"`) || diag != "" {
			t.Fatalf("export worklogs unexpected: code=%d out=%q diag=%q", code, out, diag)
		}
		if gotIfMatch != `"1"` {
			t.Fatalf("expected If-Match header \"1\", got %q", gotIfMatch)
		}
	})

	t.Run("high-impact-approval-gate", func(t *testing.T) {
		id3 := "33333333-3333-4333-8333-333333333333"
		var calls atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "/bulk-delete/"):
				fmt.Fprint(w, `{"message":"1 issues were deleted"}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/bulk-archive/"):
				fmt.Fprint(w, `{"archived_at":"2026-12-17"}`)
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/regenerate/"):
				fmt.Fprint(w, `{"secret_key":"rotated"}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(s.Close)

		cfgDir := filepath.Join(privateTempDir(t), "s7-cfg")
		t.Setenv("PLANE_CLI_LOCAL", "rw")
		t.Setenv("PLANE_CLI_CONFIG_DIR", cfgDir)
		t.Setenv("PLANE_CLI_API_KEY", canary)
		c := workItemCatalog(t)
		localInvoke(t, c, []string{"profile", "set", "s7-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--mode", "controlled-write", "--default"}, 0)

		bulkFile := filepath.Join(t.TempDir(), "bulk-del.json")
		if err := os.WriteFile(bulkFile, []byte(`{"issue_ids":["`+item+`"]}`), 0o600); err != nil {
			t.Fatal(err)
		}

		// 1. Dry-run succeeds without --allow-high-impact and discloses reversibility metadata.
		code, dryOut, diag := invoke(t, c, []string{"work-item", "bulk-delete", "--body-file", bulkFile, "--dry-run"}, nil)
		if code != 0 || diag != "" || !strings.Contains(dryOut, `"high_impact":true`) || !strings.Contains(dryOut, `"reversible":false`) || !strings.Contains(dryOut, `"requires_high_impact_approval":true`) {
			t.Fatalf("unexpected high-impact dry-run output: code=%d out=%q diag=%q", code, dryOut, diag)
		}

		// 2. Without --allow-high-impact, high-impact ops fail locally with exit 7 and zero HTTP requests.
		localInvoke(t, c, []string{"work-item", "bulk-delete", "--body-file", bulkFile, "--yes"}, 7)
		localInvoke(t, c, []string{"work-item", "bulk-archive", "--body-file", bulkFile, "--yes"}, 7)
		localInvoke(t, c, []string{"webhook", "regenerate-secret", "--id", id3, "--yes"}, 7)
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP requests when --allow-high-impact omitted, got %d", calls.Load())
		}

		// 3. Tier-0 forbidden ops stay permanently disabled (exit 7) even with --allow-high-impact.
		localInvoke(t, c, []string{"project", "delete", "--id", approved, "--yes", "--allow-high-impact"}, 7)
		localInvoke(t, c, []string{"work-item", "delete", "--id", item, "--yes", "--allow-high-impact"}, 7)
		if calls.Load() != 0 {
			t.Fatalf("expected 0 HTTP requests for Tier-0 disabled ops, got %d", calls.Load())
		}

		// 4. Approved invocation with --yes --allow-high-impact executes and records audit entry.
		localInvoke(t, c, []string{"work-item", "bulk-delete", "--body-file", bulkFile, "--yes", "--allow-high-impact"}, 0)
		localInvoke(t, c, []string{"webhook", "regenerate-secret", "--id", id3, "--yes", "--allow-high-impact"}, 0)
		if calls.Load() != 2 {
			t.Fatalf("expected 2 HTTP calls after approval, got %d", calls.Load())
		}
		auditBytes, err := os.ReadFile(filepath.Join(cfgDir, "audit.jsonl"))
		if err != nil {
			t.Fatalf("missing audit.jsonl: %v", err)
		}
		auditText := string(auditBytes)
		if !strings.Contains(auditText, `"outcome":"blocked_high_impact"`) || !strings.Contains(auditText, `"high_impact":true`) || !strings.Contains(auditText, `"impact_category":"destructive_delete"`) {
			t.Fatalf("unexpected audit.jsonl for high-impact gate: %s", auditText)
		}
	})
}
