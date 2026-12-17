package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const ProfileFileName = "profiles.json"

// ErrUnsupportedProfileVersion indicates a daily profile targets a disallowed API version.
var ErrUnsupportedProfileVersion = errors.New("本机模式仅支持 API v1，禁止切换到其他版本")

var ErrProdApproval = errors.New("配置自建生产环境须显式传入 --allow-prod")
var ErrProdTransport = errors.New("生产环境禁止向非本机明文 HTTP 地址发送 API Key")

// ErrControlledModeDisabled indicates controlled-write was requested on a read-only build.
var ErrControlledModeDisabled = errors.New("当前只读锁定产物仅支持 read-only 模式，禁止启用 controlled-write")

var AllowedRoles = []string{"owner", "pm", "product", "tech", "fe", "be", "qa", "ops"}

// Profile stores strictly nonsecret daily target configuration for HaveShu roles.
type Profile struct {
	Environment  string `json:"environment"`
	BaseURL      string `json:"base_url"`
	APIVersion   string `json:"api_version"`
	Workspace    string `json:"workspace"`
	Project      string `json:"project"`
	Role         string `json:"role"`
	Mode         string `json:"mode"`
	ProdApproved bool   `json:"prod_approved,omitempty"`
}

// ProfileFile persists named daily nonsecret profiles separately from test launchers.
type ProfileFile struct {
	Version        int                `json:"version"`
	DefaultProfile string             `json:"default_profile,omitempty"`
	Profiles       map[string]Profile `json:"profiles"`
}

// DailyDirectory returns the dedicated HaveShu nonsecret profile directory and file name.
func DailyDirectory() (string, string, error) {
	if p := os.Getenv("PLANE_CLI_PROFILE_FILE"); p != "" {
		dir, name := filepath.Split(p)
		if dir == "" || name == "" || name == "." || name == ".." {
			return "", "", errors.New("无效的 PLANE_CLI_PROFILE_FILE 路径")
		}
		return filepath.Clean(dir), name, nil
	}
	if s := os.Getenv("PLANE_CLI_CONFIG_DIR"); s != "" {
		return s, ProfileFileName, nil
	}
	s, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(s, "haveshu-plane-cli"), ProfileFileName, nil
}

// TestLauncherActive reports whether the isolated offline/smoke test launcher env is active.
func TestLauncherActive(getenv func(string) string) bool {
	return getenv("PLANE_CLI_TEST_LAUNCHER") != "" ||
		getenv("PLANE_CLI_LOCAL_BASE_URL") != "" ||
		getenv("PLANE_CLI_LOCAL_WORKSPACE") != "" ||
		getenv("PLANE_CLI_LOCAL_PROJECT") != ""
}

func isCloudHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == "plane.so" || strings.HasSuffix(h, ".plane.so")
}

// ValidateProfile checks nonsecret daily profile constraints and blocks cloud/prod/v2 drift.
func ValidateProfile(p Profile) (Profile, error) {
	return ValidateProfileWithOptions(p, false, false)
}

// ValidateProfileWithMode validates daily profiles with explicit controlled-write opt-in.
func ValidateProfileWithMode(p Profile, allowControlled bool) (Profile, error) {
	return ValidateProfileWithOptions(p, allowControlled, false)
}

