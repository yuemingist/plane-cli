package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

func profileHandlers(out io.Writer) map[string]handler {
	return map[string]handler{
		"profile-list": func(cmd *cobra.Command, _ []string, _ map[string]any) error {
			f, path, err := config.ReadDailyProfiles()
			if err != nil {
				return settingsError(cmd, err)
			}
			if format, _ := cmd.Flags().GetString("output"); format == "table" {
				return profileTable(cmd, out, f)
			}
			return output.Success(out, commandName(cmd), map[string]any{
				"config_file":          path,
				"default_profile":      f.DefaultProfile,
				"profiles":             f.Profiles,
				"test_launcher_active": config.TestLauncherActive(os.Getenv),
				"credentials_in_file":  false,
			})
		},
		"profile-show": func(cmd *cobra.Command, args []string, _ map[string]any) error {
			flags := settingFlags(cmd)
			if len(args) == 1 {
				flags["profile"] = args[0]
			}
			_, path, err := config.ReadDailyProfiles()
			if err != nil {
				return settingsError(cmd, err)
			}
			if config.TestLauncherActive(os.Getenv) && flags["profile"] == "" {
				r, err := config.ResolveLocal(flags, os.Getenv)
				if err != nil {
					return settingsError(cmd, err)
				}
				return output.Success(out, commandName(cmd), map[string]any{
					"source":          "test-launcher",
					"config_file":     path,
					"base_url":        r.BaseURL,
					"api_version":     r.APIVersion,
					"workspace":       r.Workspace,
					"project":         r.Project,
					"mode":            "read-only",
					"api_key_present": os.Getenv("PLANE_CLI_API_KEY") != "",
				})
			}
			r, p, name, err := config.ResolveDailyProfileWithMode(flags, os.Getenv, localWriteCapable())
			if err != nil {
				if errors.Is(err, config.ErrUnsupportedProfileVersion) {
					return &output.Error{Code: "unsupported_version", Message: err.Error(), Command: commandName(cmd), Exit: 7}
				}
				if errors.Is(err, config.ErrControlledModeDisabled) {
					return &output.Error{Code: "operation_unavailable", Message: err.Error(), Command: commandName(cmd), Exit: 7}
				}
				return settingsError(cmd, err)
			}
			return output.Success(out, commandName(cmd), map[string]any{
				"source":          "daily-profile",
				"config_file":     path,
				"profile":         name,
				"environment":     p.Environment,
				"prod_approved":   p.ProdApproved,
				"base_url":        r.BaseURL,
				"api_version":     r.APIVersion,
				"workspace":       r.Workspace,
				"project":         r.Project,
				"role":            p.Role,
				"mode":            p.Mode,
				"api_key_present": os.Getenv("PLANE_CLI_API_KEY") != "",
			})
		},
		"profile-set": func(cmd *cobra.Command, args []string, _ map[string]any) error {
			name := strings.TrimSpace(args[0])
			if name == "" || strings.ContainsAny(name, " \t\r\n/\\") {
				return usageError(cmd, "profile 名称不能为空或包含空白/斜杠")
			}
			baseURL, _ := cmd.Flags().GetString("base-url")
			workspace, _ := cmd.Flags().GetString("workspace")
			project, _ := cmd.Flags().GetString("project")
			role, _ := cmd.Flags().GetString("role")
			env, _ := cmd.Flags().GetString("environment")
			mode, _ := cmd.Flags().GetString("mode")
			allowProd, _ := cmd.Flags().GetBool("allow-prod")
			makeDefault, _ := cmd.Flags().GetBool("default")
			p, err := config.ValidateProfileWithOptions(config.Profile{
				Environment:  env,
				BaseURL:      baseURL,
				APIVersion:   "v1",
				Workspace:    workspace,
				Project:      project,
				Role:         role,
				Mode:         mode,
				ProdApproved: allowProd,
			}, localWriteCapable(), allowProd)
			if err != nil {
				if errors.Is(err, config.ErrUnsupportedProfileVersion) {
					return &output.Error{Code: "unsupported_version", Message: err.Error(), Command: commandName(cmd), Exit: 7}
				}
				if errors.Is(err, config.ErrControlledModeDisabled) {
					return &output.Error{Code: "operation_unavailable", Message: err.Error(), Command: commandName(cmd), Exit: 7}
				}
				return settingsError(cmd, err)
			}
			path, err := config.UpdateDailyProfiles(cmd.Context(), func(f *config.ProfileFile) error {
				f.Profiles[name] = p
				if makeDefault || f.DefaultProfile == "" {
					f.DefaultProfile = name
				}
				return nil
			})
			if err != nil {
				return localError(cmd, err)
			}
			return output.Success(out, commandName(cmd), map[string]any{
				"profile":             name,
				"config_file":         path,
				"profile_data":        p,
				"credentials_in_file": false,
				"status":              "completed",
			})
		},
		"profile-use": func(cmd *cobra.Command, args []string, _ map[string]any) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usageError(cmd, "profile 名称不能为空")
			}
			path, err := config.UpdateDailyProfiles(cmd.Context(), func(f *config.ProfileFile) error {
				if _, ok := f.Profiles[name]; !ok {
					return errors.New("指定的 profile 不存在")
				}
				f.DefaultProfile = name
				return nil
			})
			if err != nil {
				return settingsError(cmd, err)
			}
			return output.Success(out, commandName(cmd), map[string]any{
				"default_profile": name,
				"config_file":     path,
				"status":          "completed",
			})
		},
		"profile-remove": func(cmd *cobra.Command, args []string, _ map[string]any) error {
			yes, _ := cmd.Flags().GetBool("yes")
			if !yes {
				return &output.Error{Code: "confirmation_required", Message: "删除日常配置需要显式传入 --yes", Command: commandName(cmd), Exit: 2}
			}
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usageError(cmd, "profile 名称不能为空")
			}
			path, err := config.UpdateDailyProfiles(cmd.Context(), func(f *config.ProfileFile) error {
				if _, ok := f.Profiles[name]; !ok {
					return errors.New("指定的 profile 不存在")
				}
				delete(f.Profiles, name)
				if f.DefaultProfile == name {
					f.DefaultProfile = ""
				}
				return nil
			})
			if err != nil {
				return settingsError(cmd, err)
			}
			return output.Success(out, commandName(cmd), map[string]any{
				"removed_profile": name,
				"config_file":     path,
				"status":          "completed",
			})
		},
	}
}

