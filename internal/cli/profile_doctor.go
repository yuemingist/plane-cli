package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"

	skillassets "github.com/foae/plane-cli/v2"
	"github.com/foae/plane-cli/v2/internal/auth"
	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/httpx"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

func doctorDescriptor(apiFlag, profileFlag spec.Flag) spec.Command {
	flags := []spec.Flag{apiFlag, profileFlag,
		{Name: "role", Type: "string", Binding: "/flags/role", Description: "核对执行角色"},
		{Name: "online", Type: "boolean", Binding: "/flags/online", Description: "仅探测当前用户和批准项目（最多两次 GET，可能更新服务端访问记录）", ExclusiveWith: []string{"offline"}},
		{Name: "offline", Type: "boolean", Binding: "/flags/offline", Description: "仅本地检查（默认）", ExclusiveWith: []string{"online"}},
	}
	schema := object(fields{"arguments": arrayOf(nonempty(0), 0, 1), "flags": object(fields{"api-version": choices("v1"), "role": nonempty(0), "profile": nonempty(0), "online": boolean(), "offline": boolean()})}, "arguments", "flags")
	raw, _ := json.Marshal(schema)
	return spec.Command{Path: []string{"profile", "doctor"}, Handler: "profile-doctor", Summary: "检查日常配置与运行环境（默认离线，不显示凭据）", Local: true, SideEffect: "none", Versions: map[string]spec.Variant{"v1": {Flags: flags, Schema: raw}}}
}

type doctorCheck struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Recovery string `json:"recovery"`
	Details  fields `json:"details"`
}

func passed(id, message string, details fields) doctorCheck {
	return doctorCheck{id, "pass", "ok", message, "", details}
}
func (c *doctorCheck) warn(code, msg, advice string) {
	c.Status, c.Code, c.Message, c.Recovery = "warn", code, msg, advice
}
func (c *doctorCheck) fail(e *output.Error) {
	localRecovery(e)
	c.Status, c.Code, c.Message, c.Recovery = "fail", e.Code, e.Message, e.Recovery
}
func doctorError(code, message string, exit int) *output.Error {
	return &output.Error{Command: "profile doctor", Code: code, Message: message, Exit: exit}
}

