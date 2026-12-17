package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

func localCustomCommand(path []string, handlerName, summary, sideEffect, method, route string, flags []spec.Flag, requiredFlags []string, bodySchema string) spec.Command {
	allFlags := []spec.Flag{
		{Name: "api-version", Type: "string", Binding: "/flags/api-version", Description: "仅支持 API v1（API v1 only）"},
		{Name: "workspace", Type: "string", Required: true, Binding: "/flags/workspace", Description: "工作区 slug（须与当前批准配置一致）"},
		{Name: "profile", Type: "string", Binding: "/flags/profile", Description: "指定日常配置 profile 名称"},
		{Name: "role", Type: "string", Binding: "/flags/role", Description: "核对当前执行角色"},
	}
	if sideEffect == "write" {
		allFlags = append(allFlags,
			spec.Flag{Name: "body-file", Type: "string", Binding: "/flags/body-file", Description: "JSON 请求体文件路径"},
			spec.Flag{Name: "dry-run", Type: "boolean", Binding: "/flags/dry-run", Description: "仅预览请求目标，不发送网络请求"},
			spec.Flag{Name: "yes", Type: "boolean", Binding: "/flags/yes", Description: "显式确认执行受控写操作"},
		)
	}
	allFlags = append(allFlags, flags...)

	flagProps := map[string]any{
		"api-version": map[string]any{"type": "string", "const": "v1"},
		"workspace":   map[string]any{"type": "string", "minLength": 1},
		"profile":     map[string]any{"type": "string", "minLength": 1},
		"role":        map[string]any{"type": "string", "enum": []string{"owner", "pm", "product", "tech", "fe", "be", "qa", "ops"}},
	}
	if sideEffect == "write" {
		flagProps["body-file"] = map[string]any{"type": "string"}
		flagProps["dry-run"] = map[string]any{"type": "boolean"}
		flagProps["yes"] = map[string]any{"type": "boolean"}
	}
	for _, f := range flags {
		if !strings.HasPrefix(f.Binding, "/flags/") {
			continue
		}
		prop := map[string]any{"type": f.Type}
		if f.Type == "string" && (f.Name == "project" || f.Name == "id" || f.Name == "work-item") {
			prop["minLength"] = 36
		} else if f.Type == "string" {
			prop["minLength"] = 1
		}
		flagProps[f.Name] = prop
	}
	reqFlags := append([]string{"workspace"}, requiredFlags...)
	if bodySchema == "" {
		bodySchema = `{"type":"object","additionalProperties":true}`
	}
	flagsJSON, _ := json.Marshal(flagProps)
	reqJSON, _ := json.Marshal(reqFlags)
	schemaText := fmt.Sprintf(
		`{"type":"object","properties":{"arguments":{"type":"array","maxItems":0},"flags":{"type":"object","properties":%s,"required":%s,"additionalProperties":false},"body":%s},"required":["arguments","flags"],"additionalProperties":false}`,
		string(flagsJSON), string(reqJSON), bodySchema,
	)

	return spec.Command{
		Path:       path,
		Handler:    handlerName,
		Summary:    summary,
		Local:      false,
		SideEffect: sideEffect,
		Versions: map[string]spec.Variant{
			"v1": {
				Method:       method,
				Route:        route,
				ResponseKind: "native",
				Flags:        allFlags,
				Schema:       json.RawMessage(schemaText),
			},
		},
	}
}

func localCustomCommands() []spec.Command {
	if !localWriteCapable() {
		return nil
	}
	return []spec.Command{
		localCustomCommand(
			[]string{"sticky", "create"},
			"sticky-create",
			"【受控写】在当前工作区创建个人便签",
			"write",
			"POST",
			"/api/v1/workspaces/{workspace_slug}/stickies/",
			[]spec.Flag{
				{Name: "name", Type: "string", Binding: "/body/name", Description: "便签标题"},
				{Name: "description-html", Type: "string", Binding: "/body/description_html", Description: "便签 HTML 正文"},
				{Name: "color", Type: "string", Binding: "/body/color", Description: "便签颜色"},
			},
			nil,
			"",
		),
		localCustomCommand(
			[]string{"sticky", "update"},
			"sticky-update",
			"【受控写】更新当前工作区个人便签",
			"write",
			"PATCH",
			"/api/v1/workspaces/{workspace_slug}/stickies/{id}/",
			[]spec.Flag{
				{Name: "id", Type: "string", Required: true, Binding: "/flags/id", Description: "目标便签 UUID"},
				{Name: "name", Type: "string", Binding: "/body/name", Description: "便签标题"},
				{Name: "description-html", Type: "string", Binding: "/body/description_html", Description: "便签 HTML 正文"},
				{Name: "color", Type: "string", Binding: "/body/color", Description: "便签颜色"},
				{Name: "if-unmodified-since", Type: "string", Binding: "/flags/if-unmodified-since", Description: "乐观并发前置校验"},
			},
			[]string{"id"},
			"",
		),
		localCustomCommand(
			[]string{"work-item", "set-milestone"},
			"work-item-set-milestone",
			"【受控写】关联或解除工作项里程碑",
			"write",
			"PUT",
			"/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/milestone/",
			[]spec.Flag{
				{Name: "project", Type: "string", Required: true, Binding: "/flags/project", Description: "项目 UUID"},
				{Name: "work-item", Type: "string", Required: true, Binding: "/flags/work-item", Description: "工作项 UUID"},
			},
			[]string{"project", "work-item"},
			`{"type":"object","properties":{"milestone_id":{"type":["string","null"]}},"required":["milestone_id"],"additionalProperties":false}`,
		),
	}
}

func localCustomHandlers() map[string]handler {
	return map[string]handler{
		"sticky-create": func(cmd *cobra.Command, _ []string, input map[string]any) error {
			flags := input["flags"].(map[string]any)
			body, err := resourceBody(cmd, input)
			if err != nil {
				return err
			}
			segments := []string{"api", flags["api-version"].(string), "workspaces", flags["workspace"].(string), "stickies"}
			return apiRequest(cmd, http.MethodPost, segments, nil, body, false)
		},
		"sticky-update": func(cmd *cobra.Command, _ []string, input map[string]any) error {
			flags := input["flags"].(map[string]any)
			body, err := resourceBody(cmd, input)
			if err != nil {
				return err
			}
			segments := []string{"api", flags["api-version"].(string), "workspaces", flags["workspace"].(string), "stickies", flags["id"].(string)}
			return apiRequest(cmd, http.MethodPatch, segments, nil, body, false)
		},
		"work-item-set-milestone": func(cmd *cobra.Command, _ []string, input map[string]any) error {
			flags := input["flags"].(map[string]any)
			body, err := resourceBody(cmd, input)
			if err != nil {
				return err
			}
			segments := []string{"api", flags["api-version"].(string), "workspaces", flags["workspace"].(string), "projects", flags["project"].(string), "work-items", flags["work-item"].(string), "milestone"}
			return apiRequest(cmd, http.MethodPut, segments, nil, body, false)
		},
	}
}
