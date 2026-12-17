package cli

import (
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

// QueryBinding supplies the exact wire name to the schema, URL binder and
// final request allowlist. No arbitrary query passthrough is supported.
type QueryBinding struct {
	Flag, WireKey string
	Schema        fields
	Description   string
}

func (q QueryBinding) flag() spec.Flag {
	return spec.Flag{Name: q.Flag, Binding: "/query/" + q.WireKey, Type: q.Schema["type"].(string), Description: q.Description}
}
func workItemQueries() []QueryBinding {
	var result []QueryBinding
	for _, key := range []string{"blocking", "blocked_by", "relates_to", "parent_id", "workflow_id"} {
		flag := strings.ReplaceAll(key, "_", "-")
		result = append(result, QueryBinding{flag, key, uuidField(), "关系筛选 UUID"}, QueryBinding{flag + "-in", key + "__in", fields{"type": "string", "pattern": "^" + uuidPattern + "(," + uuidPattern + "){0,49}$"}, "关系筛选，逗号分隔 1..50 个 UUID"})
	}
	for _, key := range []string{"state", "priority", "assignee", "label"} {
		rule := uuidField()
		if key == "priority" {
			rule = priority()
		}
		result = append(result, QueryBinding{key, key, rule, "按 " + key + " 筛选（需支持该过滤器的 v1 服务端；旧版可能忽略）"})
	}
	return result
}
func customQueries(sp customSpec) []QueryBinding {
	var result []QueryBinding
	for _, f := range sp.QueryFlags {
		key := strings.ReplaceAll(f, "-", "_")
		rule := nonempty(0)
		if f == "per-page" || f == "limit" {
			rule = intRange(1, 100)
		}
		if f == "search" && sp.Handler == "search-results" {
			key = "q"
		}
		result = append(result, QueryBinding{f, key, rule, "查询参数 " + key})
	}
	return result
}
func parseOffsetCursorPageSize(cur string) (uint64, bool) {
	parts := strings.Split(cur, ":")
	if len(parts) != 3 {
		return 0, false
	}
	var vals [3]uint64
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 63)
		if err != nil {
			return 0, false
		}
		vals[i] = n
	}
	if vals[0] < 1 || vals[2] > 1 {
		return 0, false
	}
	return vals[0], true
}

func checkLocalCursorPerPage(cmd *cobra.Command, name string, q url.Values) error {
	if name == "search results" || len(q) == 0 {
		return nil
	}
	cur := q.Get("cursor")
	size := q.Get("per_page")
	if cur == "" || size == "" {
		return nil
	}
	curSize, ok := parseOffsetCursorPageSize(cur)
	if !ok {
		return nil
	}
	want, err := strconv.ParseUint(size, 10, 63)
	if err != nil || want != curSize {
		return usageError(cmd, "分页 --cursor 页长与 --per-page 不一致")
	}
	return nil
}

func notificationQuery(cmd *cobra.Command, q url.Values, all bool) (url.Values, error) {
	if q == nil {
		q = url.Values{}
	}
	size := q.Get("per_page")
	if cur := q.Get("cursor"); cur != "" {
		curSize, ok := parseOffsetCursorPageSize(cur)
		if !ok || curSize > 100 {
			return nil, usageError(cmd, "通知分页游标无效")
		}
		if size != "" {
			want, err := strconv.ParseUint(size, 10, 63)
			if err != nil || want != curSize {
				return nil, usageError(cmd, "通知分页 --cursor 页长与 --per-page 不一致")
			}
		} else {
			q.Set("per_page", strconv.FormatUint(curSize, 10))
		}
	} else if size != "" || all {
		if size == "" {
			size = "50"
		}
		q.Set("per_page", size)
		q.Set("cursor", size+":0:0")
	}
	return q, nil
}

