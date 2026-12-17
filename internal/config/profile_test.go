package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testProjectID = "11111111-1111-4111-8111-111111111111"

func TestValidateProfileConstraints(t *testing.T) {
	valid, err := ValidateProfile(Profile{
		BaseURL:   "http://127.0.0.1:8000",
		Workspace: "haveshu",
		Project:   testProjectID,
		Role:      "pm",
	})
	if err != nil {
		t.Fatalf("expected valid profile, got %v", err)
	}
	if valid.Environment != "dev" || valid.APIVersion != "v1" || valid.Mode != "read-only" {
		t.Fatalf("unexpected defaults: %+v", valid)
	}

	for _, bad := range []Profile{
		{BaseURL: "https://app.plane.so", Workspace: "haveshu", Project: testProjectID, Role: "pm"},
		{BaseURL: "https://api.plane.so", Workspace: "haveshu", Project: testProjectID, Role: "pm"},
		{BaseURL: "https://plane.so", Workspace: "haveshu", Project: testProjectID, Role: "pm"},
		{Environment: "cloud", BaseURL: "http://127.0.0.1:8000", Workspace: "haveshu", Project: testProjectID, Role: "pm"},
		{Environment: "prod", BaseURL: "http://127.0.0.1:8000", Workspace: "haveshu", Project: testProjectID, Role: "pm"},
		{Mode: "read-write", BaseURL: "http://127.0.0.1:8000", Workspace: "haveshu", Project: testProjectID, Role: "pm"},
		{BaseURL: "http://127.0.0.1:8000", Workspace: "haveshu", Project: testProjectID, Role: "unknown"},
		{BaseURL: "http://127.0.0.1:8000", Workspace: "haveshu", Project: "bad-uuid", Role: "pm"},
	} {
		if _, err := ValidateProfile(bad); err == nil {
			t.Fatalf("expected rejection for %+v", bad)
		}
	}

	_, err = ValidateProfile(Profile{
		BaseURL:    "http://127.0.0.1:8000",
		APIVersion: "v2",
		Workspace:  "haveshu",
		Project:    testProjectID,
		Role:       "pm",
	})
	if !errors.Is(err, ErrUnsupportedProfileVersion) {
		t.Fatalf("expected ErrUnsupportedProfileVersion, got %v", err)
	}
}

func TestDailyProfileStoreNoSecretsAndConflicts(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "haveshu-cfg")
	profilePath := filepath.Join(dir, "profiles.json")
	t.Setenv("PLANE_CLI_PROFILE_FILE", profilePath)

	// Missing file fails closed without fake data.
	if _, _, _, err := ResolveDailyProfile(nil, os.Getenv); err == nil {
		t.Fatal("expected error when profile store does not exist")
	}

	p, err := ValidateProfile(Profile{
		BaseURL:   "http://localhost:8000",
		Workspace: "haveshu",
		Project:   testProjectID,
		Role:      "qa",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateDailyProfiles(context.Background(), func(f *ProfileFile) error {
		f.DefaultProfile = "dev-qa"
		f.Profiles["dev-qa"] = p
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
	raw, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "api_key") || strings.Contains(string(raw), "token") {
		t.Fatalf("unexpected credential field in %s", raw)
	}

	// Matching flag/env passes.
	res, gotProf, gotName, err := ResolveDailyProfile(map[string]string{"role": "qa"}, os.Getenv)
	if err != nil || gotName != "dev-qa" || gotProf.Role != "qa" || res.BaseURL != "http://localhost:8000" {
		t.Fatalf("unexpected resolve result: %+v %+v %q %v", res, gotProf, gotName, err)
	}

	// Conflicting role, workspace, base-url, project fail closed.
	for _, badFlags := range []map[string]string{
		{"role": "pm"},
		{"workspace": "other"},
		{"base-url": "http://127.0.0.1:9000"},
		{"project": "22222222-2222-4222-8222-222222222222"},
	} {
		if _, _, _, err := ResolveDailyProfile(badFlags, os.Getenv); err == nil {
			t.Fatalf("expected conflict rejection for %v", badFlags)
		}
	}

	// Explicit prod opt-in succeeds for HTTPS or loopback SSH tunnel, rejects
	// non-loopback plaintext HTTP and *.plane.so, and rejects unapproved prod entries tampered on disk.
	prodProf, err := ValidateProfileWithOptions(Profile{
		Environment:  "prod",
		BaseURL:      "https://plane.example.com",
		Workspace:    "haveshu",
		Project:      testProjectID,
		Role:         "qa",
		ProdApproved: true,
	}, false, true)
	if err != nil || !prodProf.ProdApproved || prodProf.Environment != "prod" {
		t.Fatalf("expected approved HTTPS prod profile, got %+v err=%v", prodProf, err)
	}
	tunnelProf, err := ValidateProfileWithOptions(Profile{
		Environment:  "prod",
		BaseURL:      "http://127.0.0.1:18080",
		Workspace:    "haveshu",
		Project:      testProjectID,
		Role:         "qa",
		ProdApproved: true,
	}, false, true)
	if err != nil || !tunnelProf.ProdApproved || tunnelProf.BaseURL != "http://127.0.0.1:18080" {
		t.Fatalf("expected approved loopback tunnel prod profile, got %+v err=%v", tunnelProf, err)
	}
	if _, err := ValidateProfileWithOptions(Profile{
		Environment:  "prod",
		BaseURL:      "http://192.0.2.10:8000",
		Workspace:    "haveshu",
		Project:      testProjectID,
		Role:         "qa",
		ProdApproved: true,
	}, false, true); !errors.Is(err, ErrProdTransport) {
		t.Fatalf("expected ErrProdTransport for non-loopback HTTP prod, got %v", err)
	}
	if _, err := ValidateProfileWithOptions(Profile{
		Environment:  "prod",
		BaseURL:      "https://app.plane.so",
		Workspace:    "haveshu",
		Project:      testProjectID,
		Role:         "qa",
		ProdApproved: true,
	}, false, true); err == nil {
		t.Fatal("expected rejection for *.plane.so even with allowProd=true")
	}

	// Unknown credential field injected into profiles.json must be rejected.
	if err := os.WriteFile(profilePath, []byte(`{"version":1,"default_profile":"dev-qa","profiles":{"dev-qa":{"environment":"dev","base_url":"http://localhost:8000","api_version":"v1","workspace":"haveshu","project":"`+testProjectID+`","role":"qa","mode":"read-only","api_key":"secret"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ResolveDailyProfile(nil, os.Getenv); err == nil {
		t.Fatal("expected rejection when secret field is present in profile file")
	}

	// Tampering environment="prod" without prod_approved=true must fail closed.
	if err := os.WriteFile(profilePath, []byte(`{"version":1,"default_profile":"tamper-prod","profiles":{"tamper-prod":{"environment":"prod","base_url":"https://plane.example.com","api_version":"v1","workspace":"haveshu","project":"`+testProjectID+`","role":"qa","mode":"read-only"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ResolveDailyProfile(nil, os.Getenv); err == nil {
		t.Fatal("expected rejection when environment=prod lacks prod_approved=true")
	}
}
