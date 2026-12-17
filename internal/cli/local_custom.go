package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/httpx"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

type customSpec struct {
	Path        []string
	Handler     string
	Summary     string
	SideEffect  string // "read" or "write"
	Method      string
	Route       string
	ResponseFmt string // "object", "array", "page", "void", "any"
	ExpectedOK  []int
	QueryFlags  []string // flag names mapped to query params (snake_case)
	PathFlags   []string // optional path flags beyond workspace+project: "id", "work-item", "type-id", "property-id"
	BodyFlags   []spec.Flag
	BodySchema  string
	RequireBody bool
	AllowAll    bool // allow --all/--max-pages pagination
}

var s3AndS4CustomSpecs = []customSpec{
	// S3 custom commands
	{
		Path: []string{"sticky", "create"}, Handler: "sticky-create",
		Summary: "【受控写】在当前工作区创建个人便签", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/stickies/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
		BodyFlags: []spec.Flag{
			{Name: "name", Type: "string", Binding: "/body/name", Description: "便签标题"},
			{Name: "description-html", Type: "string", Binding: "/body/description_html", Description: "便签 HTML 正文"},
			{Name: "color", Type: "string", Binding: "/body/color", Description: "便签颜色"},
		},
	},
	{
		Path: []string{"sticky", "update"}, Handler: "sticky-update",
		Summary: "【受控写】更新当前工作区个人便签", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/stickies/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
		BodyFlags: []spec.Flag{
			{Name: "name", Type: "string", Binding: "/body/name", Description: "便签标题"},
			{Name: "description-html", Type: "string", Binding: "/body/description_html", Description: "便签 HTML 正文"},
			{Name: "color", Type: "string", Binding: "/body/color", Description: "便签颜色"},
		},
	},
	{
		Path: []string{"work-item", "set-milestone"}, Handler: "work-item-set-milestone",
		Summary: "【受控写】关联或解除工作项里程碑", SideEffect: "write",
		Method: http.MethodPut, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/milestone/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"}, RequireBody: true,
		BodySchema: `{"type":"object","properties":{"milestone_id":{"type":["string","null"]}},"required":["milestone_id"],"additionalProperties":false}`,
	},

	// S4.1: Work item types, Epics & Workflows
	{
		Path: []string{"work-item-type", "list"}, Handler: "work-item-type-list",
		Summary: "列出批准项目的工作项类型列表", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"work-item-type", "get"}, Handler: "work-item-type-get",
		Summary: "读取批准项目指定工作项类型详情", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"work-item-type", "enable"}, Handler: "work-item-type-enable",
		Summary: "【受控写】为批准项目启用工作项类型能力", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/enable/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"work-item-type", "create"}, Handler: "work-item-type-create",
		Summary: "【受控写】在批准项目新增工作项类型", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/",
		ResponseFmt: "object", ExpectedOK: []int{200, 201}, RequireBody: true,
	},
	{
		Path: []string{"work-item-type", "update"}, Handler: "work-item-type-update",
		Summary: "【受控写】更新批准项目工作项类型", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
	},
	{
		Path: []string{"work-item-type", "delete"}, Handler: "work-item-type-delete",
		Summary: "【受控写】删除批准项目工作项类型", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"work-item-type", "mark-default"}, Handler: "work-item-type-mark-default",
		Summary: "【受控写】将工作项类型设为项目默认类型", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{id}/mark-default/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"work-item-type", "list-states"}, Handler: "work-item-type-list-states",
		Summary: "读取工作项类型允许的状态集合", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{id}/states/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"work-item-type", "set-states"}, Handler: "work-item-type-set-states",
		Summary: "【受控写】设置工作项类型允许的状态集合", SideEffect: "write",
		Method: http.MethodPut, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{id}/states/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
	},
	{
		Path: []string{"epic", "list"}, Handler: "epic-list",
		Summary: "列出批准项目的 Epic 列表", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/epics/",
		ResponseFmt: "page", ExpectedOK: []int{200}, QueryFlags: []string{"cursor", "per-page"}, AllowAll: true,
	},
	{
		Path: []string{"epic", "get"}, Handler: "epic-get",
		Summary: "读取批准项目指定 Epic 详情", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/epics/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"epic", "create"}, Handler: "epic-create",
		Summary: "【受控写】在批准项目创建 Epic", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/epics/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
		BodyFlags: []spec.Flag{
			{Name: "name", Type: "string", Binding: "/body/name", Description: "Epic 标题"},
			{Name: "description-html", Type: "string", Binding: "/body/description_html", Description: "Epic HTML 描述"},
		},
	},
	{
		Path: []string{"epic", "update"}, Handler: "epic-update",
		Summary: "【受控写】更新批准项目指定 Epic", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/epics/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
	},
	{
		Path: []string{"epic", "delete"}, Handler: "epic-delete",
		Summary: "【受控写】删除批准项目指定 Epic", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/epics/{id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"epic", "list-work-items"}, Handler: "epic-list-work-items",
		Summary: "列出 Epic 关联的子工作项", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/epics/{work_item_id}/issues/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
	{
		Path: []string{"epic", "set-work-items"}, Handler: "epic-set-work-items",
		Summary: "【受控写】将工作项关联到指定 Epic", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/epics/{work_item_id}/issues/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"}, RequireBody: true,
	},
	{
		Path: []string{"workflow", "list"}, Handler: "workflow-list",
		Summary: "列出批准项目的工作流配置", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"workflow", "get"}, Handler: "workflow-get",
		Summary: "读取批准项目指定工作流详情", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"workflow", "enable"}, Handler: "workflow-enable",
		Summary: "【受控写】为批准项目启用默认工作流", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/",
		ResponseFmt: "object", ExpectedOK: []int{200, 201},
	},
	{
		Path: []string{"workflow", "enable-rule"}, Handler: "workflow-enable-rule",
		Summary: "【受控写】重新启用指定工作流实例", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/{id}/enable/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"workflow", "disable"}, Handler: "workflow-disable",
		Summary: "【受控写】禁用批准项目指定工作流实例", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/{id}/disable/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"workflow", "list-transitions"}, Handler: "workflow-list-transitions",
		Summary: "读取批准项目工作流流转规则列表", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/{id}/transitions/",
		ResponseFmt: "array", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"workflow", "set-transitions"}, Handler: "workflow-set-transitions",
		Summary: "【受控写】设置批准项目工作流允许的状态流转规则", SideEffect: "write",
		Method: http.MethodPut, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/{id}/transitions/",
		ResponseFmt: "array", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
	},
	{
		Path: []string{"workflow", "list-change-history"}, Handler: "workflow-list-change-history",
		Summary: "读取批准项目工作流变更历史", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/workflows/{id}/change-history/",
		ResponseFmt: "page", ExpectedOK: []int{200}, PathFlags: []string{"id"}, QueryFlags: []string{"cursor", "per-page"}, AllowAll: true,
	},

	// S4.2: Custom properties, type bindings & values
	{
		Path: []string{"issue-property", "list"}, Handler: "issue-property-list",
		Summary: "列出批准项目的自定义属性池", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/issue-properties/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"issue-property", "get"}, Handler: "issue-property-get",
		Summary: "读取批准项目单个自定义属性详情", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/issue-properties/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"issue-property", "create"}, Handler: "issue-property-create",
		Summary: "【受控写】在批准项目新建自定义属性（8 类类型）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/issue-properties/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
	},
	{
		Path: []string{"issue-property", "update"}, Handler: "issue-property-update",
		Summary: "【受控写】更新批准项目自定义属性配置", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/issue-properties/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
	},
	{
		Path: []string{"issue-property", "delete"}, Handler: "issue-property-delete",
		Summary: "【受控写】删除批准项目自定义属性", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/issue-properties/{id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"issue-property", "list-bindings"}, Handler: "issue-property-list-bindings",
		Summary: "读取指定工作项类型已绑定的自定义属性", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{type_id}/properties/",
		ResponseFmt: "array", ExpectedOK: []int{200}, PathFlags: []string{"type-id"},
	},
	{
		Path: []string{"issue-property", "bind"}, Handler: "issue-property-bind",
		Summary: "【受控写】批量绑定自定义属性到工作项类型", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{type_id}/properties/",
		ResponseFmt: "array", ExpectedOK: []int{200}, PathFlags: []string{"type-id"}, RequireBody: true,
	},
	{
		Path: []string{"issue-property", "unbind"}, Handler: "issue-property-unbind",
		Summary: "【受控写】从工作项类型解绑自定义属性", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-item-types/{type_id}/properties/{property_id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"type-id", "property-id"},
	},
	{
		Path: []string{"work-item", "list-property-values"}, Handler: "work-item-list-property-values",
		Summary: "读取工作项已配置与已存自定义属性值", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/issue-property-values/",
		ResponseFmt: "array", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
	{
		Path: []string{"work-item", "set-property-values"}, Handler: "work-item-set-property-values",
		Summary: "【受控写】批量写入或更新工作项自定义属性值", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/issue-property-values/",
		ResponseFmt: "array", ExpectedOK: []int{200}, PathFlags: []string{"work-item"}, RequireBody: true,
	},

	// S4.3: Bulk ops, vote, branch-name, overview & SLA
	{
		Path: []string{"work-item", "bulk-edit"}, Handler: "work-item-bulk-edit",
		Summary: "【受控写】批量修改工作项状态/优先级/负责人/标签/日期", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/bulk-edit/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"work-item", "bulk-archive"}, Handler: "work-item-bulk-archive",
		Summary: "【受控写】批量归档已完成或已取消工作项", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/bulk-archive/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"work-item", "bulk-delete"}, Handler: "work-item-bulk-delete",
		Summary: "【受控写】批量删除工作项（管理员）", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/bulk-delete/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"work-item", "bulk-copy"}, Handler: "work-item-bulk-copy",
		Summary: "【受控写】复制或跨项目拷贝工作项", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/bulk-copy/",
		ResponseFmt: "any", ExpectedOK: []int{200, 201}, RequireBody: true,
	},
	{
		Path: []string{"work-item", "bulk-transfer"}, Handler: "work-item-bulk-transfer",
		Summary: "【受控写】跨项目迁移工作项", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/bulk-transfer/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"work-item", "get-vote"}, Handler: "work-item-get-vote",
		Summary: "查看工作项投票统计与本人投票状态", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/vote/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
	{
		Path: []string{"work-item", "vote"}, Handler: "work-item-vote",
		Summary: "【受控写】对工作项投赞成或反对票", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/vote/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"}, RequireBody: true,
	},
	{
		Path: []string{"work-item", "remove-vote"}, Handler: "work-item-remove-vote",
		Summary: "【受控写】撤销本人对工作项的投票", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/vote/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
	{
		Path: []string{"work-item", "branch-name"}, Handler: "work-item-branch-name",
		Summary: "生成工作项推荐 Git 分支名称", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/branch-name/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
	{
		Path: []string{"project", "overview"}, Handler: "project-overview",
		Summary: "读取批准项目总览进度、近期动态与即将到期工作项", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/overview/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"limit"},
	},
	{
		Path: []string{"project", "get-sla"}, Handler: "project-get-sla",
		Summary: "读取批准项目的 SLA 策略配置", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/sla/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"project", "set-sla"}, Handler: "project-set-sla",
		Summary: "【受控写】更新批准项目的 SLA 策略配置（管理员）", SideEffect: "write",
		Method: http.MethodPut, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/sla/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"work-item", "get-sla"}, Handler: "work-item-get-sla",
		Summary: "读取工作项 SLA 达标与超时记录", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/sla/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
}

