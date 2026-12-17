package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/httpx"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

func localWriteCapable() bool {
	if localOnly == "1" {
		return false
	}
	return localOnly == "rw" || os.Getenv("PLANE_CLI_LOCAL") == "rw"
}

func localWriteAllowed(name string) bool {
	switch name {
	// S2: Work-item core, comments, links, relations
	case "work-item create", "work-item update",
		"work-item-comment create", "work-item-comment update",
		"work-item-link create", "work-item-link update", "work-item-link delete",
		"work-item-relation create", "work-item-relation remove",
		// S3.1: Project, members, invitations, states, labels, estimates
		"project create", "project update",
		"member project create", "member project update", "member project delete",
		"invitation create", "invitation update", "invitation delete",
		"state create", "state update",
		"label create", "label update",
		"estimate create", "estimate update",
		"estimate point create", "estimate point update",
		// S3.2: Cycle, module, milestone
		"cycle create", "cycle update", "cycle archive", "cycle unarchive",
		"cycle add-work-items", "cycle remove-work-item", "cycle transfer-work-items",
		"module create", "module update", "module archive", "module unarchive",
		"module add-work-items", "module remove-work-item",
		"milestone create", "milestone update", "milestone delete", "work-item set-milestone",
		// S3.3: Intake, sticky, attachments, assets
		"intake create", "intake update", "intake delete",
		"sticky create", "sticky update", "sticky delete",
		"attachment create-upload", "attachment upload-file", "attachment confirm-upload", "attachment download", "attachment delete",
		"user-asset create-upload", "user-asset confirm-upload", "user-asset delete",
		"workspace-asset create-upload", "workspace-asset confirm-upload", "workspace-asset download":
		return true
	}
	return localCustomWriteAllowed(name)
}

func checkControlledWriteProfile(cmd *cobra.Command, profile config.Profile, isDaily bool) error {
	if !localWriteCapable() || !isDaily || profile.Mode != "controlled-write" {
		return &output.Error{
			Code:    "operation_unavailable",
			Message: "当前配置处于只读模式（read-only），禁止执行写操作；请先切换至受控写构建与 controlled-write profile",
			Command: commandName(cmd),
			Exit:    7,
		}
	}
	if !localWriteAllowed(commandName(cmd)) {
		return unavailable(commandName(cmd))
	}
	return nil
}

// HighImpactSpec classifies high-impact controlled-write commands with reversibility metadata.
type HighImpactSpec struct {
	Category     string
	Reversible   bool
	RecoveryNote string
}

