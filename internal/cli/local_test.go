package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	t.Setenv("PLANE_CLI_CONFIG_DIR", t.TempDir())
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
	t.Setenv("PLANE_CLI_CONFIG_DIR", filepath.Join(t.TempDir(), "haveshu-cfg"))
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)

	// Missing daily config fails closed with exit 1 and zero network calls.
	localInvoke(t, c, []string{"project", "list"}, 1)
	if calls.Load() != 0 {
		t.Fatal("missing config triggered HTTP request")
	}

	// Reject cloud host when saving profile.
	localInvoke(t, c, []string{"profile", "set", "bad", "--base-url", "https://app.plane.so", "--workspace", "demo", "--project", approved, "--role", "pm"}, 1)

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
	t.Setenv("PLANE_CLI_CONFIG_DIR", filepath.Join(t.TempDir(), "haveshu-cfg"))
	t.Setenv("PLANE_CLI_API_KEY", canary)
	c := workItemCatalog(t)
	localInvoke(t, c, []string{"profile", "set", "dev-pm", "--base-url", s.URL, "--workspace", "demo", "--project", approved, "--role", "pm", "--default"}, 0)

	// BUG-S1.1-01 regression: --all must pass resolved profile project to page 2+ checks without PLANE_CLI_LOCAL_PROJECT.
	out := localInvoke(t, c, []string{"work-item", "list", "--scope", "project", "--all", "--max-pages", "3"}, 0)
	if calls.Load() != 2 || !strings.Contains(out, "页1") || !strings.Contains(out, "页2") {
		t.Fatalf("expected 2 paginated calls, got calls=%d out=%s", calls.Load(), out)
	}
}