var anchorRE = regexp.MustCompile(`^[A-Za-z0-9_-]{4,128}$`)

func init() {
	s3AndS4CustomSpecs = append(s3AndS4CustomSpecs, s5CustomSpecs...)
	s3AndS4CustomSpecs = append(s3AndS4CustomSpecs, s6CustomSpecs...)
}

var s6CustomSpecs = []customSpec{
	// S6.1: Worklogs, Reports, Analytics, Custom Dashboards & Exporters
	{
		Path: []string{"worklog", "list"}, Handler: "worklog-list",
		Summary: "列出工作项下的工时记录", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/issue-time-logs/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"}, QueryFlags: []string{"date-from", "date-to"},
	},
	{
		Path: []string{"worklog", "create"}, Handler: "worklog-create",
		Summary: "【受控写】在工作项下登记工时记录", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/issue-time-logs/",
		ResponseFmt: "object", ExpectedOK: []int{201}, PathFlags: []string{"work-item"}, RequireBody: true,
	},
	{
		Path: []string{"worklog", "update"}, Handler: "worklog-update",
		Summary: "【受控写】修改工时记录", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/issue-time-logs/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"work-item", "id"}, RequireBody: true,
	},
	{
		Path: []string{"worklog", "delete"}, Handler: "worklog-delete",
		Summary: "【受控写】删除工时记录", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/issue-time-logs/{id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"work-item", "id"},
	},
	{
		Path: []string{"worklog", "summary"}, Handler: "worklog-summary",
		Summary: "读取工作项工时汇总统计", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/issue-time-logs/summary/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
	{
		Path: []string{"worklog", "project-summary"}, Handler: "worklog-project-summary",
		Summary: "读取项目维度的工时汇总统计", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/issue-time-logs/summary/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"date-from", "date-to"},
	},
	{
		Path: []string{"worklog", "workspace-summary"}, Handler: "worklog-workspace-summary",
		Summary: "读取工作区维度的工时汇总统计", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/issue-time-logs/summary/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"date-from", "date-to"},
	},
	{
		Path: []string{"report", "summary"}, Handler: "report-summary",
		Summary: "读取工作区 M2 报表汇总指标", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/m2-reports/summary/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"project-ids"},
	},
	{
		Path: []string{"report", "breakdown"}, Handler: "report-breakdown",
		Summary: "读取工作区 M2 报表分组拆解", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/m2-reports/breakdown/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"project-ids", "group-by"},
	},
	{
		Path: []string{"report", "drill"}, Handler: "report-drill",
		Summary: "下钻读取 M2 报表工作项明细", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/m2-reports/work-items/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"project-ids", "group-by", "bucket"},
	},
	{
		Path: []string{"analytic", "get"}, Handler: "analytic-get",
		Summary: "读取工作区默认分析统计", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/default-analytics/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"analytic", "project-stats"}, Handler: "analytic-project-stats",
		Summary: "读取工作区各项目统计排行", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/project-stats/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"analytic", "project-advance"}, Handler: "analytic-project-advance",
		Summary: "读取批准项目高级分析数据", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/advance-analytics/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"dashboard", "list"}, Handler: "dashboard-list",
		Summary: "列出工作区自定义仪表盘", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/custom-dashboards/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"dashboard", "get"}, Handler: "dashboard-get",
		Summary: "读取自定义仪表盘详情与版本号", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/custom-dashboards/{dashboard_id}/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"dashboard-id"},
	},
	{
		Path: []string{"dashboard", "create"}, Handler: "dashboard-create",
		Summary: "【受控写】新建自定义仪表盘", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/custom-dashboards/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
	},
	{
		Path: []string{"dashboard", "delete"}, Handler: "dashboard-delete",
		Summary: "【受控写】删除自定义仪表盘", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/custom-dashboards/{dashboard_id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"dashboard-id"},
	},
	{
		Path: []string{"dashboard", "clone"}, Handler: "dashboard-clone",
		Summary: "【受控写】克隆自定义仪表盘", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/custom-dashboards/{dashboard_id}/clone/",
		ResponseFmt: "object", ExpectedOK: []int{201}, PathFlags: []string{"dashboard-id"}, RequireBody: true,
	},
	{
		Path: []string{"dashboard", "add-widget"}, Handler: "dashboard-add-widget",
		Summary: "【受控写】向自定义仪表盘添加图表卡片（需 --if-match）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/custom-dashboards/{dashboard_id}/widgets/",
		ResponseFmt: "any", ExpectedOK: []int{201}, PathFlags: []string{"dashboard-id"}, RequireBody: true,
	},
	{
		Path: []string{"dashboard", "widget-data"}, Handler: "dashboard-widget-data",
		Summary: "【受控写】查询自定义仪表盘卡片聚合数据", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/custom-dashboards/{dashboard_id}/widgets/{widget_id}/data/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"dashboard-id", "widget-id"},
	},
	{
		Path: []string{"export", "work-items"}, Handler: "export-work-items",
		Summary: "【受控写】发起工作项数据导出任务", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/export-issues/",
		ResponseFmt: "any", ExpectedOK: []int{200, 201, 202}, RequireBody: true,
	},
	{
		Path: []string{"export", "worklogs"}, Handler: "export-worklogs",
		Summary: "【受控写】发起工时记录导出任务", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/issue-time-logs/exports/",
		ResponseFmt: "any", ExpectedOK: []int{200, 201, 202}, RequireBody: true,
	},

	// S6.2: Automations, Recurrence & Webhooks
	{
		Path: []string{"automation", "list"}, Handler: "automation-list",
		Summary: "列出批准项目的自动化规则（管理员）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/automations/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"automation", "get"}, Handler: "automation-get",
		Summary: "读取指定自动化规则详情（管理员）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/automations/{rule_id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"rule-id"},
	},
	{
		Path: []string{"automation", "create"}, Handler: "automation-create",
		Summary: "【受控写】在批准项目新增自动化规则（管理员）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/automations/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
	},
	{
		Path: []string{"automation", "update"}, Handler: "automation-update",
		Summary: "【受控写】更新项目自动化规则（管理员）", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/automations/{rule_id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"rule-id"}, RequireBody: true,
	},
	{
		Path: []string{"automation", "delete"}, Handler: "automation-delete",
		Summary: "【受控写】删除项目自动化规则（管理员）", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/automations/{rule_id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"rule-id"},
	},
	{
		Path: []string{"automation", "list-runs"}, Handler: "automation-list-runs",
		Summary: "查询自动化规则执行记录列表（管理员）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/automations/{rule_id}/runs/",
		ResponseFmt: "array", ExpectedOK: []int{200}, PathFlags: []string{"rule-id"},
	},
	{
		Path: []string{"recurrence", "list"}, Handler: "recurrence-list",
		Summary: "列出批准项目的重复工作项规则", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/recurring-work-items/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"recurrence", "get"}, Handler: "recurrence-get",
		Summary: "读取指定工作项的重复周期设置", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/recurrence/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"},
	},
	{
		Path: []string{"recurrence", "set"}, Handler: "recurrence-set",
		Summary: "【受控写】设置工作项重复生成规则（无需 Beat）", SideEffect: "write",
		Method: http.MethodPut, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/work-items/{work_item_id}/recurrence/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"work-item"}, RequireBody: true,
	},
	{
		Path: []string{"webhook", "list"}, Handler: "webhook-list",
		Summary: "列出工作区 Webhook 集成列表（管理员）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/webhooks/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"webhook", "get"}, Handler: "webhook-get",
		Summary: "读取指定 Webhook 配置详情（管理员）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/webhooks/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"webhook", "create"}, Handler: "webhook-create",
		Summary: "【受控写】新增工作区 Webhook（管理员，测试默认建议 is_active=false）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/webhooks/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
	},
	{
		Path: []string{"webhook", "update"}, Handler: "webhook-update",
		Summary: "【受控写】更新工作区 Webhook 配置（管理员）", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/webhooks/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
	},
	{
		Path: []string{"webhook", "delete"}, Handler: "webhook-delete",
		Summary: "【受控写】删除工作区 Webhook（管理员）", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/webhooks/{id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"webhook", "regenerate-secret"}, Handler: "webhook-regenerate-secret",
		Summary: "【受控写】轮换 Webhook 签名密钥（管理员）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/webhooks/{id}/regenerate/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"webhook", "list-logs"}, Handler: "webhook-list-logs",
		Summary: "查询 Webhook 投递日志记录（管理员）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/webhook-logs/{webhook_id}/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"webhook-id"},
	},
}

