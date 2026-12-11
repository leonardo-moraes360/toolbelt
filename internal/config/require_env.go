package config

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// RequireEnvKind specifies what verify.require_env checks for a variable's value.
type RequireEnvKind string

const (
	RequireEnvNonEmpty RequireEnvKind = "nonempty"
	RequireEnvPath     RequireEnvKind = "path"
	RequireEnvExec     RequireEnvKind = "exec"
)

// RequireEnvSpec is one entry in verify.require_env.
// In YAML it accepts either a bare variable name string ("PAPRIKA_CHROMIUM")
// or a mapping ({name, kind, hint}).
type RequireEnvSpec struct {
	Name string         `yaml:"name"`
	Kind RequireEnvKind `yaml:"kind,omitempty"`
	Hint string         `yaml:"hint,omitempty"`
}

// rawRequireEnvSpec breaks yaml.Unmarshaler/yaml.Marshaler recursion.
type rawRequireEnvSpec struct {
	Name string         `yaml:"name"`
	Kind RequireEnvKind `yaml:"kind,omitempty"`
	Hint string         `yaml:"hint,omitempty"`
}

// EffectiveKind returns the normalized validation kind, defaulting to nonempty.
func (s RequireEnvSpec) EffectiveKind() RequireEnvKind {
	if k := RequireEnvKind(strings.TrimSpace(string(s.Kind))); k != "" {
		return k
	}
	return RequireEnvNonEmpty
}

// UnmarshalYAML decodes either a plain variable name scalar or a structured mapping.
func (s *RequireEnvSpec) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			return errors.New("verify.require_env: empty entry")
		}
		var name string
		if err := value.Decode(&name); err != nil {
			return fmt.Errorf("verify.require_env: %w", err)
		}
		*s = RequireEnvSpec{Name: name}
		return nil
	case yaml.MappingNode:
		var raw rawRequireEnvSpec
		if err := value.Decode(&raw); err != nil {
			return fmt.Errorf("verify.require_env: %w", err)
		}
		*s = RequireEnvSpec(raw)
		return nil
	default:
		return fmt.Errorf("verify.require_env: entry must be a string or mapping")
	}
}

// MarshalYAML emits a bare string for plain nonempty entries without hints,
// preserving compact backward-compatible YAML.
func (s RequireEnvSpec) MarshalYAML() (any, error) {
	if (s.Kind == "" || s.Kind == RequireEnvNonEmpty) && s.Hint == "" {
		return s.Name, nil
	}
	return rawRequireEnvSpec(s), nil
}

// RequireEnvSpecs converts bare variable names into default RequireEnvSpec entries.
func RequireEnvSpecs(names ...string) []RequireEnvSpec {
	out := make([]RequireEnvSpec, len(names))
	for i, n := range names {
		out[i] = RequireEnvSpec{Name: n}
	}
	return out
}
