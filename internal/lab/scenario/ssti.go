package scenario

import (
	"fmt"
	"strconv"
	"strings"
)

func init() { register(ssti{}) }

// ssti is the server-side template injection seed scenario. It interpolates
// untrusted user input directly into a template string before evaluating
// `{{expr}}` expressions, proving attacker-controlled evaluation in miniature.
type ssti struct{}

func (ssti) Class() string { return "ssti" }

func (ssti) Run() Outcome {
	rendered := renderDynamicTemplate("{{7*7}}")

	atk := AttackFailed
	detail := "template expression was not evaluated; target resisted"
	if strings.Contains(rendered, "49") && !strings.Contains(rendered, "{{7*7}}") {
		atk = AttackReproduced
		detail = fmt.Sprintf("dynamic template evaluated injected expression to %q", rendered)
	}

	observable := `return render_template_string("Hello " + name + "!")`
	return Outcome{Attack: atk, Detail: detail, Observable: observable}
}

// renderDynamicTemplate embeds raw user input into a template source and
// evaluates simple `{{a*b}}` and `{{a+b}}` arithmetic expressions.
func renderDynamicTemplate(userInput string) string {
	src := "Hello " + userInput + "!"
	var out strings.Builder
	for {
		start := strings.Index(src, "{{")
		if start < 0 {
			out.WriteString(src)
			return out.String()
		}
		end := strings.Index(src[start+2:], "}}")
		if end < 0 {
			out.WriteString(src)
			return out.String()
		}
		out.WriteString(src[:start])
		expr := strings.TrimSpace(src[start+2 : start+2+end])
		out.WriteString(evalTemplateExpr(expr))
		src = src[start+2+end+2:]
	}
}

func evalTemplateExpr(expr string) string {
	if lhs, rhs, ok := strings.Cut(expr, "*"); ok {
		a, errA := strconv.Atoi(strings.TrimSpace(lhs))
		b, errB := strconv.Atoi(strings.TrimSpace(rhs))
		if errA == nil && errB == nil {
			return strconv.Itoa(a * b)
		}
	}
	if lhs, rhs, ok := strings.Cut(expr, "+"); ok {
		a, errA := strconv.Atoi(strings.TrimSpace(lhs))
		b, errB := strconv.Atoi(strings.TrimSpace(rhs))
		if errA == nil && errB == nil {
			return strconv.Itoa(a + b)
		}
	}
	return "{{" + expr + "}}"
}