var s5CustomSpecs = []customSpec{
	// S5.1: Search, Views & Space Published Snapshots (W16)
	{
		Path: []string{"search", "global"}, Handler: "search-global",
		Summary: "在工作区执行全局快速检索", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/search/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"search"},
	},
	{
		Path: []string{"search", "results"}, Handler: "search-results",
		Summary: "在工作区执行分页高级搜索查询", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/search/results/",
		ResponseFmt: "any", ExpectedOK: []int{200}, QueryFlags: []string{"search", "cursor", "per-page"}, AllowAll: true,
	},
	{
		Path: []string{"saved-view", "list"}, Handler: "saved-view-list",
		Summary: "列出批准项目的保存视图列表", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"saved-view", "get"}, Handler: "saved-view-get",
		Summary: "读取批准项目保存视图详情", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"saved-view", "create"}, Handler: "saved-view-create",
		Summary: "【受控写】在批准项目创建保存视图", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
	},
	{
		Path: []string{"saved-view", "update"}, Handler: "saved-view-update",
		Summary: "【受控写】更新批准项目保存视图", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"id"}, RequireBody: true,
	},
	{
		Path: []string{"saved-view", "delete"}, Handler: "saved-view-delete",
		Summary: "【受控写】删除批准项目保存视图", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{id}/",
		ResponseFmt: "void", ExpectedOK: []int{204}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"saved-view", "share-get"}, Handler: "saved-view-share-get",
		Summary: "查看保存视图共享成员列表", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{view_id}/members/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"view-id"},
	},
	{
		Path: []string{"saved-view", "share-set"}, Handler: "saved-view-share-set",
		Summary: "【受控写】设置保存视图共享成员集合", SideEffect: "write",
		Method: http.MethodPut, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{view_id}/members/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"view-id"}, RequireBody: true,
	},
	{
		Path: []string{"saved-view", "publish-get"}, Handler: "saved-view-publish-get",
		Summary: "查看保存视图对外发布状态与锚点", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{view_id}/publish/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"view-id"},
	},
	{
		Path: []string{"saved-view", "publish"}, Handler: "saved-view-publish",
		Summary: "【受控写】发布保存视图对外只读快照（W16）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{view_id}/publish/",
		ResponseFmt: "any", ExpectedOK: []int{200, 201}, PathFlags: []string{"view-id"},
	},
	{
		Path: []string{"saved-view", "unpublish"}, Handler: "saved-view-unpublish",
		Summary: "【受控写】撤销保存视图对外发布快照", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/views/{view_id}/publish/",
		ResponseFmt: "any", ExpectedOK: []int{200, 204}, PathFlags: []string{"view-id"},
	},
	{
		Path: []string{"workspace-view", "list"}, Handler: "workspace-view-list",
		Summary: "列出工作区级视图列表", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/views/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"workspace-view", "create"}, Handler: "workspace-view-create",
		Summary: "【受控写】创建工作区级视图", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/views/",
		ResponseFmt: "object", ExpectedOK: []int{200, 201}, RequireBody: true,
	},
	{
		Path: []string{"published-view", "get-meta"}, Handler: "published-view-get-meta",
		Summary: "按锚点读取 Space 公开视图快照元信息", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/public/anchor/{anchor}/view/meta/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"anchor"},
	},
	{
		Path: []string{"published-view", "list-items"}, Handler: "published-view-list-items",
		Summary: "按锚点读取 Space 公开视图快照工作项", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/public/anchor/{anchor}/view/issues/",
		ResponseFmt: "page", ExpectedOK: []int{200}, PathFlags: []string{"anchor"}, QueryFlags: []string{"cursor", "per-page"}, AllowAll: true,
	},

	// S5.2: Read-only Pages/Wiki metadata & W06 Templates (strictly under 2.6 gate)
	{
		Path: []string{"page", "list"}, Handler: "page-list",
		Summary: "只读列出批准项目的页面元数据（受 2.6 门禁保护）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/pages/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"page", "get"}, Handler: "page-get",
		Summary: "只读获取指定页面元数据详情", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/pages/{page_id}/",
		ResponseFmt: "object", ExpectedOK: []int{200}, PathFlags: []string{"page-id"},
	},
	{
		Path: []string{"page", "summary"}, Handler: "page-summary",
		Summary: "只读读取项目页面计数摘要", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/pages-summary/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"wiki", "list-pages"}, Handler: "wiki-list-pages",
		Summary: "只读列出工作区 Wiki 页面元数据", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/wiki/pages/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"wiki", "list-collections"}, Handler: "wiki-list-collections",
		Summary: "只读列出批准项目 Wiki 合集", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/wiki/collections/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"wiki", "tree"}, Handler: "wiki-tree",
		Summary: "只读获取批准项目 Wiki 目录树", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/wiki/tree/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"page-template", "list"}, Handler: "page-template-list",
		Summary: "列出批准项目的页面模板（W06）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/page-templates/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"page-template", "create"}, Handler: "page-template-create",
		Summary: "【受控写】在批准项目新建页面模板（W06）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/page-templates/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
	},
	{
		Path: []string{"page-template", "instantiate"}, Handler: "page-template-instantiate",
		Summary: "【受控写】从页面模板实例化页面（受 2.6 版本门禁保护）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/page-templates/{template_id}/instantiate/",
		ResponseFmt: "object", ExpectedOK: []int{200, 201}, PathFlags: []string{"template-id"}, RequireBody: true,
	},
	{
		Path: []string{"project-template", "list"}, Handler: "project-template-list",
		Summary: "列出工作区级项目模板（W06）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/project-templates/",
		ResponseFmt: "array", ExpectedOK: []int{200},
	},
	{
		Path: []string{"project-template", "create"}, Handler: "project-template-create",
		Summary: "【受控写】新建工作区级项目模板（W06）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/project-templates/",
		ResponseFmt: "object", ExpectedOK: []int{201}, RequireBody: true,
	},
	{
		Path: []string{"project-template", "instantiate"}, Handler: "project-template-instantiate",
		Summary: "【受控写】从项目模板实例化新项目（W06）", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/project-templates/{template_id}/instantiate/",
		ResponseFmt: "any", ExpectedOK: []int{201}, PathFlags: []string{"template-id"}, RequireBody: true,
	},

	// S5.3: Notifications, Preferences, Reminders & User Settings
	{
		Path: []string{"notification", "list"}, Handler: "notification-list",
		Summary: "列出当前用户的收件箱通知（支持数组或分页对象）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/",
		ResponseFmt: "array_or_page", ExpectedOK: []int{200}, QueryFlags: []string{"cursor", "per-page"}, AllowAll: true,
	},
	{
		Path: []string{"notification", "unread"}, Handler: "notification-unread",
		Summary: "读取当前用户的未读通知计数摘要", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/unread/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"notification", "mark-read"}, Handler: "notification-mark-read",
		Summary: "【受控写】标记指定通知为已读", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/{id}/read/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"notification", "mark-unread"}, Handler: "notification-mark-unread",
		Summary: "【受控写】标记指定通知为未读", SideEffect: "write",
		Method: http.MethodDelete, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/{id}/read/",
		ResponseFmt: "any", ExpectedOK: []int{200, 204}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"notification", "archive"}, Handler: "notification-archive",
		Summary: "【受控写】归档指定通知", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/{id}/archive/",
		ResponseFmt: "any", ExpectedOK: []int{200}, PathFlags: []string{"id"},
	},
	{
		Path: []string{"notification", "mark-all-read"}, Handler: "notification-mark-all-read",
		Summary: "【受控写】将工作区所有未读通知标为已读", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/mark-all-read/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"notification", "default-view-get"}, Handler: "notification-default-view-get",
		Summary: "读取当前用户收件箱默认视图偏好", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/default-view/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"notification", "default-view-set"}, Handler: "notification-default-view-set",
		Summary: "【受控写】更新当前用户收件箱默认视图偏好", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/default-view/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"notification", "default-view-reset"}, Handler: "notification-default-view-reset",
		Summary: "【受控写】重置当前用户收件箱默认视图偏好", SideEffect: "write",
		Method: http.MethodPost, Route: "/api/v1/workspaces/{workspace_slug}/users/notifications/default-view/reset/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"notification", "preference-get"}, Handler: "notification-preference-get",
		Summary: "读取个人通知渠道偏好", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/users/me/notification-preferences/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"notification", "preference-set"}, Handler: "notification-preference-set",
		Summary: "【受控写】更新个人通知渠道偏好", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/users/me/notification-preferences/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"user", "settings"}, Handler: "user-settings",
		Summary: "读取当前用户账户与默认工作区设置", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/users/me/settings/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"user", "profile-get"}, Handler: "user-profile-get",
		Summary: "读取当前用户个人资料设置", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/users/me/profile/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"user", "profile-set"}, Handler: "user-profile-set",
		Summary: "【受控写】更新当前用户个人资料设置", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/users/me/profile/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
	{
		Path: []string{"reminder", "get"}, Handler: "reminder-get",
		Summary: "读取项目截止日期提醒配置（N03，管理员）", SideEffect: "read",
		Method: http.MethodGet, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/due-date-reminder-settings/",
		ResponseFmt: "any", ExpectedOK: []int{200},
	},
	{
		Path: []string{"reminder", "set"}, Handler: "reminder-set",
		Summary: "【受控写】更新项目截止日期提醒配置（N03，管理员）", SideEffect: "write",
		Method: http.MethodPatch, Route: "/api/v1/workspaces/{workspace_slug}/projects/{project_id}/due-date-reminder-settings/",
		ResponseFmt: "any", ExpectedOK: []int{200}, RequireBody: true,
	},
}

