package models

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type RegistryType string

const (
	RegistryTypeGitHub RegistryType = "github"
)

type CLI struct {
	ID           int
	Name         string
	Image        string
	ConfigMounts map[string]ConfigMount
	PortMappings map[string]string
	ExtraRunArgs []ExtraRunArg
	// Alias opts this CLI into an un-prefixed alias when alias_mode is "some".
	Alias bool
	// App marks a graphical app: dp passes it the display and the GPU.
	App bool
	// Audio gives a graphical app your sound server: speakers and microphone.
	Audio bool
}

type RemotePackage struct {
	// The JSON field stays "container" so already-published registries keep working.
	Image        string                 `json:"container"`
	ConfigMounts map[string]ConfigMount `json:"configmounts,omitempty"`
	PortMappings map[string]string      `json:"portmappings,omitempty"`
	ExtraRunArgs []ExtraRunArg          `json:"extra_run_args,omitempty"`
	App          bool                   `json:"app,omitempty"`
	Audio        bool                   `json:"audio,omitempty"` // only takes effect with App
}

type ExtraRunArg struct {
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

func (a ExtraRunArg) String() string { return strings.Join(a.Args, " ") }

func (a *ExtraRunArg) UnmarshalJSON(data []byte) error {
	// rawArg has the same fields but no custom UnmarshalJSON, so decoding into
	// it doesn't recurse back here.
	type rawArg ExtraRunArg
	var r rawArg
	if err := json.Unmarshal(data, &r); err != nil {
		return fmt.Errorf("extra run arg must be a {args, description} object: %w", err)
	}
	if len(r.Args) == 0 {
		return fmt.Errorf("extra run arg is missing \"args\"")
	}
	for _, arg := range r.Args {
		if strings.TrimSpace(arg) == "" {
			return fmt.Errorf("extra run arg %q contains an empty token", strings.Join(r.Args, " "))
		}
	}
	// Only flags are allowed
	if !strings.HasPrefix(r.Args[0], "-") {
		return fmt.Errorf("extra run arg must start with a flag, got %q", r.Args[0])
	}
	if strings.TrimSpace(r.Description) == "" {
		return fmt.Errorf("extra run arg %q is missing \"description\"", strings.Join(r.Args, " "))
	}
	*a = ExtraRunArg(r)
	return nil
}

// ExtraRunArgsFlat flattens the entries into the token slice passed to exec.
// Sized in one pass first so the result is a single allocation, and nil when
// there is nothing to add (appending nil... is a no-op at the call site).
func ExtraRunArgsFlat(args []ExtraRunArg) []string {
	n := 0
	for _, a := range args {
		n += len(a.Args)
	}
	if n == 0 {
		return nil
	}
	flat := make([]string, 0, n)
	for _, a := range args {
		flat = append(flat, a.Args...)
	}
	return flat
}

type ConfigMount struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

func (m ConfigMount) IsFile() bool { return m.Type == "file" }

// UnmarshalJSON accepts either a bare path string (a directory mount, the
// original format) or an object {"path": "...", "type": "file"|"dir"}.
func (m *ConfigMount) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		m.Path = s
		m.Type = "dir"
		return nil
	}
	// rawMount has the same fields but no custom UnmarshalJSON, so decoding
	// into it doesn't recurse back here.
	type rawMount ConfigMount
	var r rawMount
	if err := json.Unmarshal(data, &r); err != nil {
		return fmt.Errorf("config mount must be a path string or {path, type} object: %w", err)
	}
	if r.Path == "" {
		return fmt.Errorf("config mount object is missing \"path\"")
	}
	switch r.Type {
	case "", "dir", "directory":
		r.Type = "dir"
	case "file":
	default:
		return fmt.Errorf("invalid config mount type %q (expected \"file\" or \"dir\")", r.Type)
	}
	*m = ConfigMount(r)
	return nil
}

type LocalMount struct {
	Source string `json:"source,omitempty"`
	Path   string `json:"path"`
	Mode   string `json:"mode"` // Mode is "ro", "rw", "h" (hidden), or "wt" (write-trapped). "h" is not valid with a Source.
}

type LocalMountConfigFile struct {
	Mounts []LocalMount `json:"mounts"`
}

type RemoteRegistry struct {
	URI          string
	RegistryType RegistryType
	Priority     int
	Name         string
}

type RemotePackageInfo struct {
	DefaultName string  `json:"default_name"`
	Description *string `json:"description"`
}

type Workspace struct {
	ID   int
	Name string
}

type MountProtection struct {
	ID          int
	WorkspaceID int
	MountPath   string
	Permission  string
}

type Variant struct {
	Of          string            `json:"of"`
	BuildFile   string            `json:"build_file"`
	LocalMounts map[string]string `json:"local_mounts,omitempty"`
	CUDA        bool              `json:"cuda,omitempty"`
	Audio       bool              `json:"audio,omitempty"`
}

type FileVariant struct {
	BuildFile   string            `json:"build_file"`
	LocalMounts map[string]string `json:"local_mounts,omitempty"`
	CUDA        bool              `json:"cuda,omitempty"`  // also give the CLI the NVIDIA GPU, CUDA included
	Audio       bool              `json:"audio,omitempty"` // give a graphical app speakers and microphone, once accepted at build
}

type VariantConfigFile struct {
	Variants map[string]FileVariant `json:"variants"`
}

type TrackedVariant struct {
	ID         int
	CLIName    string
	ProjectDir string
	Image      string
	BuiltAt    time.Time
	LastUsedAt time.Time // zero if it has never been run
}

// LastActivity is what prune measures age by.
func (v TrackedVariant) LastActivity() time.Time {
	if v.LastUsedAt.IsZero() {
		return v.BuiltAt
	}
	return v.LastUsedAt
}

func MakeRegistryType(s string) (RegistryType, error) {
	switch s {
	case "github":
		return RegistryTypeGitHub, nil
	default:
		return "", fmt.Errorf("invalid registry type: %s", s)
	}
}

func (rt RegistryType) String() string {
	return string(rt)
}

func (mp MountProtection) String() string {
	return fmt.Sprintf("%s:%s", mp.MountPath, mp.Permission)
}
