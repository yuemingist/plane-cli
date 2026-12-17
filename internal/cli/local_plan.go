package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

// LocalPlan is built once per invocation. Only Catalog is registered in Cobra;
// known paths are for diagnostics and never grant execution rights.
type LocalPlan struct {
	Catalog    spec.Catalog
	operations map[string]*localOperation
	known      map[string]bool
	takesValue map[string]bool
}
type localOperation struct {
	Policy   localPolicy
	Custom   *customSpec
	BodyMode string
	Statuses []int
	Shape    string
}
type localPolicy struct {
	HighImpact           bool     `json:"high_impact"`
	Category             string   `json:"impact_category"`
	Reversible           *bool    `json:"reversible"`
	Recovery             string   `json:"recovery_note"`
	RequiresYes          bool     `json:"requires_yes"`
	RequiresConfirmation bool     `json:"requires_confirmation"`
	RequiresAllow        bool     `json:"requires_allow_high_impact"`
	RequiresApproval     bool     `json:"requires_high_impact_approval"`
	SupportsDryRun       bool     `json:"supports_dry_run"`
	Concurrency          string   `json:"concurrency_control"`
	SupportsTable        bool     `json:"supports_table"`
	LocalEffect          string   `json:"local_effect,omitempty"`
	Defaultable          []string `json:"defaultable_flags"`
	Explicit             []string `json:"required_explicit"`
}
type operationKey struct{}

func currentOperation(cmd *cobra.Command) *localOperation {
	if cmd.Context() == nil {
		return nil
	}
	op, _ := cmd.Context().Value(operationKey{}).(*localOperation)
	return op
}
func (p *LocalPlan) attach(cmd *cobra.Command) {
	if p != nil {
		cmd.SetContext(context.WithValue(cmd.Context(), operationKey{}, p.operations[commandName(cmd)]))
	}
}
func localModeLabel() string {
	if localWriteCapable() {
		return "本机受控读写模式"
	}
	return "本机只读模式"
}
func newLocalPlan(c spec.Catalog) (*LocalPlan, error) {
	catalog, err := localBaseCatalog(c)
	if err != nil {
		return nil, err
	}
	p := &LocalPlan{
		Catalog:    catalog,
		operations: map[string]*localOperation{},
		known:      map[string]bool{},
		takesValue: map[string]bool{
			"if-unmodified-since": true,
			"if-match":            true,
			"body-file":           true,
			"profile":             true,
			"role":                true,
			"output":              true,
			"api-version":         true,
			"base-url":            true,
			"workspace":           true,
			"project":             true,
			"timeout":             true,
			"request-timeout":     true,
		},
	}
	index := func(d spec.Command) {
		p.known[strings.Join(d.Path, " ")] = true
		for _, v := range d.Versions {
			for _, f := range v.Flags {
				p.takesValue[f.Name] = f.Type != "boolean"
			}
		}
	}
	for _, d := range c.Commands {
		index(d)
		if v, ok := d.Versions["v1"]; ok {
			addShortcuts(strings.Join(d.Path, " "), &v, fields{"properties": fields{}})
			for _, f := range v.Flags {
				p.takesValue[f.Name] = f.Type != "boolean"
			}
		}
	}
	for _, sp := range s3AndS4CustomSpecs {
		p.known[strings.Join(sp.Path, " ")] = true
		custom := buildCustomDescriptor(sp)
		if body, ok := custom.Versions["v1"]; ok {
			var s fields
			if json.Unmarshal(body.Schema, &s) == nil {
				if props, ok := s["properties"].(fields); ok {
					if b, ok := props["body"].(fields); ok {
						addShortcuts(strings.Join(sp.Path, " "), &body, b)
						custom.Versions["v1"] = body
					}
				}
			}
		}
		index(custom)
	}
	// Frozen Tier-0 paths remain known even when upstream drops a descriptor.
	for _, name := range []string{"project delete", "project archive", "project unarchive", "work-item delete", "work-item-comment delete", "state delete", "label delete", "estimate delete", "estimate point delete", "cycle delete", "module delete"} {
		p.known[name] = true
	}
	for i := range p.Catalog.Commands {
		d := &p.Catalog.Commands[i]
		name := strings.Join(d.Path, " ")
		if p.operations[name] != nil {
			return nil, errors.New("duplicate local operation")
		}
		v := d.Versions["v1"]
		if v.Method == "DELETE" || d.SideEffect == "delete" {
			d.SideEffect = "destructive"
		}
		op := &localOperation{BodyMode: "none", Shape: v.ResponseKind}
		if sp, ok := findCustomSpec(name); ok {
			op.Custom = &sp
			op.Statuses, op.Shape = sp.ExpectedOK, sp.ResponseFmt
			switch sp.Handler {
			case "work-item-bulk-copy":
				op.Shape = "bulk_copy"
			case "work-item-bulk-transfer":
				op.Shape = "bulk_transfer"
			case "work-item-bulk-edit":
				op.Shape = "bulk_edit"
			}
		} else if !d.Local {
			op.Statuses = localStatuses(name, v)
		}
		if err := projectInputs(name, d, &v, op); err != nil {
			return nil, err
		}
		d.Versions["v1"] = v
		p.operations[name] = op
		index(*d)
	}
	return p, nil
}