func findCustomSpec(name string) (customSpec, bool) {
	for _, sp := range s3AndS4CustomSpecs {
		if strings.Join(sp.Path, " ") == name {
			return sp, true
		}
	}
	return customSpec{}, false
}

func localCustomReadAllowed(name string) bool {
	sp, ok := findCustomSpec(name)
	return ok && sp.SideEffect == "read"
}

func localCustomWriteAllowed(name string) bool {
	sp, ok := findCustomSpec(name)
	return ok && sp.SideEffect == "write"
}

func buildCustomDescriptor(sp customSpec) spec.Command {
	allFlags := []spec.Flag{
		{Name: "api-version", Type: "string", Binding: "/flags/api-version", Description: "仅支持 API v1（API v1 only）"},
		{Name: "workspace", Type: "string", Required: true, Binding: "/flags/workspace", Description: "工作区 slug（须与当前批准配置一致）"},
		{Name: "profile", Type: "string", Binding: "/flags/profile", Description: "指定日常配置 profile 名称"},
		{Name: "role", Type: "string", Binding: "/flags/role", Description: "核对当前执行角色"},
	}
	flagProps := map[string]any{
		"api-version": map[string]any{"type": "string", "const": "v1"},
		"workspace":   map[string]any{"type": "string", "minLength": 1},
		"profile":     map[string]any{"type": "string", "minLength": 1},
		"role":        map[string]any{"type": "string", "enum": []string{"owner", "pm", "product", "tech", "fe", "be", "qa", "ops"}},
	}
	reqFlags := []string{"workspace"}
	if strings.Contains(sp.Route, "{project_id}") {
		allFlags = append(allFlags, spec.Flag{Name: "project", Type: "string", Required: true, Binding: "/flags/project", Description: "项目 UUID"})
		flagProps["project"] = map[string]any{"type": "string", "minLength": 36}
		reqFlags = append(reqFlags, "project")
	}
	for _, pf := range sp.PathFlags {
		allFlags = append(allFlags, spec.Flag{Name: pf, Type: "string", Required: true, Binding: "/flags/" + pf, Description: "目标资源标识"})
		if pf == "anchor" {
			flagProps[pf] = map[string]any{"type": "string", "minLength": 4}
		} else {
			flagProps[pf] = map[string]any{"type": "string", "minLength": 36}
		}
		reqFlags = append(reqFlags, pf)
	}
	queryProps := map[string]any{}
	for _, qf := range sp.QueryFlags {
		qKey := strings.ReplaceAll(qf, "-", "_")
		fType := "string"
		if qf == "per-page" || qf == "limit" {
			fType = "integer"
			queryProps[qKey] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100}
		} else {
			queryProps[qKey] = map[string]any{"type": "string", "minLength": 1}
		}
		allFlags = append(allFlags, spec.Flag{Name: qf, Type: fType, Binding: "/query/" + qKey, Description: "查询参数 " + qKey})
	}
	if sp.AllowAll {
		allFlags = append(allFlags,
			spec.Flag{Name: "all", Type: "boolean", Binding: "/flags/all", Description: "自动聚合多页（须配合 --max-pages 1..10）"},
			spec.Flag{Name: "max-pages", Type: "integer", Binding: "/flags/max-pages", Description: "配合 --all 的最大页数（1..10）"},
		)
		flagProps["all"] = map[string]any{"type": "boolean"}
		flagProps["max-pages"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 10}
	}
	if sp.SideEffect == "write" {
		allFlags = append(allFlags,
			spec.Flag{Name: "body-file", Type: "string", Binding: "/flags/body-file", Description: "JSON 请求体文件路径"},
			spec.Flag{Name: "dry-run", Type: "boolean", Binding: "/flags/dry-run", Description: "仅预览请求目标，不发送网络请求"},
			spec.Flag{Name: "yes", Type: "boolean", Binding: "/flags/yes", Description: "显式确认执行受控写操作"},
			spec.Flag{Name: "if-unmodified-since", Type: "string", Binding: "/flags/if-unmodified-since", Description: "乐观并发前置校验"},
			spec.Flag{Name: "if-match", Type: "string", Binding: "/flags/if-match", Description: "并发版本匹配头（If-Match）"},
		)
		flagProps["body-file"] = map[string]any{"type": "string"}
		flagProps["dry-run"] = map[string]any{"type": "boolean"}
		flagProps["yes"] = map[string]any{"type": "boolean"}
		flagProps["if-unmodified-since"] = map[string]any{"type": "string", "minLength": 1}
		flagProps["if-match"] = map[string]any{"type": "string", "minLength": 1}
	}
	allFlags = append(allFlags, sp.BodyFlags...)

	bodySchema := sp.BodySchema
	if bodySchema == "" {
		bodySchema = `{"type":"object","additionalProperties":true}`
	}
	flagsJSON, _ := json.Marshal(flagProps)
	reqJSON, _ := json.Marshal(reqFlags)
	queryJSON, _ := json.Marshal(queryProps)
	schemaText := fmt.Sprintf(
		`{"type":"object","properties":{"arguments":{"type":"array","maxItems":0},"flags":{"type":"object","properties":%s,"required":%s,"additionalProperties":false},"query":{"type":"object","properties":%s,"additionalProperties":false},"body":%s},"required":["arguments","flags"],"additionalProperties":false}`,
		string(flagsJSON), string(reqJSON), string(queryJSON), bodySchema,
	)

	return spec.Command{
		Path:       sp.Path,
		Handler:    sp.Handler,
		Summary:    sp.Summary,
		Local:      false,
		SideEffect: sp.SideEffect,
		Versions: map[string]spec.Variant{
			"v1": {
				Method:       sp.Method,
				Route:        sp.Route,
				ResponseKind: "native",
				Flags:        allFlags,
				Schema:       json.RawMessage(schemaText),
			},
		},
	}
}

