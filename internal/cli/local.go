package cli

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/httpx"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

// Set with -ldflags -X for the restricted artifact. No argv or environment
// override can switch that artifact back to the general-purpose command tree.
var localOnly string

func localMode() bool { return localOnly == "1" || os.Getenv("PLANE_CLI_LOCAL") != "" }

func localVersionAllowed(args []string) bool {
	if v := os.Getenv("PLANE_CLI_API_VERSION"); v != "" && v != "v1" {
		return false
	}
	for i, arg := range args {
		if arg == "--api-version" && (i+1 == len(args) || args[i+1] != "v1") {
			return false
		}
		if strings.HasPrefix(arg, "--api-version=") && arg != "--api-version=v1" {
			return false
		}
	}
	return true
}

func localAllowed(name string) bool {
	switch name {
	case "version", "commands", "schema", "project list", "work-item list", "work-item get", "work-item search", "work-item-comment list", "cycle list", "module list":
		return true
	}
	return false
}

// Give a specific diagnostic for known disabled operations. The actual
// boundary is the projected tree below, even for alternate Cobra spellings.
func localUnsupported(c spec.Catalog, args []string) bool {
	if len(args) > 0 && (args[0] == "schema" || args[0] == "help") {
		args = args[1:]
	}
	for _, d := range c.Commands {
		if len(args) >= len(d.Path) && slices.Equal(args[:len(d.Path)], d.Path) && !localAllowed(strings.Join(d.Path, " ")) {
			return true
		}
	}
	return false
}

// Project the embedded descriptors before Cobra registration, not after
// dispatch. Discovery and help therefore see the same capabilities as Run.
func localCatalog(c spec.Catalog) (spec.Catalog, error) {
	result := c
	result.Commands = nil
	for _, d := range c.Commands {
		name := strings.Join(d.Path, " ")
		if !localAllowed(name) {
			continue
		}
		if name == "work-item list" {
			d.Summary = "List work items in the approved project (--scope project)"
		}
		v, ok := d.Versions["v1"]
		if !ok || (!d.Local && (v.Method != "GET" || d.SideEffect != "read")) {
			continue
		}
		var schema map[string]any
		if err := json.Unmarshal(v.Schema, &schema); err != nil {
			return result, err
		}
		props := schema["properties"].(map[string]any)
		var flags []spec.Flag
		for _, f := range v.Flags {
			binding := strings.Split(f.Binding, "/")
			group := props[binding[1]].(map[string]any)
			properties := group["properties"].(map[string]any)
			field := properties[binding[2]].(map[string]any)
			switch f.Name {
			case "api-version":
				f.Description = "API v1 only"
				field["const"] = "v1"
				delete(field, "enum")
			case "workspace", "project", "base-url", "scope", "id", "work-item", "output", "timeout", "request-timeout", "dry-run", "cursor", "all", "per-page":
			case "max-pages":
				f.Description = "Required with --all (1..10)"
				field["maximum"] = 10
			case "cycle-view":
				f.Description = "current only (no pagination)"
				field["const"] = "current"
			case "search", "workspace-search", "project-id", "limit":
				f.Required = true
				group["required"] = []string{"search", "workspace_search", "project_id", "limit"}
				switch f.Name {
				case "workspace-search":
					f.Description = "Must be false"
					field["const"] = "false"
				case "limit":
					f.Description = "Search limit (1..100)"
					field["minimum"], field["maximum"] = 1, 100
				case "search":
					field["minLength"] = 1
				}
			default:
				delete(properties, binding[2])
				continue
			}
			flags = append(flags, f)
		}
		raw, err := json.Marshal(schema)
		if err != nil {
			return result, err
		}
		v.Flags, v.Schema = flags, raw
		d.Examples = nil
		d.Versions = map[string]spec.Variant{"v1": v}
		result.Commands = append(result.Commands, d)
	}
	return result, nil
}