func doctorHandler(build Build, out io.Writer) handler {
	return func(cmd *cobra.Command, args []string, _ fields) error {
		flags := settingFlags(cmd)
		if len(args) == 1 {
			if f, ok := flags["profile"]; ok && f != args[0] {
				return usageError(cmd, "profile 名称与 --profile 不一致")
			}
			flags["profile"] = args[0]
		}
		build.Mode, build.Origin = LocalBuildMetadata()
		checks := []doctorCheck{binaryCheck(build)}
		r, p, _, err := config.ResolveDailyProfileWithMode(flags, os.Getenv, localWriteCapable())
		profile := passed("profile_and_transport", "日常配置与传输策略匹配", fields{"source": "daily-profile"})
		var failure *output.Error
		if config.TestLauncherActive(os.Getenv) {
			err = errors.New("测试启动器禁止与日常配置混用")
		}
		if err != nil {
			msg := "日常配置、批准目标或角色无效"
			if errors.Is(err, config.ErrProdTransport) || errors.Is(err, config.ErrProdApproval) || errors.Is(err, config.ErrControlledModeDisabled) {
				msg = err.Error()
			}
			failure = doctorError("configuration_error", msg, 1)
			profile.fail(failure)
		} else {
			u, _ := url.Parse(r.BaseURL)
			profile.Details = fields{"source": "daily-profile", "mode": p.Mode, "role": p.Role, "prod_approved": p.ProdApproved, "transport": u.Scheme, "target_matches": true}
		}
		// Check only presence. Do not resolve a credential until online was requested.
		present := os.Getenv("PLANE_CLI_API_KEY") != ""
		credentials := passed("credentials_and_audit", "凭据环境变量在位，配置与审计权限符合要求", fields{"present": present})
		var credentialErr *output.Error
		if config.CheckDailyFiles() != nil {
			credentialErr = doctorError("configuration_error", "配置目录或文件不安全或不可写", 1)
			credentialErr.Recovery = "请核对配置目录 0700、配置文件与审计文件 0600 及当前用户归属。"
		} else if !present {
			credentialErr = doctorError("authentication_required", "缺少运行时密钥", 3)
		}
		if credentialErr != nil {
			credentials.fail(credentialErr)
			if failure == nil {
				failure = credentialErr
			}
		}
		checks = append(checks, profile, credentials, skillSyncCheck(build))
		if online, _ := cmd.Flags().GetBool("online"); online && failure == nil {
			check := passed("connectivity_and_access", "当前用户与目标项目可访问", fields{})
			failure = probeProfile(cmd, r, p, check.Details)
			if failure != nil {
				check.fail(failure)
			} else if check.Details["membership"] == "unknown" {
				check.warn("membership_unknown", "项目可见，实例未报告成员资格", "请在项目成员列表中核实，勿将项目可见性视为写授权。")
			}
			checks = append(checks, check)
		}
		counts := map[string]int{"pass": 0, "warn": 0, "fail": 0}
		for _, c := range checks {
			counts[c.Status]++
		}
		overall := "ok"
		if counts["warn"] > 0 {
			overall = "warn"
		}
		if failure != nil {
			overall = "fail"
		}
		report := fields{"overall_status": overall, "summary": counts, "checks": checks}
		if failure != nil {
			failure.Checks, _ = json.Marshal(report)
			return failure
		}
		if format, _ := cmd.Flags().GetString("output"); format == "table" {
			return writeLocalTable(cmd, out, checks)
		}
		return output.Success(out, commandName(cmd), report)
	}
}
func binaryCheck(build Build) doctorCheck {
	c := passed("binary_and_mode", "当前构建与 PATH 一致", fields{"mode": build.Mode, "origin": build.Origin, "version": build.Version, "commit": build.Commit})
	exe, err := os.Executable()
	if err != nil {
		c.warn("binary_unknown", "无法核对当前二进制", "请核对 PATH 与 plane-cli version。")
		return c
	}
	path, err := exec.LookPath(filepath.Base(exe))
	if err != nil {
		c.warn("path_missing", "当前二进制不在 PATH 中", "请核对 PATH 中的安装目录顺序。")
		return c
	}
	a, errA := os.Stat(exe)
	b, errB := os.Stat(path)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		c.warn("path_shadowed", "PATH 优先命中其他同名二进制", "请将受管安装目录置于 PATH 前部并核对 plane-cli version。")
	}
	return c
}
func skillSyncCheck(build Build) doctorCheck {
	c := passed("skill_sync", "已安装技能的清单与当前构建一致", fields{})
	bundle, bundleErr := skillBundle(build)
	validCommit := bundleErr == nil && skillassets.ValidCommit(bundle.Metadata.SourceCommit)
	installed := 0
	for _, parent := range skillHostDirs() {
		info, err := os.Lstat(filepath.Join(parent, "plane-cli"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		installed++
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || !validCommit {
			c.warn("skill_drift", "技能清单不可验证或与构建不一致", "请核对已安装技能的版本、来源提交与构建模式后运行 plane-cli skill install --skills-dir <技能根目录> --overwrite --yes。")
			continue
		}
		st, err := inspectSkillParent(parent, bundle)
		if err != nil || st.Status != "up_to_date" {
			if st.Status == "modified" {
				c.warn("skill_modified", "技能目录存在本地改稿或非纯净文件", "请先备份并移走目标目录中的本地修改后，再运行 plane-cli skill install --skills-dir <技能根目录> --yes。")
			} else {
				c.warn("skill_drift", "技能清单不可验证或与构建不一致", "请核对已安装技能的版本、来源提交与构建模式后运行 plane-cli skill install --skills-dir <技能根目录> --overwrite --yes。")
			}
		}
	}
	if installed == 0 {
		c.warn("skill_missing", "未发现已安装技能清单", "如需 Agent 集成，请运行 plane-cli skill install --skills-dir <技能根目录> --yes。")
	}
	c.Details["installed"] = installed
	return c
}

func probeProfile(cmd *cobra.Command, r config.Resolved, p config.Profile, details fields) *output.Error {
	total, request := r.Deadlines()
	ctx, cancel := context.WithTimeout(cmd.Context(), total)
	defer cancel()
	cred, status, err := auth.Resolve(r, os.Getenv)
	if err != nil || status.Status == "missing" {
		return doctorError("authentication_required", "无法读取运行时凭据", 3)
	}
	client, err := httpx.New(r.BaseURL, request, r.CAFile)
	if err != nil {
		return doctorError("configuration_error", "无法初始化传输", 1)
	}
	for i, segments := range [][]string{{"api", "v1", "users", "me"}, {"api", "v1", "workspaces", r.Workspace, "projects", r.Project}} {
		resp, err := client.DoRead(ctx, "GET", segments, nil, nil, cred.Header, cred.Token)
		if err != nil {
			mapped := apiTransportError(cmd, "v1", err)
			transportRecovery(mapped, p)
			return mapped.(*output.Error)
		}
		var result struct {
			ID     string `json:"id"`
			Member *bool  `json:"is_member"`
			Role   *int   `json:"member_role"`
			Active *bool  `json:"is_active"`
		}
		if resp.Status != 200 || localEcho(resp.Data, cred.Token) || json.Unmarshal(resp.Data, &result) != nil || !itemID.MatchString(result.ID) || (i == 1 && result.ID != r.Project) {
			return doctorError("invalid_response", "用户或项目响应无效，或目标不匹配", 5)
		}
		if i == 0 {
			if result.Active != nil && !*result.Active {
				return doctorError("auth_error", "当前用户已停用", 3)
			}
			continue
		}
		details["membership"] = "unknown"
		if result.Member != nil {
			if !*result.Member {
				e := doctorError("auth_error", "当前账号不是批准项目的成员", 3)
				e.Recovery = "请向项目管理员核实成员资格，项目可见不代表已授权。"
				return e
			}
			details["membership"] = "active"
		}
		if result.Role != nil {
			details["member_role"] = *result.Role
		}
	}
	return nil
}