// ValidateProfileWithOptions validates daily profiles with explicit controlled-write and self-hosted prod opt-ins.
func ValidateProfileWithOptions(p Profile, allowControlled, allowProd bool) (Profile, error) {
	p.Environment = strings.TrimSpace(p.Environment)
	if p.Environment == "" {
		p.Environment = "dev"
	}
	switch strings.ToLower(p.Environment) {
	case "cloud":
		return p, errors.New("日常模式禁止配置云端环境")
	case "prod", "production":
		if !allowProd {
			return p, ErrProdApproval
		}
		p.Environment = strings.ToLower(p.Environment)
		p.ProdApproved = true
	default:
		p.ProdApproved = false
	}
	if p.APIVersion == "" {
		p.APIVersion = "v1"
	}
	if p.APIVersion != "v1" {
		return p, ErrUnsupportedProfileVersion
	}
	if p.Mode == "" {
		p.Mode = "read-only"
	}
	switch p.Mode {
	case "read-only":
	case "controlled-write":
		if !allowControlled {
			return p, ErrControlledModeDisabled
		}
	default:
		return p, errors.New("profile mode 仅支持 read-only 或 controlled-write")
	}
	base, err := CanonicalBase(p.BaseURL)
	if err != nil {
		return p, err
	}
	u, err := url.Parse(base)
	if err != nil || isCloudHost(u.Hostname()) {
		return p, errors.New("本机模式禁止连接云端 plane.so 实例")
	}
	if p.ProdApproved && u.Scheme == "http" {
		switch strings.ToLower(u.Hostname()) {
		case "127.0.0.1", "localhost", "::1":
		default:
			return p, ErrProdTransport
		}
	}
	p.BaseURL = base
	if !localSlug.MatchString(p.Workspace) {
		return p, errors.New("工作区 slug 格式无效")
	}
	if !localUUID.MatchString(p.Project) {
		return p, errors.New("项目必须为小写 UUID")
	}
	if !slices.Contains(AllowedRoles, p.Role) {
		return p, errors.New("角色必须为 owner/pm/product/tech/fe/be/qa/ops 之一")
	}
	return p, nil
}

// ReadDailyProfiles loads the nonsecret daily profile file without creating directories.
func ReadDailyProfiles() (ProfileFile, string, error) {
	dir, name, err := DailyDirectory()
	if err != nil {
		return ProfileFile{}, "", err
	}
	fullPath := filepath.Join(dir, name)
	s, err := Open(dir, false)
	if errors.Is(err, os.ErrNotExist) {
		return ProfileFile{Version: Version, Profiles: map[string]Profile{}}, fullPath, nil
	}
	if err != nil {
		return ProfileFile{}, fullPath, err
	}
	defer func() { _ = s.Close() }()
	f, err := loadProfileStore(s, name)
	return f, fullPath, err
}

func loadProfileStore(s *Store, name string) (ProfileFile, error) {
	f := ProfileFile{Version: Version, Profiles: map[string]Profile{}}
	b, err := s.Read(name)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return f, errors.New("日常配置 JSON 无效或包含未允许字段（严禁写入密钥）")
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return f, errors.New("日常配置 JSON 格式无效")
	}
	if f.Version != Version {
		return f, errors.New("不支持的日常配置版本")
	}
	if f.Profiles == nil {
		f.Profiles = map[string]Profile{}
	}
	return f, nil
}

// UpdateDailyProfiles locks, validates, and atomically writes the daily profile file.
func UpdateDailyProfiles(ctx context.Context, change func(*ProfileFile) error) (string, error) {
	dir, name, err := DailyDirectory()
	if err != nil {
		return "", err
	}
	s, err := Open(dir, true)
	if err != nil {
		return "", err
	}
	defer func() { _ = s.Close() }()
	unlock, err := s.Lock(ctx, name+".lock")
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()
	f, err := loadProfileStore(s, name)
	if err != nil {
		return "", err
	}
	if err := change(&f); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return "", err
	}
	if err := s.Write(name, append(b, '\n')); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// AuditEntry records a sanitized nonsecret mutation audit line in audit.jsonl.
type AuditEntry struct {
	Timestamp         string `json:"timestamp"`
	Environment       string `json:"environment,omitempty"`
	Profile           string `json:"profile,omitempty"`
	Role              string `json:"role,omitempty"`
	Command           string `json:"command"`
	Method            string `json:"method"`
	TargetPath        string `json:"target_path"`
	BodyBytes         int    `json:"body_bytes"`
	DryRun            bool   `json:"dry_run"`
	HighImpact        bool   `json:"high_impact,omitempty"`
	ImpactCategory    string `json:"impact_category,omitempty"`
	ExpectedUpdatedAt string `json:"expected_updated_at,omitempty"`
	Outcome           string `json:"outcome"`
	HTTPStatus        int    `json:"http_status,omitempty"`
	ExitCode          int    `json:"exit_code"`
	ErrorCode         string `json:"error_code,omitempty"`
}

