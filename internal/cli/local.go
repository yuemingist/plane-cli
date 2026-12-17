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

func localMode() bool {
	return localOnly == "1" || localOnly == "rw" || os.Getenv("PLANE_CLI_LOCAL") != ""
}

// LocalBuildMetadata distinguishes locked/local builds from upstream binaries in version output.
func LocalBuildMetadata() (string, string) {
	if localOnly == "1" {
		return "local-v1-readonly", "yuemingist/plane-cli"
	}
	if localOnly == "rw" {
		return "local-v1-controlled", "yuemingist/plane-cli"
	}
	if v := os.Getenv("PLANE_CLI_LOCAL"); v != "" {
		if v == "rw" {
			return "env-local-v1-controlled", "yuemingist/plane-cli"
		}
		return "env-local-v1-readonly", "yuemingist/plane-cli"
	}
	return "", ""
}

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
	case "version", "commands", "schema",
		"profile list", "profile show", "profile set", "profile use", "profile remove",
		"user me",
		"project list", "project get", "project summary",
		"member workspace list", "member project list", "member project get",
		"state list", "state get",
		"label list", "label get",
		"estimate get", "estimate point list",
		"work-item list", "work-item get", "work-item get-by-identifier", "work-item search",
		"work-item-comment list", "work-item-comment get",
		"work-item-activity list", "work-item-activity get",
		"work-item-link list", "work-item-link get",
		"work-item-relation list",
		"cycle list", "cycle get", "cycle list-archived", "cycle list-work-items",
		"module list", "module get", "module list-archived", "module list-work-items",
		"milestone list", "milestone get", "milestone list-work-items",
		"invitation list", "invitation get",
		"intake list", "intake get",
		"attachment list", "workspace-asset get",
		"sticky list", "sticky get":
		return true
	}
	return localCustomReadAllowed(name) || (localWriteCapable() && localWriteAllowed(name))
}