func addShortcuts(name string, v *spec.Variant, body fields) {
	var keys string
	switch name {
	case "work-item create", "work-item update":
		keys = "state type_id assignees labels start_date target_date parent estimate_point external_id external_source description"
		if name == "work-item create" {
			keys += " is_draft"
		}
	case "work-item-comment create", "work-item-comment update":
		keys = "comment"
	case "worklog create", "worklog update":
		keys = "duration_minutes date description"
	case "cycle create", "cycle update":
		keys = "name description start_date end_date owned_by timezone external_id external_source"
	case "module create", "module update":
		keys = "name description status start_date target_date lead members external_id external_source"
	case "milestone create", "milestone update":
		keys = "title target_date external_id external_source"
	case "cycle add-work-items", "module add-work-items":
		keys = "issues"
	case "cycle transfer-work-items":
		keys = "new_cycle_id"
	case "work-item set-milestone":
		keys = "milestone_id"
	case "work-item-relation create":
		keys = "relation_type issues"
	case "work-item-relation remove":
		keys = "related_issue"
	case "sticky create", "sticky update":
		keys = "description"
	default:
		return
	}
	props := body["properties"].(fields)
	if strings.HasSuffix(name, " update") {
		body["minProperties"] = 1
	}
	for _, key := range strings.Fields(keys) {
		f := spec.Flag{Name: strings.ReplaceAll(key, "_", "-"), Type: "string", Description: "请求体字段 " + key}
		switch key {
		case "issues", "assignees", "labels", "members":
			f.Encoding = "uuid_csv"
			f.Description += "（逗号分隔 UUID；清空须用 --body-file）"
			min := 0
			if key == "issues" {
				min = 1
			}
			props[key] = ids(min, 0)
		case "is_draft":
			f.Type = "boolean"
		case "duration_minutes":
			f.Type = "integer"
			f.Description += "（至少 1）"
		case "comment", "description":
			if props[key+"_html"] != nil {
				key += "_html"
				f.Encoding = "paragraphs"
				f.Description = "纯文本，按行转义为 HTML 段落"
			}
		case "new_cycle_id", "related_issue", "owned_by", "lead":
			props[key] = uuidField()
			f.Description += "（UUID）"
		case "date", "start_date", "end_date", "target_date":
			if !strings.HasPrefix(name, "cycle ") {
				props[key] = nullable(calendarDate())
				if key == "date" {
					props[key] = calendarDate()
				}
				f.Description += "（YYYY-MM-DD）"
			}
		case "external_source", "external_id":
			f.Description += "（建议与另一外部标识成对使用）"
		case "title", "name":
			props[key] = nonempty(255)
		}
		f.Binding = "/body/" + key
		if !slices.ContainsFunc(v.Flags, func(old spec.Flag) bool { return old.Name == f.Name }) {
			v.Flags = append(v.Flags, f)
		}
	}
}
func checkExclusive(cmd *cobra.Command, flags []spec.Flag) error {
	for _, f := range flags {
		if !cmd.Flags().Changed(f.Name) {
			continue
		}
		for _, other := range f.ExclusiveWith {
			if cmd.Flags().Changed(other) {
				e := usageError(cmd, "--"+f.Name+" 与 --"+other+" 不能同时使用")
				e.Recovery = "只选一种快捷写法；复杂 JSON、null 或空数组 [] 请仅使用 --body-file。"
				return e
			}
		}
	}
	return nil
}
func encodeLocalFlag(f spec.Flag, value any) any {
	switch f.Encoding {
	case "uuid_csv":
		return strings.Split(value.(string), ",")
	case "paragraphs":
		lines := strings.Split(strings.ReplaceAll(value.(string), "\r\n", "\n"), "\n")
		for i, line := range lines {
			lines[i] = "<p>" + html.EscapeString(line) + "</p>"
		}
		return strings.Join(lines, "")
	}
	return value
}
func normalizeLocalBody(cmd *cobra.Command, input fields) error {
	body, ok := input["body"].(fields)
	if !ok {
		return nil
	}
	name := commandName(cmd)
	if name == "work-item create" || name == "work-item update" {
		if legacy, exists := body["type"]; exists {
			if _, has := body["type_id"]; has {
				return usageError(cmd, "请求体不能同时指定 type 和 type_id，请仅使用 type_id")
			}
			body["type_id"] = legacy
			delete(body, "type")
		}
	}
	var start, end time.Time
	for _, key := range []string{"date", "start_date", "target_date", "end_date", "date_from", "date_to"} {
		raw, ok := body[key].(string)
		if !ok {
			continue
		}
		date, err := time.Parse(time.DateOnly, raw)
		if err != nil && strings.HasPrefix(name, "cycle ") {
			date, err = time.Parse(time.RFC3339, raw)
		}
		if err != nil || date.Year() < 1 {
			return usageError(cmd, "日期无效，请使用真实的 YYYY-MM-DD 日期")
		}
		switch key {
		case "start_date", "date_from":
			start = date
		case "target_date", "end_date", "date_to":
			end = date
		}
	}
	if !start.IsZero() && !end.IsZero() && start.After(end) {
		return usageError(cmd, "开始日期不得晚于结束日期")
	}
	return nil
}
