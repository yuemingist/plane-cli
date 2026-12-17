package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

func localTableColumns(name string) []string {
	var keys string
	switch name {
	case "work-item list":
		keys = "id sequence_id name priority state"
	case "work-item search":
		keys = "id sequence_id name project__identifier"
	case "work-item-comment list":
		keys = "id access created_at updated_at"
	case "work-item-link list":
		keys = "id title url"
	case "work-item-activity list":
		keys = "id verb field created_at"
	case "work-item-relation list":
		keys = "relation_type issue_id project_id"
	case "cycle list-work-items", "module list-work-items", "milestone list-work-items", "epic list":
		keys = "id sequence_id name priority"
	case "intake list":
		keys = "id status source created_at"
	case "sticky list":
		keys = "id name color updated_at"
	case "attachment list":
		keys = "id attributes.name attributes.size created_at"
	case "member project list":
		keys = "id member role"
	case "profile list":
		keys = "profile default environment mode role workspace base_url"
	case "profile doctor":
		keys = "id status code message recovery"
	case "work-item-type list":
		keys = "id name is_default is_active"
	case "workflow list":
		keys = "id name is_active"
	case "issue-property list":
		keys = "id name property_type is_active"
	case "saved-view list":
		keys = "id name access"
	case "page list":
		keys = "id name access updated_at"
	case "notification list":
		keys = "id title read_at created_at"
	case "worklog list":
		keys = "id date duration_minutes description"
	case "dashboard list":
		keys = "id name updated_at"
	case "automation list":
		keys = "id name enabled"
	case "webhook list":
		keys = "id url is_active"
	}
	cols := strings.Fields(keys)
	// The locked build's discovery contract forbids even the substring "create".
	if !localWriteCapable() {
		cols = slices.DeleteFunc(cols, func(s string) bool { return strings.Contains(s, "create") })
	}
	return cols
}
func writeLocalTable(cmd *cobra.Command, out io.Writer, rows any) error {
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return tablePage(out, raw, strings.Split(cmd.Annotations["table_columns"], ","), true)
}
func profileTable(cmd *cobra.Command, out io.Writer, f config.ProfileFile) error {
	names := make([]string, 0, len(f.Profiles))
	for k := range f.Profiles {
		names = append(names, k)
	}
	slices.Sort(names)
	rows := make([]fields, 0, len(names))
	for _, k := range names {
		p := f.Profiles[k]
		rows = append(rows, fields{"profile": k, "default": k == f.DefaultProfile, "environment": p.Environment, "mode": p.Mode, "role": p.Role, "workspace": p.Workspace, "base_url": p.BaseURL})
	}
	return writeLocalTable(cmd, out, rows)
}
func localTableData(cmd *cobra.Command, data json.RawMessage) (json.RawMessage, error) {
	switch commandName(cmd) {
	case "work-item search":
		var search struct {
			Issues json.RawMessage `json:"issues"`
		}
		err := json.Unmarshal(data, &search)
		return search.Issues, err
	case "work-item-relation list":
		var groups map[string][]fields
		if err := json.Unmarshal(data, &groups); err != nil {
			return nil, err
		}
		rows := []fields{}
		for _, kind := range strings.Fields("blocking blocked_by duplicate relates_to start_before start_after finish_before finish_after") {
			for _, row := range groups[kind] {
				row["relation_type"] = kind
				rows = append(rows, row)
			}
			delete(groups, kind)
		}
		if len(groups) > 0 {
			return nil, errors.New("unknown relation type")
		}
		return json.Marshal(rows)
	}
	return data, nil
}

func deliverTable(cmd *cobra.Command, data json.RawMessage) error {
	var err error
	if localMode() {
		data, err = localTableData(cmd, data)
	}
	var rendered bytes.Buffer
	if err != nil || tablePage(&rendered, data, strings.Split(cmd.Annotations["table_columns"], ","), true) != nil {
		return &output.Error{Code: "invalid_response", Message: "Cannot render table response", Command: commandName(cmd), Exit: 5}
	}
	if _, err = rendered.WriteTo(cmd.OutOrStdout()); err != nil {
		return &output.Error{Code: "output_error", Message: "Cannot deliver table result", Command: commandName(cmd), Exit: 1}
	}
	return nil
}
