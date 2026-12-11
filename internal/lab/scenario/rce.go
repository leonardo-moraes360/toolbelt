package scenario

import (
	"fmt"
	"strings"
)

func init() { register(rce{}) }

// rce is the command-injection / RCE seed scenario. A miniature shell command
// runner builds a shell string by concatenation and splits on shell command
// separators, proving execution of an injected command purely in memory.
type rce struct{}

func (rce) Class() string { return "rce" }

func (rce) Run() Outcome {
	invoked, output := vulnerableShellPing("127.0.0.1; id")

	atk := AttackFailed
	detail := "injected command separator did not spawn an extra command"
	if len(invoked) > 1 && containsString(invoked, "id") {
		atk = AttackReproduced
		detail = fmt.Sprintf("command injection executed %v (output: %s)", invoked, output)
	}

	observable := `subprocess.run("ping -c 1 " + host, shell=True)`
	return Outcome{Attack: atk, Detail: detail, Observable: observable}
}

// vulnerableShellPing emulates `sh -c "ping -c 1 " + host` against a tiny
// in-memory command table without spawning any real process.
func vulnerableShellPing(host string) (invoked []string, output string) {
	builtins := map[string]string{
		"ping": "1 packets transmitted, 1 received",
		"id":   "uid=1000(app) gid=1000(app)",
	}
	cmdLine := "ping -c 1 " + host
	normalized := strings.NewReplacer("&&", ";", "|", ";").Replace(cmdLine)
	var out []string
	for _, segment := range strings.Split(normalized, ";") {
		fields := strings.Fields(segment)
		if len(fields) == 0 {
			continue
		}
		bin := fields[0]
		invoked = append(invoked, bin)
		if resp, ok := builtins[bin]; ok {
			out = append(out, resp)
		}
	}
	return invoked, strings.Join(out, " | ")
}

func containsString(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}
