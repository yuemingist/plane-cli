package config

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Resolved struct {
	Name string `json:"connection,omitempty"`
	Connection
	Sources map[string]string `json:"sources"`
}

// Resolve uses only nonsecret configuration. The flag map retains presence so
// explicit empty values are not silently replaced by environment defaults.
func Resolve(f File, flags map[string]string, getenv func(string) string) (Resolved, error) {
	r := Resolved{Sources: map[string]string{}}
	name, source := f.Default, "default"
	if s := getenv("PLANE_CLI_CONNECTION"); s != "" {
		name, source = s, "environment"
	}
	if s, ok := flags["connection"]; ok {
		name, source = s, "flag"
	}
	r.Name = name
	r.Sources["connection"] = source
	if name != "" {
		c, ok := f.Connections[name]
		if !ok {
			return r, errors.New("selected connection does not exist")
		}
		r.Connection = c
	}
	fields := []struct {
		key, env string
		dst      *string
		fallback string
	}{
		{"base-url", "BASE_URL", &r.BaseURL, ""}, {"api-version", "API_VERSION", &r.APIVersion, "v2"},
		{"workspace", "WORKSPACE", &r.Workspace, ""}, {"project", "PROJECT", &r.Project, ""},
		{"auth-mode", "AUTH_MODE", &r.AuthMode, "api-key"}, {"credential-backend", "CREDENTIAL_BACKEND", &r.Backend, "file"},
		{"timeout", "TIMEOUT", &r.Timeout, "5m"}, {"request-timeout", "REQUEST_TIMEOUT", &r.RequestTimeout, "30s"}, {"ca-file", "CA_FILE", &r.CAFile, ""},
	}
	for _, field := range fields {
		src := "connection"
		if *field.dst == "" {
			*field.dst = field.fallback
			src = "default"
		}
		if s := getenv("PLANE_CLI_" + field.env); s != "" {
			*field.dst = s
			src = "environment"
		}
		if s, ok := flags[field.key]; ok {
			*field.dst = s
			src = "flag"
		}
		r.Sources[field.key] = src
	}
	c, e := Validate(r.Connection)
	r.Connection = c
	return r, e
}

var localSlug = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
var localUUID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// ResolveLocal takes the approval tuple only from the launcher, never from
// stored connections, ambient cloud settings or command-line overrides.
func ResolveLocal(flags map[string]string, getenv func(string) string) (Resolved, error) {
	base := getenv("PLANE_CLI_LOCAL_BASE_URL")
	workspace := getenv("PLANE_CLI_LOCAL_WORKSPACE")
	project := getenv("PLANE_CLI_LOCAL_PROJECT")
	port, err := strconv.Atoi(strings.TrimPrefix(base, "http://127.0.0.1:"))
	if err != nil || port < 1 || port > 65535 || base != "http://127.0.0.1:"+strconv.Itoa(port) || !localSlug.MatchString(workspace) || !localUUID.MatchString(project) {
		return Resolved{}, errors.New("local mode requires an approved numeric loopback HTTP origin, workspace and lowercase project UUID")
	}
	values := map[string]string{"base-url": base, "workspace": workspace, "project": project, "api-version": "v1", "auth-mode": "api-key", "credential-backend": "env"}
	for k, want := range values {
		ambient := getenv("PLANE_CLI_" + strings.ToUpper(strings.ReplaceAll(k, "-", "_")))
		if actual, ok := flags[k]; (ok && actual != want) || (ambient != "" && ambient != want) {
			return Resolved{}, errors.New("setting conflicts with approved local target")
		}
	}
	for _, k := range []string{"timeout", "request-timeout"} {
		if value, ok := flags[k]; ok {
			values[k] = value
		}
	}
	return Resolve(File{}, values, func(string) string { return "" })
}

func Read() (File, error) {
	path, e := Directory()
	if e != nil {
		return File{}, e
	}
	s, e := Open(path, false)
	if errors.Is(e, os.ErrNotExist) {
		return File{Version: Version, Connections: map[string]Connection{}}, nil
	}
	if e != nil {
		return File{}, e
	}
	defer func() { _ = s.Close() }()
	return s.Load()
}
func (r Resolved) Deadlines() (time.Duration, time.Duration) {
	total, _ := time.ParseDuration(r.Timeout)
	request, _ := time.ParseDuration(r.RequestTimeout)
	return total, request
}