var itemID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func checkLocalRequest(cmd *cobra.Command, r config.Resolved, method, target string, body []byte) error {
	denied := usageError(cmd, "Request outside approved local v1 read scope")
	u, err := url.Parse(target)
	if err != nil || method != "GET" || len(body) != 0 || u.Scheme+"://"+u.Host != r.BaseURL || u.User != nil || u.Fragment != "" {
		return denied
	}
	q := u.Query()
	w := "/api/v1/workspaces/" + r.Workspace + "/"
	p := w + "projects/" + r.Project + "/"
	var path string
	allowed := []string{"cursor", "per_page"}
	all, _ := cmd.Flags().GetBool("all")
	if all != cmd.Flags().Changed("max-pages") {
		return usageError(cmd, "Use --all together with --max-pages 1..10")
	}
	switch commandName(cmd) {
	case "project list":
		path = w + "projects/"
	case "work-item list":
		path = p + "work-items/"
	case "work-item get", "work-item-comment list":
		flag := "id"
		if commandName(cmd) == "work-item-comment list" {
			flag = "work-item"
		}
		id, _ := cmd.Flags().GetString(flag)
		if !itemID.MatchString(id) {
			return denied
		}
		path = p + "work-items/" + id + "/"
		if flag == "work-item" {
			path += "comments/"
		} else {
			allowed = nil
		}
	case "module list":
		path = p + "modules/"
	case "cycle list":
		path = p + "cycles/"
		if q.Has("cycle_view") {
			if all || q.Get("cycle_view") != "current" {
				return denied
			}
			allowed = []string{"cycle_view"}
		}
	case "work-item search":
		path = w + "work-items/search/"
		allowed = []string{"search", "workspace_search", "project_id", "limit"}
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 || strings.TrimSpace(q.Get("search")) == "" || q.Get("project_id") != r.Project || q.Get("workspace_search") != "false" {
			return denied
		}
	default:
		return denied
	}
	if u.EscapedPath() != path {
		return denied
	}
	for key, values := range q {
		if !slices.Contains(allowed, key) || len(values) != 1 {
			return denied
		}
	}
	return nil
}

// Reject accidental credential echoes even if JSON escapes hide the literal.
func localEcho(data []byte, key string) bool {
	if key == "" {
		return false
	}
	if bytes.Contains(data, []byte(key)) {
		return true
	}
	if !bytes.ContainsRune(data, '\\') {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		if s, ok := token.(string); ok && strings.Contains(s, key) {
			return true
		}
	}
}

// Keep raw numeric JSON values intact. Never interpret user-authored content
// as commands. Validate each page before rendering or committing a spool.
func checkLocalResponse(cmd *cobra.Command, response httpx.Response, query url.Values, project string) error {
	invalid := &output.Error{Code: "invalid_response", Message: "Unexpected local v1 response or project", Command: commandName(cmd), Exit: 5, APIVersion: "v1", HTTPStatus: response.Status}
	if response.Status != 200 || localEcho(response.Data, os.Getenv("PLANE_CLI_API_KEY")) {
		return invalid
	}
	type row struct {
		ID        string `json:"id"`
		Project   string `json:"project"`
		ProjectID string `json:"project_id"`
		Sequence  *int64 `json:"sequence_id"`
	}
	var rows []row
	switch commandName(cmd) {
	case "work-item search":
		var search struct {
			Issues []row `json:"issues"`
		}
		if json.Unmarshal(response.Data, &search) != nil {
			return invalid
		}
		rows = search.Issues
		for _, item := range rows {
			if item.ProjectID != project || item.Sequence == nil {
				return invalid
			}
		}
	case "work-item get":
		var item row
		id, _ := cmd.Flags().GetString("id")
		if json.Unmarshal(response.Data, &item) != nil || item.ID != id {
			return invalid
		}
		rows = []row{item}
	default:
		if query.Get("cycle_view") == "current" {
			if json.Unmarshal(response.Data, &rows) != nil {
				return invalid
			}
		} else {
			var page map[string]json.RawMessage
			if json.Unmarshal(response.Data, &page) != nil || json.Unmarshal(page["results"], &rows) != nil {
				return invalid
			}
			if _, _, err := nextPage(page, "v1", query); err != nil {
				return invalid
			}
		}
	}
	if rows == nil {
		return invalid
	}
	for _, item := range rows {
		if !itemID.MatchString(item.ID) || (item.Project != "" && item.Project != project) || (item.ProjectID != "" && item.ProjectID != project) {
			return invalid
		}
	}
	return nil
}
