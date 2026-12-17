package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

type handler func(*cobra.Command, []string, map[string]any) error

func HandlerIDs() []string {
	ids := []string{"commands", "schema", "version", "update-check", "connection-add", "connection-update", "connection-list", "connection-show", "connection-use", "connection-delete", "auth-status", "auth-login", "auth-complete", "auth-logout", "auth-migrate", "user-me"}
	for id := range projectHandlers() {
		ids = append(ids, id)
	}
	for id := range epicHandlers() {
		ids = append(ids, id)
	}
	for id := range workItemHandlers() {
		ids = append(ids, id)
	}
	for id := range stateLabelHandlers() {
		ids = append(ids, id)
	}
	for id := range triageHandlers() {
		ids = append(ids, id)
	}
	for id := range collaborationHandlers() {
		ids = append(ids, id)
	}
	for id := range schedulingHandlers() {
		ids = append(ids, id)
	}
	for id := range typeGovernanceHandlers() {
		ids = append(ids, id)
	}
	for id := range workspaceTypesHandlers() {
		ids = append(ids, id)
	}
	for id := range projectTypesHandlers() {
		ids = append(ids, id)
	}
	for _, group := range []map[string]handler{contentPagesHandlers(), contentCollectionHandlers(), contentAssetsHandlers(), assetTransferHandlers(), portfolioHandlers(), portfolioCustomerHandlers(), portfolioTemplateHandlers(), portfolioReleaseHandlers(), adminIntegrationHandlers(), adminMembershipHandlers(), adminPermissionsHandlers(), workflowHandlers(), automationHandlers(), workflowGovernanceHandlers()} {
		for id := range group {
			ids = append(ids, id)
		}
	}
	return ids
}

func commandName(cmd *cobra.Command) string {
	if cmd == nil || cmd.Parent() == nil {
		return "plane-cli"
	}
	return strings.TrimPrefix(cmd.CommandPath(), "plane-cli ")
}

func usageError(cmd *cobra.Command, message string) *output.Error {
	return &output.Error{Code: "usage_error", Message: message, Command: commandName(cmd), Exit: 2}
}

func unknownCommand(cmd *cobra.Command, name string) *output.Error {
	message := "Unknown command; run `" + cmd.CommandPath() + " --help` to list valid commands"
	if name != "" && !strings.HasPrefix(name, "-") {
		if suggestions := cmd.SuggestionsFor(name); len(suggestions) != 0 {
			message += "; did you mean: " + strings.Join(suggestions, ", ")
		}
	}
	return usageError(cmd, message)
}

func flagUsage(cmd *cobra.Command, required []string) *output.Error {
	message := "Invalid flag usage; run `" + cmd.CommandPath() + " --help` to list valid flags"
	if len(required) != 0 {
		message += "; required flags include " + strings.Join(required, ", ")
	}
	return usageError(cmd, message)
}

func requiredFlagHints(d spec.Command, versions []string) []string {
	var required []string
	for _, f := range d.Versions[versions[0]].Flags {
		// These inputs can come from settings instead of explicit flags.
		if !f.Required || f.Default != "" || (!d.Local && (f.Name == "workspace" || f.Name == "project" || f.Name == "api-version")) {
			continue
		}
		alwaysRequired := true
		for _, version := range versions[1:] {
			if !slices.ContainsFunc(d.Versions[version].Flags, func(other spec.Flag) bool {
				return other.Name == f.Name && other.Required
			}) {
				alwaysRequired = false
				break
			}
		}
		if alwaysRequired {
			required = append(required, "--"+f.Name)
		}
	}
	return required
}

