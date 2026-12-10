package scenario

import (
	"fmt"
	"strings"
)

func init() { register(deser{}) }

// deser is the insecure deserialization seed scenario. A miniature object
// deserializer decodes untrusted typed frames without a type allowlist,
// invoking a gadget hook during unmarshaling.
type deser struct{}

func (deser) Class() string { return "insecure-deserialization" }

func (deser) Run() Outcome {
	_, gadget := vulnerableDeserialize("TYPE:Gadget;hook=invoke_shell")

	atk := AttackFailed
	detail := "deserializer rejected gadget frame; target resisted"
	if gadget != "" {
		atk = AttackReproduced
		detail = fmt.Sprintf("untrusted object stream triggered gadget hook %q during deserialization", gadget)
	}

	observable := `session = pickle.loads(raw_cookie)`
	return Outcome{Attack: atk, Detail: detail, Observable: observable}
}

// vulnerableDeserialize decodes a `TYPE:<kind>;k=v` frame. Benign Session
// frames return the user; Gadget frames trigger their hook because no class
// allowlist is enforced.
func vulnerableDeserialize(stream string) (user, gadgetHook string) {
	parts := strings.Split(stream, ";")
	if len(parts) == 0 {
		return "", ""
	}
	kind, ok := strings.CutPrefix(strings.TrimSpace(parts[0]), "TYPE:")
	if !ok {
		return "", ""
	}
	attrs := parseAttrs(parts[1:])
	switch kind {
	case "Session":
		return attrs["user"], ""
	case "Gadget":
		return "", attrs["hook"]
	default:
		return "", ""
	}
}

func parseAttrs(pairs []string) map[string]string {
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok {
			out[k] = v
		}
	}
	return out
}
