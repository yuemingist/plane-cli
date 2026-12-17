package cli

import (
	"encoding/json"

	"github.com/foae/plane-cli/v2/internal/httpx"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

// These v1 bulk operations report per-issue failures in a successful HTTP
// response. Project only the documented result fields before output/audit.
func localBulkResult(cmd *cobra.Command, response *httpx.Response) (bool, error) {
	shape := currentOperation(cmd).Shape
	if shape != "bulk_copy" && shape != "bulk_transfer" && shape != "bulk_edit" {
		return false, nil
	}
	invalid := &output.Error{Code: "invalid_response", Message: "批量操作返回结果无效", Command: commandName(cmd), Exit: 5, APIVersion: "v1", HTTPStatus: response.Status}
	var result struct {
		Created []struct {
			Source   string `json:"source_id"`
			Target   string `json:"new_issue_id"`
			Sequence *int64 `json:"sequence_id"`
		} `json:"created"`
		Transferred *int `json:"transferred"`
		Updated     *int `json:"updated"`
		Failed      []struct {
			ID     string `json:"issue_id"`
			Reason string `json:"reason"`
		} `json:"failed"`
	}
	if json.Unmarshal(response.Data, &result) != nil || result.Failed == nil {
		return false, invalid
	}
	for i, item := range result.Failed {
		if !itemID.MatchString(item.ID) || item.Reason == "" {
			return false, invalid
		}
		switch item.Reason {
		case "not_found", "forbidden", "copy_failed", "transfer_failed", "parent_not_selected", "parent_not_transferred", "update_failed":
		default:
			result.Failed[i].Reason = "unknown"
		}
	}
	safe := fields{"failed": result.Failed}
	switch shape {
	case "bulk_copy":
		if result.Created == nil {
			return false, invalid
		}
		for _, entry := range result.Created {
			if !itemID.MatchString(entry.Source) || !itemID.MatchString(entry.Target) || entry.Sequence == nil {
				return false, invalid
			}
		}
		safe["created"] = result.Created
	case "bulk_transfer":
		if result.Transferred == nil || *result.Transferred < 0 {
			return false, invalid
		}
		safe["transferred"] = *result.Transferred
	case "bulk_edit":
		if result.Updated == nil || *result.Updated < 0 {
			return false, invalid
		}
		safe["updated"] = *result.Updated
	}
	response.Data, _ = json.Marshal(safe)
	return len(result.Failed) > 0, nil
}