func (p *LocalPlan) diagnose(args []string) *output.Error {
	badVersion := func() *output.Error {
		return &output.Error{Code: "unsupported_version", Message: localModeLabel() + "仅支持 API v1", Command: "plane-cli", Exit: 7}
	}
	if v := os.Getenv("PLANE_CLI_API_VERSION"); v != "" && v != "v1" {
		return badVersion()
	}
	var path []string
	literal := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !literal && a == "--" {
			literal = true
			continue
		}
		if !literal && strings.HasPrefix(a, "-") {
			key, val, eq := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			if p.takesValue[key] && !eq {
				if i+1 == len(args) || strings.HasPrefix(args[i+1], "--") {
					return usageError(nil, "参数缺少值，请核对 --help")
				}
				i++
				val = args[i]
			}
			if key == "api-version" && val != "v1" {
				return badVersion()
			}
			continue
		}
		if len(path) == 0 && (a == "help" || a == "schema") {
			continue
		}
		path = append(path, a)
	}
	name := strings.Join(path, " ")
	if !p.known[name] || p.operations[name] != nil {
		return nil
	}
	e := &output.Error{Code: "operation_unavailable", Message: localModeLabel() + "未开放该操作", Command: "plane-cli", Exit: 7}
	if localWriteAllowed(name) && !localWriteCapable() {
		e.Recovery = readOnlyRecovery
	} else {
		e.Recovery = "该操作在本地构建中禁用，禁止绕过；请联系管理员在 Web 端核实处理。"
	}
	return e
}

