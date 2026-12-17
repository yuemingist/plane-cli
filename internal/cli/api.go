package cli

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/foae/plane-cli/v2/internal/auth"
	"github.com/foae/plane-cli/v2/internal/httpx"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

type requestOptions struct {
	Method      string
	Segments    []string
	Query       url.Values
	Body        json.RawMessage
	Destructive bool
}

// Keep the upstream adapter independent of the local descriptor projection.
func apiRequest(cmd *cobra.Command, method string, segments []string, query url.Values, body json.RawMessage, destructive bool) error {
	return sendAPIRequest(cmd, requestOptions{Method: method, Segments: segments, Query: query, Body: body, Destructive: destructive})
}

// No credential or network work occurs before confirmation/dry-run.
func sendAPIRequest(cmd *cobra.Command, req requestOptions) error {
	method, segments, query, body, destructive := req.Method, req.Segments, req.Query, req.Body, req.Destructive
	r, profile, isDaily, e := effectiveSettingsWithProfile(cmd)
	if e != nil {
		return e
	}
	dry, _ := cmd.Flags().GetBool("dry-run")
	yes, _ := cmd.Flags().GetBool("yes")
	mutation := cmd.Annotations["side_effect"] != "none" && cmd.Annotations["side_effect"] != "read"
	target, e := httpx.RequestURL(r.BaseURL, segments, query)
	if e != nil {
		return &output.Error{Code: "usage_error", Message: "Invalid API request path", Command: commandName(cmd), Exit: 2}
	}
	if localMode() {
		if mutation {
			if err := checkControlledWriteProfile(cmd, profile, isDaily); err != nil {
				return err
			}
		}
		if err := checkLocalRequest(cmd, r, method, target, body); err != nil {
			return err
		}
	}
	expectedUpdatedAt, _ := cmd.Flags().GetString("if-unmodified-since")
	if dry {
		if mutation && localMode() {
			recordControlledAudit(cmd, r, profile, method, target, len(body), true, expectedUpdatedAt, "dry_run", 0, 0, "")
			preview := controlledDryRunPayload(commandName(cmd), method, target, r.APIVersion, body, expectedUpdatedAt)
			preview["policy"] = currentOperation(cmd).Policy
			return output.Success(cmd.OutOrStdout(), commandName(cmd), preview)
		}
		return output.Success(cmd.OutOrStdout(), commandName(cmd), map[string]any{"method": method, "url": target, "body_present": len(body) != 0, "api_version": r.APIVersion, "requires_confirmation": destructive, "dry_run": true})
	}
	if (destructive || (mutation && localMode())) && !yes {
		return &output.Error{Code: "confirmation_required", Message: "This operation requires --yes", Command: commandName(cmd), Exit: 2}
	}
	if mutation && localMode() {
		if err := checkHighImpactApproval(cmd, r, profile, method, target, len(body)); err != nil {
			return err
		}
	}
	_, request := r.Deadlines()
	ctx := cmd.Context()
	if err := ctx.Err(); err != nil {
		return err
	}
	var credential auth.Credential
	var status auth.Status
	if localMode() {
		credential, status, e = auth.Resolve(r, os.Getenv)
	} else {
		credential, status, e = auth.ResolveStored(ctx, r, os.Getenv, true)
	}
	if e != nil {
		return authError(cmd, e)
	}
	if status.Status == "missing" && localMode() {
		return &output.Error{Code: "authentication_required", Message: "Launcher must supply PLANE_CLI_API_KEY", Command: commandName(cmd), Exit: 3}
	}
	if status.Status == "missing" {
		return &output.Error{Code: "authentication_required", Message: "Run auth login or set the matching PLANE_CLI_API_KEY or PLANE_CLI_ACCESS_TOKEN", Command: commandName(cmd), Exit: 3}
	}
	client, e := httpx.New(r.BaseURL, request, r.CAFile)
	if e != nil {
		return &output.Error{Code: "configuration_error", Message: "Could not initialize API transport or CA certificates", Command: commandName(cmd), Exit: 1}
	}
	client.EmptySuccessStatus, _ = strconv.Atoi(cmd.Annotations["empty_success_status"])
	if localMode() && r.APIVersion == "v1" {
		client.LocalV1Operation = commandName(cmd)
	}
	if cmd.Flags().Lookup("if-match") != nil && cmd.Flags().Changed("if-match") {
		client.IfMatch, _ = cmd.Flags().GetString("if-match")
	}
	if mutation && localMode() {
		if err := preflightControlledConcurrency(cmd, r, profile, client, credential.Header, credential.Token, method, target); err != nil {
			return err
		}
	}
	var response httpx.Response
	if mutation {
		response, e = client.DoMutation(ctx, method, segments, query, body, credential.Header, credential.Token)
	} else {
		client.RetryOn429, _ = cmd.Flags().GetBool("retry-on-429")
		response, e = client.DoRead(ctx, method, segments, query, body, credential.Header, credential.Token)
	}
	if e != nil {
		mapped := apiTransportError(cmd, r.APIVersion, e)
		if localMode() {
			transportRecovery(mapped, profile)
		}
		if mutation && localMode() {
			var oe *output.Error
			if errors.As(mapped, &oe) {
				outcome := "error"
				if oe.OutcomeUnknown {
					outcome = "outcome_unknown"
				}
				recordControlledAudit(cmd, r, profile, method, target, len(body), false, expectedUpdatedAt, outcome, oe.HTTPStatus, oe.Exit, oe.Code)
			}
		}
		return mapped
	}
	partial := false
	if localMode() {
		err := checkLocalResponse(cmd, response, query, r.Project)
		if err == nil && mutation {
			partial, err = localBulkResult(cmd, &response)
		}
		if err != nil {
			if mutation {
				var invalid *output.Error
				if errors.As(err, &invalid) {
					invalid.OutcomeUnknown = true
				}
				recordControlledAudit(cmd, r, profile, method, target, len(body), false, expectedUpdatedAt, "invalid_response", response.Status, 5, "invalid_response")
			}
			return err
		}
		if mutation {
			outcome, exit, code := "completed", 0, ""
			if partial {
				outcome, exit, code = "partial", 6, "partial_failure"
			} else if response.Status == 202 {
				outcome = "accepted"
			}
			recordControlledAudit(cmd, r, profile, method, target, len(body), false, expectedUpdatedAt, outcome, response.Status, exit, code)
		}
	}
	all, _ := cmd.Flags().GetBool("all")
	if all {
		return aggregatePages(cmd, ctx, client, segments, query, credential.Header, credential.Token, r.APIVersion, r.Project, response)
	}
	response.Data = redactAdminResponse(cmd, response.Data)
	format, _ := cmd.Flags().GetString("output")
	if format == "table" {
		return deliverTable(cmd, response.Data)
	}
	if !localMode() {
		switch commandName(cmd) {
		case "project bulk-create", "project bulk-update",
			"work-item bulk-create", "work-item bulk-update", "work-item bulk-delete",
			"state bulk-create", "state bulk-update", "state bulk-delete",
			"label bulk-create", "label bulk-update", "label bulk-delete",
			"work-item-comment bulk-create", "work-item-comment bulk-update", "work-item-comment bulk-delete",
			"cycle bulk-create", "cycle bulk-update", "cycle bulk-delete",
			"module bulk-create", "module bulk-update", "module bulk-delete",
			"milestone bulk-create", "milestone bulk-update", "milestone bulk-delete",
			"estimate bulk-create", "estimate bulk-update", "estimate bulk-delete",
			"estimate point bulk-create", "estimate point bulk-update", "estimate point bulk-delete":
			var bulk struct {
				Failed *int `json:"failed"`
			}
			if json.Unmarshal(response.Data, &bulk) != nil || bulk.Failed == nil || *bulk.Failed < 0 {
				return &output.Error{Code: "invalid_response", Message: "API returned an invalid bulk outcome", Command: commandName(cmd), Exit: 5, APIVersion: r.APIVersion, HTTPStatus: response.Status, OutcomeUnknown: true}
			}
			partial = *bulk.Failed > 0
		}
	}
	upsert := ""
	if strings.HasSuffix(commandName(cmd), " upsert") {
		upsert = response.Upsert
	}
	if e = output.APIResult(cmd.OutOrStdout(), commandName(cmd), r.APIVersion, response.Status, response.Data, partial, upsert); e != nil {
		exit := 1
		if mutation {
			exit = 6
		}
		return &output.Error{Code: "output_error", Message: "Could not deliver API result", Command: commandName(cmd), Exit: exit, APIVersion: r.APIVersion, HTTPStatus: response.Status, RemoteChanged: mutation}
	}
	if partial {
		return &output.Error{Code: "partial_failure", Message: "Some bulk operations failed; inspect individual results", Command: commandName(cmd), Exit: 6, APIVersion: r.APIVersion, HTTPStatus: response.Status}
	}
	return nil
}

func apiTransportError(cmd *cobra.Command, version string, err error) error {
	var remote *httpx.Error
	if errors.As(err, &remote) {
		return &output.Error{Code: remote.Code, Message: remote.Message, Command: commandName(cmd), Exit: remote.Exit, APIVersion: version, HTTPStatus: remote.Status, UpstreamCode: remote.UpstreamCode, RetryAfterSeconds: remote.RetryAfterSeconds, OutcomeUnknown: remote.OutcomeUnknown}
	}
	return &output.Error{Code: "transport_error", Message: "API request failed", Command: commandName(cmd), Exit: 4, APIVersion: version}
}