// Give a specific diagnostic for known disabled operations. The actual
// boundary is the projected tree below, even for alternate Cobra spellings.
func localUnsupported(c spec.Catalog, args []string) bool {
	var pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "--") {
			name := strings.TrimPrefix(arg, "--")
			if idx := strings.IndexByte(name, '='); idx >= 0 {
				continue
			}
			switch name {
			case "profile", "role", "api-version", "workspace", "project", "base-url", "connection", "auth-mode", "credential-backend", "timeout", "request-timeout", "ca-file", "output", "scope", "id", "work-item", "identifier", "estimate", "type-id", "property-id", "view-id", "page-id", "template-id", "anchor", "dashboard-id", "widget-id", "rule-id", "webhook-id", "date-from", "date-to", "project-ids", "group-by", "bucket", "if-match", "blocking", "blocking-in", "blocked-by", "blocked-by-in", "relates-to", "relates-to-in", "parent-id", "parent-id-in", "workflow-id", "workflow-id-in", "cursor", "per-page", "max-pages", "cycle-view", "search", "workspace-search", "project-id", "limit", "if-unmodified-since", "body-file", "name", "description-html", "priority", "comment-html", "access", "external-source", "external-id", "parent", "title", "url", "color", "cycle", "cycles", "description", "epics", "file", "group", "intakes", "module", "modules", "output-file", "pages", "secret-output-file", "type", "views", "work-item-types":
				if i+1 < len(args) {
					i++
				}
			}
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if len(pos) == 0 && (arg == "schema" || arg == "help") {
			continue
		}
		pos = append(pos, arg)
	}
	for _, d := range c.Commands {
		if len(pos) >= len(d.Path) && slices.Equal(pos[:len(d.Path)], d.Path) && !localAllowed(strings.Join(d.Path, " ")) {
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
		if _, isCustom := findCustomSpec(name); isCustom {
			continue
		}
		if name == "work-item list" {
			d.Summary = "列出批准项目的工作项（--scope project，仅只读）"
		} else {
			d.Summary = localChineseSummary(name, d.Summary)
		}
		v, ok := d.Versions["v1"]
		if !ok && name == "project summary" {
			if v2, hasV2 := d.Versions["v2"]; hasV2 {
				v = v2
				v.Route = strings.Replace(v.Route, "/api/v2/", "/api/v1/", 1)
				ok = true
			}
		}
		if !ok || (!d.Local && (v.Method != "GET" || d.SideEffect != "read") && !(localWriteCapable() && localWriteAllowed(name))) {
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
				f.Description = "仅支持 API v1（API v1 only）"
				field["const"] = "v1"
				delete(field, "enum")
			case "workspace":
				f.Description = "工作区 slug（须与当前批准配置一致）"
			case "project":
				f.Description = "项目 UUID（须与当前批准配置一致）"
			case "base-url":
				f.Description = "实例根地址（须与当前批准配置一致）"
			case "scope":
				f.Description = "读取范围（仅支持 project）"
				field["const"] = "project"
				delete(field, "enum")
			case "id":
				f.Description = "目标资源 UUID"
			case "identifier":
				f.Description = "工作项编号（如 CLIA-1）"
			case "estimate":
				f.Description = "估算体系 UUID"
			case "work-item":
				f.Description = "工作项 UUID"
			case "output":
				f.Description = "输出格式（json 或 table）"
			case "timeout":
				f.Description = "命令总超时（如 30s、5m）"
			case "request-timeout":
				f.Description = "单次 HTTP 请求超时（如 10s、30s）"
			case "dry-run":
				f.Description = "仅预览请求目标，不发送网络请求"
			case "cursor":
				f.Description = "分页游标（以上一页 next_cursor 继续）"
			case "all":
				f.Description = "自动聚合多页（须配合 --max-pages 1..10）"
			case "per-page":
				f.Description = "每页返回条数"
			case "retry-on-429":
				f.Description = "遇到 429 限流时按 Retry-After 退避重试 1 次（仅只读）"
			case "max-pages":
				f.Description = "配合 --all 的最大页数（1..10）"
				field["maximum"] = 10
			case "cycle-view":
				f.Description = "周期视图筛选（仅支持 current，不分页）"
				field["const"] = "current"
			case "workspace-search", "project-id", "limit":
				f.Required = true
				group["required"] = []string{"search", "workspace_search", "project_id", "limit"}
				switch f.Name {
				case "workspace-search":
					f.Description = "必须为 false（禁止跨项目检索）"
					field["const"] = "false"
				case "limit":
					f.Description = "检索条数上限（1..100）"
					field["minimum"], field["maximum"] = 1, 100
				case "project-id":
					f.Description = "批准的项目 UUID（须与当前配置一致）"
				}
			case "search":
				if name == "work-item search" {
					f.Required = true
					group["required"] = []string{"search", "workspace_search", "project_id", "limit"}
					f.Description = "非空检索关键词（匹配标题/编号/项目标识）"
					field["minLength"] = 1
				} else {
					delete(properties, binding[2])
					continue
				}
			case "yes", "body-file", "name", "description-html", "priority", "comment-html", "access", "external-source", "external-id", "parent", "title", "url",
				"color", "cycle", "cycles", "default", "description", "epics", "file", "group", "intakes", "is-triage", "module", "modules", "output-file", "overwrite", "pages", "secret-output-file", "template-id", "type", "views", "work-item-types":
				if !(localWriteCapable() && localWriteAllowed(name)) {
					delete(properties, binding[2])
					continue
				}
				if f.Name == "yes" {
					f.Description = "显式确认执行受控写操作（未带 --dry-run 时必填）"
				}
			default:
				delete(properties, binding[2])
				continue
			}
			flags = append(flags, f)
		}
		if !d.Local {
			if flagsGroup, ok := props["flags"].(map[string]any); ok {
				if flagProps, ok := flagsGroup["properties"].(map[string]any); ok {
					flagProps["profile"] = map[string]any{"type": "string", "minLength": 1}
					flagProps["role"] = map[string]any{"type": "string", "enum": []string{"owner", "pm", "product", "tech", "fe", "be", "qa", "ops"}}
					flags = append(flags,
						spec.Flag{Name: "profile", Type: "string", Binding: "/flags/profile", Description: "指定日常配置 profile 名称"},
						spec.Flag{Name: "role", Type: "string", Binding: "/flags/role", Description: "核对当前执行角色（owner/pm/product/tech/fe/be/qa/ops）"},
					)
					if localWriteCapable() && localWriteAllowed(name) {
						flagProps["if-unmodified-since"] = map[string]any{"type": "string", "minLength": 1}
						flags = append(flags,
							spec.Flag{Name: "if-unmodified-since", Type: "string", Binding: "/flags/if-unmodified-since", Description: "乐观并发前置校验：期望目标当前 updated_at"},
						)
						if _, hasYes := flagProps["yes"]; !hasYes {
							flagProps["yes"] = map[string]any{"type": "boolean"}
							flags = append(flags,
								spec.Flag{Name: "yes", Type: "boolean", Binding: "/flags/yes", Description: "显式确认执行受控写操作（未带 --dry-run 时必填）"},
							)
						}
					}
				}
			}
		}
		if name == "work-item list" {
			relationFlags := []string{"blocking", "blocking-in", "blocked-by", "blocked-by-in", "relates-to", "relates-to-in", "parent-id", "parent-id-in", "workflow-id", "workflow-id-in"}
			if qGroup, ok := props["query"].(map[string]any); ok {
				if qProps, ok := qGroup["properties"].(map[string]any); ok {
					for _, rf := range relationFlags {
						qk := strings.ReplaceAll(rf, "-", "_")
						qProps[qk] = map[string]any{"type": "string", "minLength": 1}
						flags = append(flags, spec.Flag{Name: rf, Type: "string", Binding: "/query/" + qk, Description: "关系过滤参数 " + qk})
					}
				}
			}
		}
		if (name == "work-item create" || name == "work-item update") && localWriteCapable() {
			if bGroup, ok := props["body"].(map[string]any); ok {
				if bProps, ok := bGroup["properties"].(map[string]any); ok {
					bProps["issue_property_values"] = map[string]any{"type": "object", "additionalProperties": true}
				}
			}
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
	result.Commands = append(result.Commands, localProfileCommands()...)
	result.Commands = append(result.Commands, localCustomCommands()...)
	return result, nil
}

func localChineseSummary(name, fallback string) string {
	switch name {
	case "version":
		return "输出结构化版本与来源元数据"
	case "commands":
		return "列出本机只读模式允许的命令目录"
	case "schema":
		return "查看指定命令的离线输入输出结构"
	case "user me":
		return "查看当前 API Key 对应的个人账号信息"
	case "project list":
		return "列出当前工作区内可见项目"
	case "project get":
		return "读取批准项目的详细配置"
	case "project summary":
		return "读取批准项目的统计摘要计数"
	case "member workspace list":
		return "列出当前工作区成员列表"
	case "member project list":
		return "列出批准项目成员列表"
	case "member project get":
		return "按成员记录 UUID 读取批准项目成员详情"
	case "state list":
		return "列出批准项目的工作流状态列表"
	case "state get":
		return "读取批准项目的单个工作流状态详情"
	case "label list":
		return "列出批准项目的标签列表"
	case "label get":
		return "读取批准项目的单个标签详情"
	case "estimate get":
		return "读取批准项目的估算体系定义"
	case "estimate point list":
		return "列出批准项目指定估算体系的点数值列表"
	case "work-item get":
		return "按 UUID 读取批准项目中的单条工作项详情"
	case "work-item get-by-identifier":
		return "按工作项编号读取批准项目中的单条工作项详情"
	case "work-item search":
		return "按关键词或整数编号检索批准项目工作项"
	case "work-item-comment list":
		return "列出批准项目中指定工作项的评论列表"
	case "work-item-comment get":
		return "读取批准项目中指定工作项的单条评论详情"
	case "work-item-activity list":
		return "列出批准项目中指定工作项的活动历史"
	case "work-item-activity get":
		return "读取批准项目中指定工作项的单条活动历史详情"
	case "work-item-link list":
		return "列出批准项目中指定工作项的外部链接列表"
	case "work-item-link get":
		return "读取批准项目中指定工作项的单条外部链接详情"
	case "work-item-relation list":
		return "列出批准项目中指定工作项的关联关系清单"
	case "cycle list":
		return "列出批准项目的周期列表（current 仅返回数组）"
	case "module list":
		return "列出批准项目的模块列表"
	case "work-item create":
		return "【受控写】在批准项目创建工作项（需 --yes 或 --dry-run）"
	case "work-item update":
		return "【受控写】更新批准项目指定工作项（支持 --if-unmodified-since）"
	case "work-item-comment create":
		return "【受控写】在批准项目指定工作项发表评论（需 --yes 或 --dry-run）"
	case "work-item-comment update":
		return "【受控写】更新批准项目指定工作项评论（支持 --if-unmodified-since）"
	case "work-item-link create":
		return "【受控写】为批准项目指定工作项添加外部链接"
	case "work-item-link update":
		return "【受控写】更新批准项目指定工作项的外部链接"
	case "work-item-link delete":
		return "【受控写】删除批准项目指定工作项的外部链接"
	case "work-item-relation create":
		return "【受控写】为批准项目指定工作项建立关联关系"
	case "work-item-relation remove":
		return "【受控写】解除批准项目指定工作项的关联关系"
	default:
		return fallback
	}
}

var (
	itemID  = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	identRE = regexp.MustCompile(`^[A-Za-z0-9_]+-[0-9]+$`)
)

func checkLocalRequest(cmd *cobra.Command, r config.Resolved, method, target string, body []byte) error {
	denied := usageError(cmd, "请求超出批准的本机 v1 安全范围，已拦截且未发送网络请求")
	u, err := url.Parse(target)
	baseU, baseErr := url.Parse(r.BaseURL)
	if err != nil || baseErr != nil || u.Scheme != baseU.Scheme || u.Host != baseU.Host || u.User != nil || u.Fragment != "" {
		return denied
	}
	name := commandName(cmd)
	isWrite := method != "GET"
	if isWrite {
		if !localWriteCapable() || !localWriteAllowed(name) {
			return denied
		}
	} else if len(body) != 0 {
		return denied
	}
	basePrefix := strings.TrimRight(baseU.EscapedPath(), "/")
	q := u.Query()
	w := "/api/v1/workspaces/" + r.Workspace + "/"
	p := w + "projects/" + r.Project + "/"
	var path string
	allowed := []string{"cursor", "per_page"}
	all, _ := cmd.Flags().GetBool("all")
	if all != cmd.Flags().Changed("max-pages") {
		return usageError(cmd, "Use --all together with --max-pages 1..10")
	}
	if handled, err := localCustomCheckRequest(cmd, r, method, basePrefix, u.EscapedPath(), q, body); handled {
		return err
	}
	switch name {
	case "user me":
		path = "/api/v1/users/me/"
		allowed = nil
	case "project list":
		path = w + "projects/"
	case "project get", "project summary":
		id, _ := cmd.Flags().GetString("id")
		if !itemID.MatchString(id) || id != r.Project {
			return denied
		}
		path = p
		if name == "project summary" {
			path += "summary/"
		}
		allowed = nil
	case "project create":
		if method != "POST" || len(body) == 0 {
			return denied
		}
		path = w + "projects/"
		allowed = nil
	case "project update":
		id, _ := cmd.Flags().GetString("id")
		if method != "PATCH" || !itemID.MatchString(id) || id != r.Project || len(body) == 0 {
			return denied
		}
		path = p
		allowed = nil
	case "member workspace list":
		path = w + "members/"
		allowed = nil
	case "member project list", "member project create":
		path = p + "project-members/"
		if method == "POST" && len(body) == 0 {
			return denied
		}
		allowed = nil
	case "member project get", "member project update", "member project delete":
		id, _ := cmd.Flags().GetString("id")
		if !itemID.MatchString(id) {
			return denied
		}
		path = p + "project-members/" + id + "/"
		if (method == "PATCH" && len(body) == 0) || (method == "DELETE" && len(body) != 0) {
			return denied
		}
		allowed = nil
	case "invitation list", "invitation create":
		path = w + "invitations/"
		if method == "POST" && len(body) == 0 {
			return denied
		}
		allowed = nil
	case "invitation get", "invitation update", "invitation delete":
		id, _ := cmd.Flags().GetString("id")
		if !itemID.MatchString(id) {
			return denied
		}
		path = w + "invitations/" + id + "/"
		if (method == "PATCH" && len(body) == 0) || (method == "DELETE" && len(body) != 0) {
			return denied
		}
		allowed = nil
	case "state list", "state get", "state create", "state update":
		if scope, _ := cmd.Flags().GetString("scope"); scope != "project" {
			return denied
		}
		path = p + "states/"
		switch name {
		case "state create":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			allowed = nil
		case "state get", "state update":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
			if name == "state update" && (method != "PATCH" || len(body) == 0) {
				return denied
			}
			allowed = nil
		}
	case "label list", "label get", "label create", "label update":
		path = p + "labels/"
		switch name {
		case "label create":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			allowed = nil
		case "label get", "label update":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
			if name == "label update" && (method != "PATCH" || len(body) == 0) {
				return denied
			}
			allowed = nil
		}
	case "estimate get", "estimate create", "estimate update":
		path = p + "estimates/"
		if (method == "POST" || method == "PATCH") && len(body) == 0 {
			return denied
		}
		allowed = nil
	case "estimate point list", "estimate point create", "estimate point update":
		est, _ := cmd.Flags().GetString("estimate")
		if !itemID.MatchString(est) {
			return denied
		}
		path = p + "estimates/" + est + "/estimate-points/"
		if name == "estimate point create" {
			if method != "POST" || len(body) == 0 {
				return denied
			}
		} else if name == "estimate point update" {
			id, _ := cmd.Flags().GetString("id")
			if method != "PATCH" || !itemID.MatchString(id) || len(body) == 0 {
				return denied
			}
			path += id + "/"
		}
		allowed = nil
	case "work-item list":
		path = p + "work-items/"
		allowed = append(allowed, "blocking", "blocking__in", "blocked_by", "blocked_by__in", "relates_to", "relates_to__in", "parent_id", "parent_id__in", "workflow_id", "workflow_id__in")
	case "work-item create":
		if method != "POST" || len(body) == 0 {
			return denied
		}
		path = p + "work-items/"
		allowed = nil
	case "work-item update":
		id, _ := cmd.Flags().GetString("id")
		if method != "PATCH" || !itemID.MatchString(id) || len(body) == 0 {
			return denied
		}
		path = p + "work-items/" + id + "/"
		allowed = nil
	case "work-item get-by-identifier":
		ident, _ := cmd.Flags().GetString("identifier")
		if !identRE.MatchString(ident) {
			return denied
		}
		path = w + "work-items/" + ident + "/"
		allowed = nil
	case "work-item get":
		id, _ := cmd.Flags().GetString("id")
		if !itemID.MatchString(id) {
			return denied
		}
		path = p + "work-items/" + id + "/"
		allowed = nil
	case "work-item-comment list", "work-item-comment get",
		"work-item-comment create", "work-item-comment update",
		"work-item-activity list", "work-item-activity get",
		"work-item-link list", "work-item-link get",
		"work-item-link create", "work-item-link update", "work-item-link delete",
		"work-item-relation list", "work-item-relation create", "work-item-relation remove":
		wi, _ := cmd.Flags().GetString("work-item")
		if !itemID.MatchString(wi) {
			return denied
		}
		var sub string
		switch {
		case strings.HasPrefix(name, "work-item-comment"):
			sub = "comments/"
		case strings.HasPrefix(name, "work-item-activity"):
			sub = "activities/"
		case strings.HasPrefix(name, "work-item-link"):
			sub = "links/"
		case strings.HasPrefix(name, "work-item-relation"):
			sub = "relations/"
			if name == "work-item-relation remove" {
				sub = "relations/remove/"
			}
			allowed = nil
		}
		path = p + "work-items/" + wi + "/" + sub
		switch {
		case strings.HasSuffix(name, " get"):
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
			allowed = nil
		case strings.HasSuffix(name, " create"), name == "work-item-relation remove":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			allowed = nil
		case strings.HasSuffix(name, " update"):
			id, _ := cmd.Flags().GetString("id")
			if method != "PATCH" || !itemID.MatchString(id) || len(body) == 0 {
				return denied
			}
			path += id + "/"
			allowed = nil
		case strings.HasSuffix(name, " delete"):
			id, _ := cmd.Flags().GetString("id")
			if method != "DELETE" || !itemID.MatchString(id) || len(body) != 0 {
				return denied
			}
			path += id + "/"
			allowed = nil
		}
	case "work-item set-milestone":
		wi, _ := cmd.Flags().GetString("work-item")
		if method != "PUT" || !itemID.MatchString(wi) || len(body) == 0 {
			return denied
		}
		path = p + "work-items/" + wi + "/milestone/"
		allowed = nil
	case "cycle list", "cycle get", "cycle create", "cycle update",
		"cycle list-archived", "cycle archive", "cycle unarchive",
		"cycle list-work-items", "cycle add-work-items", "cycle remove-work-item", "cycle transfer-work-items":
		switch name {
		case "cycle list":
			path = p + "cycles/"
			if q.Has("cycle_view") {
				if all || q.Get("cycle_view") != "current" {
					return denied
				}
				allowed = []string{"cycle_view"}
			}
		case "cycle create":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			path = p + "cycles/"
			allowed = nil
		case "cycle list-archived":
			path = p + "archived-cycles/"
		case "cycle get", "cycle update":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path = p + "cycles/" + id + "/"
			if name == "cycle update" && (method != "PATCH" || len(body) == 0) {
				return denied
			}
			allowed = nil
		case "cycle archive":
			id, _ := cmd.Flags().GetString("id")
			if method != "POST" || !itemID.MatchString(id) {
				return denied
			}
			path = p + "cycles/" + id + "/archive/"
			allowed = nil
		case "cycle unarchive":
			id, _ := cmd.Flags().GetString("id")
			if method != "DELETE" || !itemID.MatchString(id) {
				return denied
			}
			path = p + "archived-cycles/" + id + "/unarchive/"
			allowed = nil
		case "cycle list-work-items", "cycle add-work-items":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path = p + "cycles/" + id + "/cycle-issues/"
			if name == "cycle add-work-items" {
				if method != "POST" || len(body) == 0 {
					return denied
				}
				allowed = nil
			}
		case "cycle remove-work-item":
			cyc, _ := cmd.Flags().GetString("cycle")
			id, _ := cmd.Flags().GetString("id")
			if method != "DELETE" || !itemID.MatchString(cyc) || !itemID.MatchString(id) {
				return denied
			}
			path = p + "cycles/" + cyc + "/cycle-issues/" + id + "/"
			allowed = nil
		case "cycle transfer-work-items":
			id, _ := cmd.Flags().GetString("id")
			if method != "POST" || !itemID.MatchString(id) || len(body) == 0 {
				return denied
			}
			path = p + "cycles/" + id + "/transfer-issues/"
			allowed = nil
		}
	case "module list", "module get", "module create", "module update",
		"module list-archived", "module archive", "module unarchive",
		"module list-work-items", "module add-work-items", "module remove-work-item":
		switch name {
		case "module list":
			path = p + "modules/"
		case "module create":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			path = p + "modules/"
			allowed = nil
		case "module list-archived":
			path = p + "archived-modules/"
		case "module get", "module update":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path = p + "modules/" + id + "/"
			if name == "module update" && (method != "PATCH" || len(body) == 0) {
				return denied
			}
			allowed = nil
		case "module archive":
			id, _ := cmd.Flags().GetString("id")
			if method != "POST" || !itemID.MatchString(id) {
				return denied
			}
			path = p + "modules/" + id + "/archive/"
			allowed = nil
		case "module unarchive":
			id, _ := cmd.Flags().GetString("id")
			if method != "DELETE" || !itemID.MatchString(id) {
				return denied
			}
			path = p + "archived-modules/" + id + "/unarchive/"
			allowed = nil
		case "module list-work-items", "module add-work-items":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path = p + "modules/" + id + "/module-issues/"
			if name == "module add-work-items" {
				if method != "POST" || len(body) == 0 {
					return denied
				}
				allowed = nil
			}
		case "module remove-work-item":
			mod, _ := cmd.Flags().GetString("module")
			id, _ := cmd.Flags().GetString("id")
			if method != "DELETE" || !itemID.MatchString(mod) || !itemID.MatchString(id) {
				return denied
			}
			path = p + "modules/" + mod + "/module-issues/" + id + "/"
			allowed = nil
		}
	case "milestone list", "milestone create", "milestone get", "milestone update", "milestone delete", "milestone list-work-items":
		path = p + "milestones/"
		switch name {
		case "milestone create":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			allowed = nil
		case "milestone get", "milestone update", "milestone delete":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
			if (name == "milestone update" && (method != "PATCH" || len(body) == 0)) || (name == "milestone delete" && method != "DELETE") {
				return denied
			}
			allowed = nil
		case "milestone list-work-items":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/work-items/"
		}
	case "intake list", "intake create", "intake get", "intake update", "intake delete":
		path = p + "intake-issues/"
		switch name {
		case "intake create":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			allowed = nil
		case "intake get", "intake update", "intake delete":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
			if (name == "intake update" && (method != "PATCH" || len(body) == 0)) || (name == "intake delete" && method != "DELETE") {
				return denied
			}
			allowed = nil
		}
	case "sticky list", "sticky create", "sticky get", "sticky update", "sticky delete":
		path = w + "stickies/"
		switch name {
		case "sticky create":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			allowed = nil
		case "sticky get", "sticky update", "sticky delete":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
			if (name == "sticky update" && (method != "PATCH" || len(body) == 0)) || (name == "sticky delete" && method != "DELETE") {
				return denied
			}
			allowed = nil
		}
	case "attachment list", "attachment create-upload", "attachment confirm-upload", "attachment delete":
		wi, _ := cmd.Flags().GetString("work-item")
		if !itemID.MatchString(wi) {
			return denied
		}
		path = p + "work-items/" + wi + "/attachments/"
		switch name {
		case "attachment create-upload":
			if method != "POST" || len(body) == 0 {
				return denied
			}
			allowed = nil
		case "attachment confirm-upload", "attachment delete":
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
			if (name == "attachment confirm-upload" && method != "PATCH") || (name == "attachment delete" && method != "DELETE") {
				return denied
			}
			allowed = nil
		}
	case "user-asset create-upload", "user-asset confirm-upload", "user-asset delete":
		path = "/api/v1/assets/user-assets/"
		if name != "user-asset create-upload" {
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
		}
		allowed = nil
	case "workspace-asset get", "workspace-asset create-upload", "workspace-asset confirm-upload":
		path = w + "assets/"
		if name != "workspace-asset create-upload" {
			id, _ := cmd.Flags().GetString("id")
			if !itemID.MatchString(id) {
				return denied
			}
			path += id + "/"
		}
		allowed = nil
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
	if u.EscapedPath() != basePrefix+path {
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
	if localEcho(response.Data, os.Getenv("PLANE_CLI_API_KEY")) {
		return invalid
	}
	if handled, err := localCustomValidateResponse(cmd, response, project, query); handled {
		return err
	}
	name := commandName(cmd)
	switch name {
	case "work-item-link delete", "work-item-relation remove",
		"member project delete", "invitation delete",
		"cycle delete", "cycle archive", "cycle unarchive", "cycle remove-work-item",
		"module delete", "module archive", "module unarchive", "module remove-work-item",
		"milestone delete", "intake delete", "sticky delete",
		"attachment delete", "user-asset delete":
		if response.Status != 204 {
			return invalid
		}
		return nil
	case "attachment confirm-upload", "user-asset confirm-upload", "workspace-asset confirm-upload":
		if response.Status != 204 && response.Status != 200 {
			return invalid
		}
		return nil
	case "work-item create", "work-item-comment create", "work-item-link create",
		"work-item update", "work-item-comment update", "work-item-link update",
		"project create", "project update",
		"member project create", "member project update",
		"invitation create", "invitation update",
		"state create", "state update",
		"label create", "label update",
		"estimate create", "estimate update",
		"estimate point update",
		"cycle create", "cycle update",
		"module create", "module update",
		"milestone create", "milestone update",
		"intake create", "intake update",
		"sticky create", "sticky update":
		want := 200
		if strings.HasSuffix(name, " create") {
			want = 201
		}
		if name == "intake create" || name == "intake update" {
			// Plane intake-issues returns 201/200; verify id without requiring top-level project match when nested under issue_detail.
			if response.Status != want {
				return invalid
			}
			return nil
		}
		if name == "state create" {
			if response.Status != 200 && response.Status != 201 {
				return invalid
			}
		} else if response.Status != want {
			return invalid
		}
		var obj struct {
			ID        string `json:"id"`
			Project   string `json:"project"`
			ProjectID string `json:"project_id"`
		}
		if json.Unmarshal(response.Data, &obj) != nil {
			return invalid
		}
		if name != "module update" && !itemID.MatchString(obj.ID) {
			return invalid
		}
		if name != "project create" && ((obj.Project != "" && obj.Project != project) || (obj.ProjectID != "" && obj.ProjectID != project)) {
			return invalid
		}
		return nil
	case "attachment create-upload", "user-asset create-upload", "workspace-asset create-upload":
		if response.Status != 201 && response.Status != 200 {
			return invalid
		}
		var up struct {
			AssetID string `json:"asset_id"`
		}
		if json.Unmarshal(response.Data, &up) != nil || !itemID.MatchString(up.AssetID) {
			return invalid
		}
		return nil
	case "work-item set-milestone":
		if response.Status != 200 {
			return invalid
		}
		var linkResp struct {
			IssueID string `json:"issue_id"`
		}
		if json.Unmarshal(response.Data, &linkResp) != nil || !itemID.MatchString(linkResp.IssueID) {
			return invalid
		}
		return nil
	case "cycle transfer-work-items":
		if response.Status != 200 {
			return invalid
		}
		return nil
	case "cycle add-work-items", "module add-work-items":
		if response.Status != 200 && response.Status != 201 {
			return invalid
		}
		return nil
	case "work-item-relation create", "estimate point create":
		if response.Status != 201 {
			return invalid
		}
		var items []struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(response.Data, &items) != nil || items == nil {
			return invalid
		}
		for _, it := range items {
			if !itemID.MatchString(it.ID) {
				return invalid
			}
		}
		return nil
	}
	if response.Status != 200 {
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
	case "work-item get-by-identifier":
		var item row
		if json.Unmarshal(response.Data, &item) != nil || !itemID.MatchString(item.ID) || (item.Project != project && item.ProjectID != project) {
			return invalid
		}
		rows = []row{item}
	case "user me":
		var item row
		if json.Unmarshal(response.Data, &item) != nil || !itemID.MatchString(item.ID) {
			return invalid
		}
		return nil
	case "project summary":
		var summary struct {
			ID     string         `json:"id"`
			Counts map[string]any `json:"counts"`
		}
		if json.Unmarshal(response.Data, &summary) != nil || summary.ID != project || summary.Counts == nil {
			return invalid
		}
		return nil
	case "project get", "member project get", "state get", "label get",
		"estimate get", "work-item-comment get", "work-item-activity get", "work-item-link get",
		"cycle get", "module get", "milestone get", "invitation get", "intake get", "sticky get", "workspace-asset get":
		var item row
		if json.Unmarshal(response.Data, &item) != nil || !itemID.MatchString(item.ID) {
			return invalid
		}
		if name != "estimate get" && name != "member project get" {
			id, _ := cmd.Flags().GetString("id")
			if item.ID != id {
				return invalid
			}
		}
		rows = []row{item}
	case "member workspace list", "member project list", "estimate point list", "invitation list":
		if json.Unmarshal(response.Data, &rows) != nil {
			return invalid
		}
	case "work-item-relation list":
		type relItem struct {
			ProjectID string `json:"project_id"`
			IssueID   string `json:"issue_id"`
		}
		var rels map[string][]relItem
		if json.Unmarshal(response.Data, &rels) != nil || rels == nil {
			return invalid
		}
		for _, list := range rels {
			for _, rel := range list {
				if !itemID.MatchString(rel.ProjectID) || !itemID.MatchString(rel.IssueID) {
					return invalid
				}
			}
		}
		return nil
	default:
		trimmed := bytes.TrimSpace(response.Data)
		if query.Get("cycle_view") == "current" || (len(trimmed) > 0 && trimmed[0] == '[') {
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
