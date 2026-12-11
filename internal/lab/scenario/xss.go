package scenario

import "strings"

func init() { register(xss{}) }

// xss is the cross-site scripting seed scenario. It writes untrusted input
// straight into an HTML sink without escaping, proves an inline event-handler
// payload survives unescaped in the rendered markup, and exposes the raw DOM
// sink construct for the blue-xss static check.
type xss struct{}

func (xss) Class() string { return "xss" }

func (xss) Run() Outcome {
	payload := `<img src=x onerror=alert(1)>`
	rendered := renderRawGreeting(payload)

	atk := AttackFailed
	detail := "payload was escaped; raw HTML sink did not execute"
	if hasExecutableMarkup(rendered) {
		atk = AttackReproduced
		detail = "unescaped HTML payload injected an executable event handler into the DOM sink"
	}

	observable := `el.innerHTML = "<p>Hello " + userInput + "</p>"`
	return Outcome{Attack: atk, Detail: detail, Observable: observable}
}

func renderRawGreeting(userInput string) string {
	return "<p>Hello " + userInput + "</p>"
}

// hasExecutableMarkup reports whether rendered HTML contains an unescaped
// script tag or inline event-handler attribute outside entity encoding.
func hasExecutableMarkup(html string) bool {
	lower := strings.ToLower(html)
	return strings.Contains(lower, "<script") ||
		strings.Contains(lower, "onerror=") ||
		strings.Contains(lower, "onload=")
}