func localCustomCommands() []spec.Command {
	var cmds []spec.Command
	for _, sp := range s3AndS4CustomSpecs {
		if sp.SideEffect == "write" && !localWriteCapable() {
			continue
		}
		cmds = append(cmds, buildCustomDescriptor(sp))
	}
	return cmds
}

func resolveCustomSegments(sp customSpec, flags map[string]any) []string {
	trimmed := strings.Trim(sp.Route, "/")
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		switch part {
		case "{workspace_slug}":
			out = append(out, flags["workspace"].(string))
		case "{project_id}":
			out = append(out, flags["project"].(string))
		case "{id}":
			out = append(out, flags["id"].(string))
		case "{work_item_id}":
			out = append(out, flags["work-item"].(string))
		case "{type_id}":
			out = append(out, flags["type-id"].(string))
		case "{property_id}":
			out = append(out, flags["property-id"].(string))
		case "{view_id}":
			out = append(out, flags["view-id"].(string))
		case "{page_id}":
			out = append(out, flags["page-id"].(string))
		case "{template_id}":
			out = append(out, flags["template-id"].(string))
		case "{anchor}":
			out = append(out, flags["anchor"].(string))
		case "{dashboard_id}":
			out = append(out, flags["dashboard-id"].(string))
		case "{widget_id}":
			out = append(out, flags["widget-id"].(string))
		case "{rule_id}":
			out = append(out, flags["rule-id"].(string))
		case "{webhook_id}":
			out = append(out, flags["webhook-id"].(string))
		default:
			out = append(out, part)
		}
	}
	return out
}