func localStatuses(name string, v spec.Variant) []int {
	switch name {
	case "state create", "attachment create-upload", "user-asset create-upload", "workspace-asset create-upload", "cycle add-work-items", "module add-work-items":
		return []int{200, 201}
	case "attachment confirm-upload", "user-asset confirm-upload", "workspace-asset confirm-upload":
		return []int{200, 204}
	case "cycle archive", "cycle unarchive", "module archive", "module unarchive", "work-item-relation remove":
		return []int{204}
	}
	if v.Method == "DELETE" {
		return []int{204}
	}
	if strings.HasSuffix(name, " create") {
		return []int{201}
	}
	return []int{200}
}
func localConcurrency(name string) string {
	switch name {
	case "dashboard delete", "dashboard add-widget":
		return "if-match"
	case "work-item update", "work-item-comment update", "work-item-link update", "work-item-link delete", "project update", "state update", "label update", "cycle update", "module update", "milestone update", "milestone delete", "sticky update", "sticky delete", "work-item-type update", "work-item-type delete", "epic update", "epic delete", "issue-property update", "issue-property delete", "saved-view update", "saved-view delete":
		return "if-unmodified-since"
	}
	return "none"
}
func projectInputs(name string, d *spec.Command, v *spec.Variant, op *localOperation) error {
	var s fields
	if err := json.Unmarshal(v.Schema, &s); err != nil {
		return err
	}
	props := s["properties"].(fields)
	options := props["flags"].(fields)["properties"].(fields)
	add := func(key, typ, desc string, rule fields) {
		if options[key] == nil {
			v.Flags = append(v.Flags, spec.Flag{Name: key, Type: typ, Binding: "/flags/" + key, Description: desc})
		}
		options[key] = rule
	}
	mutation := !d.Local && d.SideEffect != "none" && d.SideEffect != "read"
	high, isHigh := highImpactSpec(name)
	confirm := mutation || name == "profile remove" || name == "skill install"
	policy := localPolicy{HighImpact: isHigh, Category: high.Category, Recovery: high.RecoveryNote, RequiresYes: confirm, RequiresConfirmation: confirm, RequiresApproval: isHigh, RequiresAllow: isHigh, Concurrency: localConcurrency(name), Defaultable: []string{}, Explicit: []string{}}
	switch name {
	case "skill show":
		policy.LocalEffect = "none"
	case "skill export", "skill install":
		policy.LocalEffect = "local_file_write"
	}
	if isHigh {
		policy.Reversible = &high.Reversible
		add("allow-high-impact", "boolean", "高影响操作须获人工批准并同时传 --yes", boolean())
	}
	switch policy.Concurrency {
	case "if-match":
		add("if-match", "string", "仪表盘版本号（保留双引号）", fields{"type": "string", "pattern": `^"[0-9]+"$`})
	case "if-unmodified-since":
		add("if-unmodified-since", "string", "写前 GET 比对 updated_at（不是原子锁）", nonempty(0))
	}
	if name == "commands" {
		effects := []string{"none", "read"}
		if localWriteCapable() {
			effects = append(effects, "write", "destructive", "create", "update")
		}
		add("side-effect", "string", "按操作类别筛选："+strings.Join(effects, "|"), choices(effects...))
		add("search", "string", "按命令路径或摘要筛选", nonempty(0))
		if localWriteCapable() {
			add("high-impact", "boolean", "仅列高影响操作", boolean())
		}
	}
	if name == "work-item list" {
		q := props["query"].(fields)["properties"].(fields)
		for _, b := range workItemQueries() {
			q[b.WireKey] = b.Schema
			v.Flags = append(v.Flags, b.flag())
		}
	}
	if name == "work-item create" || name == "work-item update" {
		props["body"] = issueBody(name, false)
	}
	if body, ok := props["body"].(fields); ok {
		op.BodyMode = "optional"
		for _, k := range s["required"].([]any) {
			if k == "body" {
				op.BodyMode = "required"
			}
		}
		addShortcuts(name, v, body)
	}
	if op.Custom != nil && op.Custom.RequireBody && op.BodyMode != "required" {
		return errors.New("missing local body schema")
	}
	if cols := localTableColumns(name); len(cols) > 0 {
		v.TableColumns = cols
	}
	policy.SupportsTable = len(v.TableColumns) > 0
	if policy.SupportsTable {
		add("output", "string", "输出格式（json 或 table）", choices("json", "table"))
	} else if options["output"] != nil {
		options["output"] = choices("json")
	}
	policy.SupportsDryRun = options["dry-run"] != nil
	for i := range v.Flags {
		f := &v.Flags[i]
		f.Description = strings.ReplaceAll(f.Description, "`", "")
		switch f.Name {
		case "workspace", "project", "base-url", "role":
			if !d.Local || name == "profile doctor" {
				f.DefaultFrom = "profile." + strings.ReplaceAll(f.Name, "-", "_")
				f.ProfileDefaultable = true
				f.Description += "（可由 profile 补齐）"
			}
		case "scope":
			f.Default = "project"
			f.Description = "范围（仅支持 project）"
		case "api-version":
			f.Default = "v1"
			f.DefaultFrom = "fixed:v1"
		case "output":
			f.Default = "json"
			f.Description = "输出格式（仅支持 json）"
			if policy.SupportsTable {
				f.Description = "输出格式（json 或 table）"
			}
		case "mode":
			f.Default = "read-only"
		case "environment":
			f.Default = "dev"
		}
		if f.ProfileDefaultable || f.Default != "" {
			policy.Defaultable = append(policy.Defaultable, f.Name)
		} else if f.Required {
			policy.Explicit = append(policy.Explicit, f.Name)
		}
		for _, other := range v.Flags {
			if f.Name == other.Name {
				continue
			}
			body := strings.HasPrefix(f.Binding, "/body/")
			otherBody := strings.HasPrefix(other.Binding, "/body/")
			if (body && (other.Name == "body-file" || other.Binding == f.Binding)) || (f.Name == "body-file" && otherBody) {
				f.ExclusiveWith = append(f.ExclusiveWith, other.Name)
			}
		}
	}
	op.Policy = policy
	var err error
	v.Schema, err = json.Marshal(s)
	return err
}
func localHelp(d spec.Command, op *localOperation) string {
	text := d.Summary + "\n\n【" + localModeLabel() + "】API v1 only；禁止云端或未授权目标。"
	if !d.Local {
		text += "\n凭据仅来自 PLANE_CLI_API_KEY；工作区与项目可由 profile 补齐。"
	}
	if op.Policy.RequiresYes && !d.Local {
		text += "\n先用 --dry-run 预览，核实目标后用 --yes 确认；操作记录本地审计。"
	}
	if op.Policy.HighImpact {
		text += "\n高影响操作须经人工审批：" + op.Policy.Recovery
	}
	if slices.ContainsFunc(d.Versions["v1"].Flags, func(f spec.Flag) bool { return f.Name == "all" }) {
		text += "\n分页默认单页；--all 须配合 --max-pages 1..10。"
	}
	return text
}