// AppendAuditLog writes one nonsecret JSONL audit record next to profiles.json.
func AppendAuditLog(ctx context.Context, entry AuditEntry) error {
	dir, _, err := DailyDirectory()
	if err != nil {
		return err
	}
	s, err := Open(dir, true)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	unlock, err := s.Lock(ctx, "audit.jsonl.lock")
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()
	prev, err := s.Read("audit.jsonl")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return s.Write("audit.jsonl", append(prev, append(line, '\n')...))
}

// ResolveDailyProfile resolves daily target settings in strict read-only mode.
func ResolveDailyProfile(flags map[string]string, getenv func(string) string) (Resolved, Profile, string, error) {
	return ResolveDailyProfileWithMode(flags, getenv, false)
}

// ResolveDailyProfileWithMode resolves daily target settings without fake defaults or plaintext credentials.
func ResolveDailyProfileWithMode(flags map[string]string, getenv func(string) string, allowControlled bool) (Resolved, Profile, string, error) {
	f, _, err := ReadDailyProfiles()
	if err != nil {
		return Resolved{}, Profile{}, "", err
	}
	if len(f.Profiles) == 0 {
		return Resolved{}, Profile{}, "", errors.New("未找到日常配置；请先执行 plane-cli profile set 配置实例、工作区、项目与角色（禁用默认云端与假数据）")
	}
	profileName := f.DefaultProfile
	if envP := getenv("PLANE_CLI_PROFILE"); envP != "" {
		profileName = envP
	}
	if flagP, ok := flags["profile"]; ok {
		profileName = flagP
	}
	if profileName == "" {
		return Resolved{}, Profile{}, "", errors.New("未指定默认 profile；请传 --profile 或执行 plane-cli profile use")
	}
	p, ok := f.Profiles[profileName]
	if !ok {
		return Resolved{}, Profile{}, "", errors.New("指定的 profile 不存在")
	}
	p, err = ValidateProfileWithOptions(p, allowControlled, p.ProdApproved)
	if err != nil {
		return Resolved{}, Profile{}, "", err
	}
	// Reject any mismatching target or role overrides before any network call.
	checks := []struct {
		key, env, want string
	}{
		{"base-url", "BASE_URL", p.BaseURL},
		{"workspace", "WORKSPACE", p.Workspace},
		{"project", "PROJECT", p.Project},
		{"api-version", "API_VERSION", p.APIVersion},
		{"role", "ROLE", p.Role},
	}
	for _, c := range checks {
		ambient := getenv("PLANE_CLI_" + c.env)
		actual, hasFlag := flags[c.key]
		if hasFlag && actual != c.want {
			return Resolved{}, Profile{}, "", errors.New("命令行目标或角色与当前批准配置不一致，已拒绝发送请求")
		}
		if ambient != "" && ambient != c.want {
			return Resolved{}, Profile{}, "", errors.New("环境变量目标或角色与当前批准配置不一致，已拒绝发送请求")
		}
	}
	values := map[string]string{
		"base-url":           p.BaseURL,
		"workspace":          p.Workspace,
		"project":            p.Project,
		"api-version":        "v1",
		"auth-mode":          "api-key",
		"credential-backend": "env",
	}
	for _, k := range []string{"timeout", "request-timeout", "ca-file"} {
		if v, ok := flags[k]; ok {
			values[k] = v
		}
	}
	resolved, err := Resolve(File{}, values, func(string) string { return "" })
	if err != nil {
		return Resolved{}, Profile{}, "", err
	}
	resolved.Name = profileName
	return resolved, p, profileName, nil
}