func localCustomHandlers() map[string]handler {
	handlers := make(map[string]handler, len(s3AndS4CustomSpecs))
	for _, sp := range s3AndS4CustomSpecs {
		specCopy := sp
		handlers[specCopy.Handler] = func(cmd *cobra.Command, _ []string, input map[string]any) error {
			flags := input["flags"].(map[string]any)
			var body []byte
			if specCopy.Method != http.MethodGet {
				var err error
				body, err = resourceBody(cmd, input)
				if err != nil {
					return err
				}
			}
			var query url.Values
			if rawQ, ok := input["query"].(map[string]any); ok && len(rawQ) > 0 {
				query = url.Values{}
				for k, v := range rawQ {
					query.Set(k, fmt.Sprint(v))
				}
			}
			paginateAll := false
			if specCopy.AllowAll {
				if allVal, ok := flags["all"].(bool); ok {
					paginateAll = allVal
				}
			}
			return apiRequest(cmd, specCopy.Method, resolveCustomSegments(specCopy, flags), query, body, paginateAll)
		}
	}
	return handlers
}

func localCustomCheckRequest(cmd *cobra.Command, r config.Resolved, method, basePrefix, uPath string, q url.Values, body []byte) (bool, error) {
	name := commandName(cmd)
	sp, ok := findCustomSpec(name)
	if !ok {
		return false, nil
	}
	denied := usageError(cmd, "请求超出批准的本机 v1 安全范围，已拦截且未发送网络请求")
	if method != sp.Method {
		return true, denied
	}
	if sp.RequireBody && len(body) == 0 {
		return true, denied
	}
	if method == http.MethodGet && len(body) != 0 {
		return true, denied
	}

	expectedPath := sp.Route
	expectedPath = strings.ReplaceAll(expectedPath, "{workspace_slug}", r.Workspace)
	if strings.Contains(expectedPath, "{project_id}") {
		expectedPath = strings.ReplaceAll(expectedPath, "{project_id}", r.Project)
	}
	for _, pf := range sp.PathFlags {
		val, _ := cmd.Flags().GetString(pf)
		if pf == "anchor" {
			if !anchorRE.MatchString(val) {
				return true, denied
			}
		} else if !itemID.MatchString(val) {
			return true, denied
		}
		placeholder := "{" + strings.ReplaceAll(pf, "-", "_") + "}"
		if pf == "work-item" {
			placeholder = "{work_item_id}"
		}
		expectedPath = strings.ReplaceAll(expectedPath, placeholder, val)
	}
	if uPath != basePrefix+expectedPath {
		return true, denied
	}

	allowedQuery := make([]string, 0, len(sp.QueryFlags))
	for _, qf := range sp.QueryFlags {
		allowedQuery = append(allowedQuery, strings.ReplaceAll(qf, "-", "_"))
	}
	for key, values := range q {
		allowed := false
		for _, ak := range allowedQuery {
			if key == ak {
				allowed = true
				break
			}
		}
		if !allowed || len(values) != 1 || values[0] == "" {
			return true, denied
		}
	}
	return true, nil
}

