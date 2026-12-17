package cli

import (
	"encoding/json"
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

func controlledDryRunPayload(method, target string, apiVersion string, body []byte, expectedUpdatedAt string) map[string]any {
	keys := []string{}
	var parsed any
	if len(body) > 0 && json.Unmarshal(body, &parsed) == nil {
		if obj, ok := parsed.(map[string]any); ok {
			for k := range obj {
				keys = append(keys, k)
			}
		}
	}
	return map[string]any{
		"method":                method,
		"url":                   target,
		"body_present":          len(body) != 0,
		"body_keys":             keys,
		"api_version":           apiVersion,
		"mode":                  "controlled-write",
		"requires_confirmation": true,
		"expected_updated_at":   expectedUpdatedAt,
		"dry_run":               true,
	}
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
	_ = config.AppendAuditLog(cmd.Context(), config.AuditEntry{
		Timestamp:         time.Now().UTC().Format(time.RFC3339Nano),
		Profile:           r.Name,
		Role:              p.Role,
		Command:           commandName(cmd),
		Method:            method,
		TargetPath:        path,
		BodyBytes:         bodyBytes,
		DryRun:            dryRun,
		ExpectedUpdatedAt: expectedUpdatedAt,
		Outcome:           outcome,
		HTTPStatus:        httpStatus,
		ExitCode:          exitCode,
		ErrorCode:         errCode,
	})
}