func localProfileModeGuard(cmd *cobra.Command) error {
	if !localMode() || localWriteCapable() || commandName(cmd) != "profile set" {
		return nil
	}
	if mode, _ := cmd.Flags().GetString("mode"); strings.TrimSpace(mode) == "controlled-write" {
		return &output.Error{Code: "operation_unavailable", Message: config.ErrControlledModeDisabled.Error(), Command: "profile set", Exit: 7}
	}
	return nil
}

func localProfileCommands() []spec.Command {
	apiFlag := spec.Flag{Name: "api-version", Type: "string", Binding: "/flags/api-version", Description: "仅支持 API v1（API v1 only）"}
	profileFlag := spec.Flag{Name: "profile", Type: "string", Binding: "/flags/profile", Description: "指定日常 profile 名称"}
	modeDesc := "权限模式（默认 read-only；controlled-write 仅限受控写产物）"
	modeEnum := `"read-only","controlled-write"`
	if !localWriteCapable() {
		modeDesc = "权限模式（仅支持 read-only）"
		modeEnum = `"read-only"`
	}
	return []spec.Command{
		doctorDescriptor(apiFlag, profileFlag),
		{
			Path:       []string{"profile", "list"},
			Handler:    "profile-list",
			Summary:    "列出日常非敏感配置（不含密钥）",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags:  []spec.Flag{apiFlag},
					Schema: json.RawMessage(`{"type":"object","properties":{"arguments":{"type":"array","maxItems":0},"flags":{"type":"object","properties":{"api-version":{"type":"string","const":"v1"}},"additionalProperties":false}},"required":["arguments","flags"],"additionalProperties":false}`),
				},
			},
		},
		{
			Path:       []string{"profile", "show"},
			Handler:    "profile-show",
			Summary:    "查看当前生效配置、角色与环境变量鉴权状态（不含密钥）",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags:  []spec.Flag{apiFlag, profileFlag},
					Schema: json.RawMessage(`{"type":"object","properties":{"arguments":{"type":"array","items":{"type":"string","minLength":1},"maxItems":1},"flags":{"type":"object","properties":{"api-version":{"type":"string","const":"v1"},"profile":{"type":"string","minLength":1}},"additionalProperties":false}},"required":["arguments","flags"],"additionalProperties":false}`),
				},
			},
		},
		{
			Path:       []string{"profile", "set"},
			Handler:    "profile-set",
			Summary:    "保存或更新日常配置（" + localModeLabel() + "，禁云端与密钥）",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags: []spec.Flag{
						apiFlag,
						{Name: "base-url", Type: "string", Required: true, Binding: "/flags/base-url", Description: "实例根地址（如 http://127.0.0.1:8000，禁云端）"},
						{Name: "workspace", Type: "string", Required: true, Binding: "/flags/workspace", Description: "工作区 slug"},
						{Name: "project", Type: "string", Required: true, Binding: "/flags/project", Description: "项目小写 UUID"},
						{Name: "role", Type: "string", Required: true, Binding: "/flags/role", Description: "绑定角色（owner/pm/product/tech/fe/be/qa/ops）"},
						{Name: "environment", Type: "string", Binding: "/flags/environment", Description: "环境标识（默认 dev；使用 prod/production 须同时传 --allow-prod，禁 cloud）"},
						{Name: "allow-prod", Type: "boolean", Binding: "/flags/allow-prod", Description: "显式授权配置自有体验生产环境（仍严禁 *.plane.so）"},
						{Name: "mode", Type: "string", Binding: "/flags/mode", Description: modeDesc},
						{Name: "default", Type: "boolean", Binding: "/flags/default", Description: "设为默认日常 profile"},
					},
					Schema: json.RawMessage(`{"type":"object","properties":{"arguments":{"type":"array","items":{"type":"string","minLength":1},"minItems":1,"maxItems":1},"flags":{"type":"object","properties":{"api-version":{"type":"string","const":"v1"},"base-url":{"type":"string","minLength":1},"workspace":{"type":"string","minLength":1},"project":{"type":"string","minLength":36},"role":{"type":"string","enum":["owner","pm","product","tech","fe","be","qa","ops"]},"environment":{"type":"string","minLength":1},"allow-prod":{"type":"boolean"},"mode":{"type":"string","enum":[` + modeEnum + `]},"default":{"type":"boolean"}},"required":["base-url","workspace","project","role"],"additionalProperties":false}},"required":["arguments","flags"],"additionalProperties":false}`),
				},
			},
		},
		{
			Path:       []string{"profile", "use"},
			Handler:    "profile-use",
			Summary:    "切换默认日常 profile",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags:  []spec.Flag{apiFlag},
					Schema: json.RawMessage(`{"type":"object","properties":{"arguments":{"type":"array","items":{"type":"string","minLength":1},"minItems":1,"maxItems":1},"flags":{"type":"object","properties":{"api-version":{"type":"string","const":"v1"}},"additionalProperties":false}},"required":["arguments","flags"],"additionalProperties":false}`),
				},
			},
		},
		{
			Path:       []string{"profile", "remove"},
			Handler:    "profile-remove",
			Summary:    "移除指定日常 profile（不删二进制或用户环境变量）",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags: []spec.Flag{
						apiFlag,
						{Name: "yes", Type: "boolean", Binding: "/flags/yes", Description: "确认移除该 profile"},
					},
					Schema: json.RawMessage(`{"type":"object","properties":{"arguments":{"type":"array","items":{"type":"string","minLength":1},"minItems":1,"maxItems":1},"flags":{"type":"object","properties":{"api-version":{"type":"string","const":"v1"},"yes":{"type":"boolean"}},"additionalProperties":false}},"required":["arguments","flags"],"additionalProperties":false}`),
				},
			},
		},
	}
}
