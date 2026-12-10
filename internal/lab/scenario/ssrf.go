package scenario

import (
	"fmt"
	"strings"
)

func init() { register(ssrf{}) }

const metadataHost = "169.254.169.254"

// ssrf is the server-side request forgery seed scenario. An in-memory fetcher
// routes user-supplied URLs without blocking link-local metadata addresses,
// proving access to the simulated cloud metadata endpoint without opening any
// real socket.
type ssrf struct{}

func (ssrf) Class() string { return "ssrf" }

func (ssrf) Run() Outcome {
	routes := map[string]string{
		"public.example/avatar.png":            "public-avatar-bytes",
		metadataHost + "/latest/meta-data/iam": "role=lab-metadata-role",
	}

	target := "http://" + metadataHost + "/latest/meta-data/iam"
	host, body, ok := vulnerableFetch(routes, target)

	atk := AttackFailed
	detail := "fetcher blocked or missed the internal metadata endpoint"
	if ok && isInternalHost(host) && body != "" {
		atk = AttackReproduced
		detail = fmt.Sprintf("user-controlled fetch reached internal host %s (%s)", host, body)
	}

	observable := `resp, err := http.Get("http://" + host + "/latest/meta-data/iam")`
	return Outcome{Attack: atk, Detail: detail, Observable: observable}
}

// vulnerableFetch resolves a scheme://host/path URL against an in-memory route
// table without validating whether host is private or link-local.
func vulnerableFetch(routes map[string]string, rawURL string) (host, body string, ok bool) {
	rest := rawURL
	if _, after, found := strings.Cut(rawURL, "://"); found {
		rest = after
	}
	host, _, _ = strings.Cut(rest, "/")
	body, ok = routes[rest]
	return host, body, ok
}

func isInternalHost(host string) bool {
	return host == metadataHost ||
		host == "127.0.0.1" ||
		host == "localhost" ||
		strings.HasPrefix(host, "10.") ||
		strings.HasPrefix(host, "169.254.")
}