func localCustomValidateResponse(cmd *cobra.Command, response httpx.Response, project string, query url.Values) (bool, error) {
	name := commandName(cmd)
	sp, ok := findCustomSpec(name)
	if !ok {
		return false, nil
	}
	invalid := &output.Error{Code: "invalid_response", Message: "Unexpected local v1 response or project", Command: name, Exit: 5, APIVersion: "v1", HTTPStatus: response.Status}
	statusOK := false
	for _, code := range sp.ExpectedOK {
		if response.Status == code {
			statusOK = true
			break
		}
	}
	if !statusOK {
		return true, invalid
	}

	switch sp.ResponseFmt {
	case "void", "any":
		return true, nil
	case "object":
		var obj struct {
			ID        string `json:"id"`
			Project   string `json:"project"`
			ProjectID string `json:"project_id"`
		}
		if json.Unmarshal(response.Data, &obj) != nil || !itemID.MatchString(obj.ID) {
			return true, invalid
		}
		if (obj.Project != "" && obj.Project != project) || (obj.ProjectID != "" && obj.ProjectID != project) {
			return true, invalid
		}
		return true, nil
	case "array":
		trimmed := bytes.TrimSpace(response.Data)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			return true, invalid
		}
		return true, nil
	case "page":
		var page map[string]json.RawMessage
		if json.Unmarshal(response.Data, &page) != nil || page["results"] == nil {
			return true, invalid
		}
		if _, _, err := nextPage(page, "v1", query); err != nil {
			return true, invalid
		}
		return true, nil
	case "array_or_page":
		trimmed := bytes.TrimSpace(response.Data)
		if len(trimmed) > 0 && trimmed[0] == '[' {
			return true, nil
		}
		var page map[string]json.RawMessage
		if json.Unmarshal(response.Data, &page) != nil || page["results"] == nil {
			return true, invalid
		}
		if _, _, err := nextPage(page, "v1", query); err != nil {
			return true, invalid
		}
		return true, nil
	default:
		return true, nil
	}
}