func newRoot(catalog spec.Catalog, plan *LocalPlan, build Build, out io.Writer, extra map[string]handler) (*cobra.Command, error) {
	root := &cobra.Command{Use: "plane-cli", Short: "Plane CLI — offline command discovery", SilenceErrors: true, SilenceUsage: true}
	if plan != nil {
		catalog = plan.Catalog
		root.Short = "HaveShu Plane CLI（本机只读 v1 模式）— local read-only API v1"
		root.PersistentFlags().String("profile", "", "指定日常配置 profile 名称（也可设 PLANE_CLI_PROFILE）")
		root.PersistentFlags().String("role", "", "核对执行角色（owner/pm/product/tech/fe/be/qa/ops，也可设 PLANE_CLI_ROLE）")
		if localWriteCapable() {
			root.Short = "HaveShu Plane CLI（本机受控读写 v1 模式）— local controlled API v1"
		}
	}
	root.CompletionOptions.DisableDefaultCmd = true
	// Parser errors can contain private names and values. Use only command metadata.
	root.SetFlagErrorFunc(func(cmd *cobra.Command, _ error) error {
		return flagUsage(cmd, nil)
	})
	// Cobra's default help Run prints untrusted topics and may exit on write errors.
	root.SetHelpCommand(&cobra.Command{Use: "help [command]", Short: "Help about any command", RunE: func(cmd *cobra.Command, args []string) error {
		target := root
		for _, token := range args {
			var next *cobra.Command
			for _, child := range target.Commands() {
				if child.Name() == token {
					next = child
					break
				}
			}
			if next == nil {
				return errors.New("unknown help topic")
			}
			target = next
		}
		return target.Help()
	}})
	var version bool
	root.Flags().BoolVar(&version, "version", false, "Show structured build metadata")
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if err := cmd.Context().Err(); err != nil {
			return err
		}
		if len(args) != 0 {
			return errors.New("unexpected arguments")
		}
		if version {
			return output.Success(out, "version", build)
		}
		return cmd.Help()
	}
	handlers := map[string]handler{
		"version": func(cmd *cobra.Command, _ []string, _ map[string]any) error {
			return output.Success(out, commandName(cmd), build)
		},
		"commands":       commandsHandler(catalog, plan, out),
		"schema":         schemaHandler(catalog, plan, out),
		"profile-doctor": doctorHandler(build, out),
		"update-check":   updateCheckHandler(build, out, nil),
		"user-me": func(cmd *cobra.Command, _ []string, _ map[string]any) error {
			version, err := effectiveAPIVersion(cmd)
			if err != nil {
				return err
			}
			return apiRequest(cmd, "GET", []string{"api", version, "users", "me"}, nil, nil, false)
		},
	}
	for id, h := range connectionHandlers(out) {
		handlers[id] = h
	}
	for id, h := range profileHandlers(out) {
		handlers[id] = h
	}
	for id, h := range authHandlers(out) {
		handlers[id] = h
	}
	for id, h := range projectHandlers() {
		handlers[id] = h
	}
	for id, h := range epicHandlers() {
		handlers[id] = h
	}
	for id, h := range workItemHandlers() {
		handlers[id] = h
	}
	for id, h := range stateLabelHandlers() {
		handlers[id] = h
	}
	for id, h := range triageHandlers() {
		handlers[id] = h
	}
	for id, h := range collaborationHandlers() {
		handlers[id] = h
	}
	for id, h := range schedulingHandlers() {
		handlers[id] = h
	}
	for id, h := range typeGovernanceHandlers() {
		handlers[id] = h
	}
	for id, h := range workspaceTypesHandlers() {
		handlers[id] = h
	}
	for id, h := range projectTypesHandlers() {
		handlers[id] = h
	}
	for _, group := range []map[string]handler{contentPagesHandlers(), contentCollectionHandlers(), contentAssetsHandlers(), assetTransferHandlers(), portfolioHandlers(), portfolioCustomerHandlers(), portfolioTemplateHandlers(), portfolioReleaseHandlers(), adminIntegrationHandlers(), adminMembershipHandlers(), adminPermissionsHandlers(), workflowHandlers(), automationHandlers(), workflowGovernanceHandlers()} {
		for id, h := range group {
			handlers[id] = h
		}
	}
	for id, h := range extra {
		handlers[id] = h
	}
	if localMode() {
		for id, h := range localCustomHandlers() {
			handlers[id] = h
		}
		for id, h := range skillHandlers(build, out) {
			handlers[id] = h
		}
	}
	for _, descriptor := range catalog.Commands {
		d := descriptor
		h, ok := handlers[d.Handler]
		if !ok {
			return nil, errors.New("missing command handler")
		}
		parent := root
		for _, token := range d.Path[:len(d.Path)-1] {
			var group *cobra.Command
			for _, child := range parent.Commands() {
				if child.Name() == token {
					group = child
					break
				}
			}
			if group == nil {
				group = &cobra.Command{Use: token, Short: token + " commands", SuggestionsMinimumDistance: 2, RunE: func(cmd *cobra.Command, args []string) error {
					if len(args) != 0 {
						return unknownCommand(cmd, args[0])
					}
					return cmd.Help()
				}}
				parent.AddCommand(group)
			}
			parent = group
		}
		versions := make([]string, 0, len(d.Versions))
		for v := range d.Versions {
			versions = append(versions, v)
		}
		slices.Sort(versions)
		leaf := &cobra.Command{Use: d.Path[len(d.Path)-1], Short: d.Summary,
			Long: d.Summary + "\n\nAvailability: " + strings.Join(versions, ", ") + "\nSide effects: " + d.SideEffect + "\nInput shape: plane-cli schema " + strings.Join(d.Path, " ") + "\nNext: plane-cli commands\nAPI version: flag > environment > connection > v2; use --api-version v1 for legacy APIs.", Example: strings.Join(d.Examples, "\n")}
		if localMode() {
			leaf.Long = localHelp(d, plan.operations[strings.Join(d.Path, " ")])
		}
		flags := make(map[string]spec.Flag)
		for _, version := range versions {
			for _, f := range d.Versions[version].Flags {
				if _, exists := flags[f.Name]; exists {
					continue
				}
				flags[f.Name] = f
				usage := f.Description
				for _, v := range versions {
					for _, vf := range d.Versions[v].Flags {
						if vf.Name == f.Name && vf.Required && vf.DefaultFrom == "" && vf.Default == "" {
							usage += " (required in " + v + ")"
						}
					}
				}
				if root.PersistentFlags().Lookup(f.Name) == nil {
					switch f.Type {
					case "string":
						leaf.Flags().String(f.Name, f.Default, usage)
					case "boolean":
						leaf.Flags().Bool(f.Name, false, usage)
					case "integer":
						leaf.Flags().String(f.Name, "", usage+"; `integer` value")
					default:
						return nil, errors.New("unsupported flag descriptor")
					}
				}
			}
		}
		leaf.SetFlagErrorFunc(func(cmd *cobra.Command, _ error) error {
			return flagUsage(cmd, requiredFlagHints(d, versions))
		})
		leaf.RunE = func(cmd *cobra.Command, args []string) error {
			if err := cmd.Context().Err(); err != nil {
				return err
			}
			plan.attach(cmd)
			version := "v2"
			if localMode() {
				if err := checkExclusive(cmd, d.Versions["v1"].Flags); err != nil {
					return err
				}
				version = "v1"
			}
			if !d.Local {
				resolved, err := effectiveAPIVersion(cmd)
				if err != nil {
					return err
				}
				version = resolved
			}
			discovery := d.Handler == "schema" || d.Handler == "commands"
			if discovery {
				if cmd.Flags().Changed("api-version") {
					value, _ := cmd.Flags().GetString("api-version")
					if value != "v1" && value != "v2" {
						return errors.New("API version must be v1 or v2")
					}
				}
				resolved, err := effectiveAPIVersion(cmd)
				if err != nil {
					return err
				}
				version = resolved
			}
			variant, available := d.Versions[version]
			if !available {
				return unavailable(commandName(cmd))
			}
			cmd.Annotations = map[string]string{
				"api-version":          version,
				"pagination":           variant.Pagination,
				"table_columns":        strings.Join(variant.TableColumns, ","),
				"side_effect":          d.SideEffect,
				"empty_success_status": strconv.Itoa(variant.EmptySuccessStatus),
			}
			if variant.Route == "{upload_url}" {
				cmd.Annotations["transport"] = "storage"
			}
			if !d.Local {
				settings, err := effectiveSettings(cmd)
				if err != nil {
					return err
				}
				total, _ := settings.Deadlines()
				ctx, cancel := context.WithTimeout(cmd.Context(), total)
				defer cancel()
				cmd.SetContext(ctx)
			}
			if args == nil {
				args = []string{}
			}
			input := map[string]any{"arguments": args, "flags": map[string]any{}}
			defaults := map[string]string{}
			if !d.Local && (cmd.Flags().Lookup("workspace") != nil || cmd.Flags().Lookup("project") != nil) {
				settings, err := effectiveSettings(cmd)
				if err != nil {
					return err
				}
				defaults["workspace"], defaults["project"] = settings.Workspace, settings.Project
			}
			allowed := make(map[string]spec.Flag)
			for _, f := range variant.Flags {
				allowed[f.Name] = f
				if f.Name == "scope" && f.Default != "" {
					defaults[f.Name] = f.Default
				}
				if f.Required && !cmd.Flags().Changed(f.Name) && defaults[f.Name] == "" && (d.Local || f.Name != "api-version") {
					return usageError(cmd, "Missing required flag --"+f.Name)
				}
			}
			for name, f := range flags {
				if (!d.Local || discovery) && name == "api-version" {
					if err := bind(input, f.Binding, version); err != nil {
						return err
					}
					continue
				}
				if !cmd.Flags().Changed(name) && defaults[name] != "" {
					if _, ok := allowed[name]; ok {
						if err := bind(input, f.Binding, defaults[name]); err != nil {
							return err
						}
					}
					continue
				}
				if !cmd.Flags().Changed(name) {
					continue
				}
				if _, ok := allowed[name]; !ok {
					return errors.New("flag unavailable in selected version")
				}
				var value any
				switch f.Type {
				case "string":
					value, _ = cmd.Flags().GetString(name)
				case "boolean":
					value, _ = cmd.Flags().GetBool(name)
				case "integer":
					s, _ := cmd.Flags().GetString(name)
					if !integerLiteral(s) {
						return errors.New("invalid integer flag")
					}
					value = json.Number(s)
				}
				if err := bind(input, f.Binding, encodeLocalFlag(f, value)); err != nil {
					return err
				}
			}
			if !d.Local {
				if err := prepareResourceBody(cmd, input, variant.Flags); err != nil {
					return err
				}
			}
			if plan != nil {
				if err := localProfileModeGuard(cmd); err != nil {
					return err
				}
				if err := normalizeLocalBody(cmd, input); err != nil {
					return err
				}
			}
			encoded, err := json.Marshal(input)
			if err != nil {
				return err
			}
			if err := spec.ValidateWithResources(variant.Schema, encoded, catalog.Resources); err != nil {
				return err
			}
			return h(cmd, args, input)
		}
		parent.AddCommand(leaf)
	}
	return root, nil
}

func unavailable(command string) error {
	return &output.Error{Code: "operation_unavailable", Message: "Command is unavailable in this API version; use commands with an explicit --api-version to inspect availability", Command: command, Exit: 7}
}

func bind(input map[string]any, pointer string, value any) error {
	parts := strings.Split(pointer, "/")
	if len(parts) < 2 || parts[0] != "" {
		return errors.New("invalid flag binding")
	}
	m := input
	for i, part := range parts[1:] {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		if i == len(parts)-2 {
			m[part] = value
			return nil
		}
		next, exists := m[part]
		if !exists {
			next = map[string]any{}
			m[part] = next
		}
		var ok bool
		m, ok = next.(map[string]any)
		if !ok {
			return errors.New("conflicting flag binding")
		}
	}
	return nil
}

func integerLiteral(s string) bool {
	s = strings.TrimPrefix(s, "-")
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