var highImpactRegistry = map[string]HighImpactSpec{
	// Irreversible deletes / unbinds (no REST restore endpoint on server; do not promise rollback)
	"work-item bulk-delete":     {Category: "destructive_delete", Reversible: false, RecoveryNote: "服务端设置 deleted_at 并异步软删关联记录，无 v1/Web 恢复接口，不承诺回滚"},
	"member project delete":     {Category: "permission_change", Reversible: false, RecoveryNote: "移除项目成员后无原成员关系恢复接口，需重新授权或邀请"},
	"invitation delete":         {Category: "permission_change", Reversible: false, RecoveryNote: "撤销邀请后不可恢复原邀请记录，需重新发送邀请"},
	"work-item-type delete":     {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除工作项类型无 REST 恢复接口，影响已有工作项类型映射"},
	"epic delete":               {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除 Epic 无 REST 恢复接口"},
	"issue-property delete":     {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除自定义属性将影响绑定值且无 REST 恢复接口"},
	"issue-property unbind":     {Category: "destructive_delete", Reversible: false, RecoveryNote: "解除类型属性绑定需重新 bind 才可恢复配置"},
	"milestone delete":          {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除里程碑无 REST 恢复接口"},
	"intake delete":             {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除收集箱条目会软删关联工作项且无 REST 恢复接口"},
	"sticky delete":             {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除便签无 REST 恢复接口"},
	"attachment delete":         {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除附件无 v1 恢复接口"},
	"user-asset delete":         {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除用户资产无 v1 恢复接口"},
	"work-item-link delete":     {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除外链无 REST 恢复接口，仅可重新创建"},
	"worklog delete":            {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除工时记录无 REST 恢复接口"},
	"dashboard delete":          {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除自定义仪表盘及其组件无 REST 恢复接口"},
	"automation delete":         {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除自动化规则无 REST 恢复接口"},
	"webhook delete":            {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除 Webhook 及其订阅无 REST 恢复接口"},
	"saved-view delete":         {Category: "destructive_delete", Reversible: false, RecoveryNote: "删除保存视图（含分享/公开状态）无 REST 恢复接口"},

	// Bulk mutations, archiving, and cross-project/cycle transfers
	"work-item bulk-archive":    {Category: "bulk_archive", Reversible: false, RecoveryNote: "v1 API 无工作项取消归档接口，CLI 不可直接恢复，仅可在 Web 归档箱逐项恢复"},
	"work-item bulk-transfer":   {Category: "cross_project_transfer", Reversible: false, RecoveryNote: "跨项目迁移会重算序号并可能失效跨项目关联/类型绑定，无一键回迁接口"},
	"work-item bulk-edit":       {Category: "bulk_write", Reversible: false, RecoveryNote: "批量改写工作项字段无快照回滚"},
	"work-item bulk-copy":       {Category: "bulk_write", Reversible: false, RecoveryNote: "批量复制会创建多条新工作项，不支持一键撤销"},
	"cycle transfer-work-items": {Category: "cycle_transfer", Reversible: true, RecoveryNote: "可反向执行 transfer-work-items 移回原周期，但会改动两周期统计记录"},
	"cycle archive":             {Category: "reversible_archive", Reversible: true, RecoveryNote: "可通过 cycle unarchive 对称恢复"},
	"module archive":            {Category: "reversible_archive", Reversible: true, RecoveryNote: "可通过 module unarchive 对称恢复"},

	// Member permissions & workflow governance
	"member project create":     {Category: "permission_change", Reversible: true, RecoveryNote: "新增项目成员授权，可通过 member project delete 移除"},
	"member project update":     {Category: "permission_change", Reversible: false, RecoveryNote: "调整成员角色（如降级或改权）前请确认原角色值，CLI 无自动回滚"},
	"invitation create":         {Category: "permission_change", Reversible: true, RecoveryNote: "发送外部/项目邀请，未接受前可通过 invitation delete 取消"},
	"invitation update":         {Category: "permission_change", Reversible: false, RecoveryNote: "更新邀请角色权限需手动记下原值"},
	"workflow enable-rule":      {Category: "workflow_governance", Reversible: true, RecoveryNote: "可通过 workflow disable 关闭"},
	"workflow disable":          {Category: "workflow_governance", Reversible: true, RecoveryNote: "关闭项目工作流约束，可通过 workflow enable-rule 重新启用"},
	"workflow set-transitions":  {Category: "workflow_governance", Reversible: false, RecoveryNote: "全量替换允许状态流转矩阵，执行前应先 list-transitions 备份"},
	"work-item-type mark-default": {Category: "workflow_governance", Reversible: false, RecoveryNote: "切换默认工作项类型，需记住原默认类型 ID 以便反向设回"},
	"work-item-type set-states": {Category: "workflow_governance", Reversible: false, RecoveryNote: "全量替换类型允许状态集合，执行前应先 list-states 备份"},

	// Public sharing, template instantiation & external integrations/secrets
	"saved-view publish":        {Category: "public_share", Reversible: true, RecoveryNote: "生成匿名公开只读快照（Space），虽可 unpublish 撤回但公开期间数据曝光不可撤回"},
	"saved-view unpublish":      {Category: "public_share", Reversible: true, RecoveryNote: "撤回公开快照后可重新 publish，但原有锚点或外链会变更/失效"},
	"saved-view share-set":      {Category: "permission_change", Reversible: false, RecoveryNote: "覆盖视图成员分享名单，执行前请先 share-get 备份"},
	"webhook create":            {Category: "external_integration", Reversible: true, RecoveryNote: "创建外部 Webhook 订阅（默认建议 is_active=false），可通过 webhook delete 删除"},
	"webhook update":            {Category: "external_integration", Reversible: false, RecoveryNote: "修改 Webhook 地址/启用状态或订阅事件"},
	"webhook regenerate-secret": {Category: "secret_rotation", Reversible: false, RecoveryNote: "轮换 Webhook 签名密钥后旧密钥立即失效且不可恢复"},
	"automation create":         {Category: "automation_rule", Reversible: true, RecoveryNote: "新增项目自动化规则（测试态保持 enabled=false），可通过 automation delete 删除"},
	"automation update":         {Category: "automation_rule", Reversible: false, RecoveryNote: "修改自动化规则触发条件或启用状态，需确认防环路与开关边界"},
	"project-template instantiate": {Category: "template_instantiate", Reversible: false, RecoveryNote: "批量生成项目及默认资产，无法一键撤销"},
	"page-template instantiate": {Category: "template_instantiate", Reversible: false, RecoveryNote: "实例化页面需在 Web 端清理"},
}

func highImpactSpec(name string) (HighImpactSpec, bool) {
	s, ok := highImpactRegistry[name]
	return s, ok
}

func checkHighImpactApproval(cmd *cobra.Command, r config.Resolved, profile config.Profile, method, target string, bodyBytes int) error {
	spec, ok := highImpactSpec(commandName(cmd))
	if !ok {
		return nil
	}
	allowed, _ := cmd.Flags().GetBool("allow-high-impact")
	if allowed {
		return nil
	}
	expectedUpdatedAt, _ := cmd.Flags().GetString("if-unmodified-since")
	recordControlledAudit(cmd, r, profile, method, target, bodyBytes, false, expectedUpdatedAt, "blocked_high_impact", 0, 7, "high_impact_approval_required")
	return &output.Error{
		Code:    "high_impact_approval_required",
		Message: fmt.Sprintf("高影响操作 [%s] 默认禁止 Agent 自主执行（reversible=%v：%s）；如已获明哥审批，请先 --dry-run 核对范围后再显式追加 --allow-high-impact --yes", spec.Category, spec.Reversible, spec.RecoveryNote),
		Command: commandName(cmd),
		Exit:    7,
	}
}

func controlledDryRunPayload(cmdName, method, target, apiVersion string, body []byte, expectedUpdatedAt string) map[string]any {
	keys := []string{}
	var parsed any
	if len(body) > 0 && json.Unmarshal(body, &parsed) == nil {
		if obj, ok := parsed.(map[string]any); ok {
			for k := range obj {
				keys = append(keys, k)
			}
		}
	}
	payload := map[string]any{
		"method":                       method,
		"url":                          target,
		"body_present":                 len(body) != 0,
		"body_keys":                    keys,
		"api_version":                  apiVersion,
		"mode":                         "controlled-write",
		"requires_confirmation":        true,
		"expected_updated_at":          expectedUpdatedAt,
		"dry_run":                      true,
		"high_impact":                  false,
		"requires_high_impact_approval": false,
	}
	if spec, ok := highImpactSpec(cmdName); ok {
		payload["high_impact"] = true
		payload["impact_category"] = spec.Category
		payload["reversible"] = spec.Reversible
		payload["recovery_note"] = spec.RecoveryNote
		payload["requires_high_impact_approval"] = true
	}
	return payload
}

func preflightControlledConcurrency(cmd *cobra.Command, r config.Resolved, client *httpx.Client, header, token, method, target string) error {
	if cmd.Flags().Lookup("if-unmodified-since") == nil || !cmd.Flags().Changed("if-unmodified-since") {
		return nil
	}
	expected, _ := cmd.Flags().GetString("if-unmodified-since")
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return usageError(cmd, "--if-unmodified-since 不能为空")
	}
	if method != http.MethodPatch && method != http.MethodDelete && commandName(cmd) != "work-item-relation remove" {
		return usageError(cmd, "--if-unmodified-since 仅适用于更新或删除操作")
	}
	u, err := url.Parse(target)
	if err != nil {
		return usageError(cmd, "Invalid target URL for concurrency check")
	}
	baseU, baseErr := url.Parse(r.BaseURL)
	if baseErr != nil {
		return usageError(cmd, "Invalid base URL for concurrency check")
	}
	prefix := strings.TrimRight(baseU.EscapedPath(), "/")
	relPath := strings.TrimPrefix(u.EscapedPath(), prefix)
	relPath = strings.TrimSuffix(relPath, "/remove/")
	relPath = strings.Trim(relPath, "/")
	segments := strings.Split(relPath, "/")

	resp, err := client.DoRead(cmd.Context(), http.MethodGet, segments, nil, nil, header, token)
	if err != nil {
		return apiTransportError(cmd, r.APIVersion, err)
	}
	if resp.Status != 200 || localEcho(resp.Data, os.Getenv("PLANE_CLI_API_KEY")) {
		return &output.Error{
			Code:       "concurrency_conflict",
			Message:    "并发前检读取目标失败，已中止写入",
			Command:    commandName(cmd),
			Exit:       1,
			APIVersion: r.APIVersion,
			HTTPStatus: resp.Status,
		}
	}
	var snap struct {
		Project   string `json:"project"`
		ProjectID string `json:"project_id"`
		UpdatedAt string `json:"updated_at"`
	}
	if json.Unmarshal(resp.Data, &snap) != nil || (snap.Project != "" && snap.Project != r.Project) || (snap.ProjectID != "" && snap.ProjectID != r.Project) {
		return &output.Error{
			Code:       "invalid_response",
			Message:    "并发前检响应异常或跨项目不一致，已中止写入",
			Command:    commandName(cmd),
			Exit:       5,
			APIVersion: r.APIVersion,
			HTTPStatus: resp.Status,
		}
	}
	if snap.UpdatedAt != expected {
		recordControlledAudit(cmd, r, config.Profile{Role: ""}, method, target, 0, false, expected, "conflict", resp.Status, 1, "concurrency_conflict")
		return &output.Error{
			Code:       "concurrency_conflict",
			Message:    "目标资源已变更（updated_at 不一致），已取消写入请先重新读取最新状态",
			Command:    commandName(cmd),
			Exit:       1,
			APIVersion: r.APIVersion,
			HTTPStatus: resp.Status,
		}
	}
	return nil
}

func recordControlledAudit(cmd *cobra.Command, r config.Resolved, p config.Profile, method, target string, bodyBytes int, dryRun bool, expectedUpdatedAt, outcome string, httpStatus, exitCode int, errCode string) {
	if !localMode() || config.TestLauncherActive(os.Getenv) {
		return
	}
	u, err := url.Parse(target)
	path := target
	if err == nil {
		path = u.EscapedPath()
	}
	spec, isHigh := highImpactSpec(commandName(cmd))
	_ = config.AppendAuditLog(cmd.Context(), config.AuditEntry{
		Timestamp:         time.Now().UTC().Format(time.RFC3339Nano),
		Environment:       p.Environment,
		Profile:           r.Name,
		Role:              p.Role,
		Command:           commandName(cmd),
		Method:            method,
		TargetPath:        path,
		BodyBytes:         bodyBytes,
		DryRun:            dryRun,
		HighImpact:        isHigh,
		ImpactCategory:    spec.Category,
		ExpectedUpdatedAt: expectedUpdatedAt,
		Outcome:           outcome,
		HTTPStatus:        httpStatus,
		ExitCode:          exitCode,
		ErrorCode:         errCode,
	})
}
