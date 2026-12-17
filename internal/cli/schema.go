package cli

import (
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

func commandsHandler(catalog spec.Catalog, plan *LocalPlan, out io.Writer) handler {
	return func(cmd *cobra.Command, args []string, _ map[string]any) error {
		version := cmd.Annotations["api-version"]
		type summary struct {
			Path       []string     `json:"path"`
			Summary    string       `json:"summary"`
			Available  bool         `json:"available"`
			Versions   []string     `json:"versions"`
			SideEffect string       `json:"side_effect"`
			Policy     *localPolicy `json:"policy,omitempty"`
		}
		result := make([]summary, 0)
		effect, _ := cmd.Flags().GetString("side-effect")
		search, _ := cmd.Flags().GetString("search")
		high, _ := cmd.Flags().GetBool("high-impact")
		knownGroup := false
		for _, d := range catalog.Commands {
			if len(args) != 0 && args[0] != d.Path[0] {
				continue
			}
			knownGroup = true
			var policy *localPolicy
			if plan != nil {
				name := strings.Join(d.Path, " ")
				policy = &plan.operations[name].Policy
				if (high && !policy.HighImpact) || !strings.Contains(strings.ToLower(name+" "+d.Summary), strings.ToLower(search)) {
					continue
				}
				if effect != "" && effect != d.SideEffect && !(effect == "write" && (d.SideEffect == "create" || d.SideEffect == "update")) {
					continue
				}
			}
			versions := make([]string, 0, len(d.Versions))
			for v := range d.Versions {
				versions = append(versions, v)
			}
			slices.Sort(versions)
			_, available := d.Versions[version]
			result = append(result, summary{d.Path, d.Summary, available, versions, d.SideEffect, policy})
		}
		if len(args) != 0 && !knownGroup {
			return errors.New("unknown command group")
		}
		return output.Success(out, commandName(cmd), result)
	}
}

func schemaHandler(catalog spec.Catalog, plan *LocalPlan, out io.Writer) handler {
	return func(cmd *cobra.Command, args []string, _ map[string]any) error {
		d, ok := catalog.Find(args)
		if !ok {
			return errors.New("unknown command path")
		}
		version := cmd.Annotations["api-version"]
		v, ok := d.Versions[version]
		if !ok {
			return unavailable("schema")
		}
		if plan != nil {
			name := strings.Join(d.Path, " ")
			op := plan.operations[name]
			descriptor := struct {
				spec.Variant
				BodyMode string `json:"body_mode"`
				Statuses []int  `json:"accepted_statuses,omitempty"`
				Shape    string `json:"response_shape,omitempty"`
			}{v, op.BodyMode, op.Statuses, op.Shape}
			return output.Success(out, commandName(cmd), fields{"command": name, "local": d.Local, "side_effect": d.SideEffect, "descriptor": descriptor, "policy": op.Policy, "guardrails": op.Policy})
		}
		return output.Success(out, commandName(cmd), struct {
			Command    string       `json:"command"`
			Local      bool         `json:"local"`
			SideEffect string       `json:"side_effect"`
			Descriptor spec.Variant `json:"descriptor"`
		}{strings.Join(d.Path, " "), d.Local, d.SideEffect, v})
	}
}
