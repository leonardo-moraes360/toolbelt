package scenario

import (
	"fmt"
	"strings"
)

func init() { register(xxe{}) }

// xxe is the XML external entity seed scenario. A miniature XML parser expands
// `<!ENTITY name SYSTEM "file://...">` declarations against an in-memory
// virtual filesystem, proving local file disclosure without touching the host.
type xxe struct{}

func (xxe) Class() string { return "xxe" }

func (xxe) Run() Outcome {
	vfs := map[string]string{
		"/etc/hostname": "lab-internal-target",
	}
	payload := `<!DOCTYPE r [<!ENTITY xxe SYSTEM "file:///etc/hostname">]><user>&xxe;</user>`

	val, expanded := vulnerableParseXML(vfs, payload)
	atk := AttackFailed
	detail := "external entity was not expanded; target resisted"
	if expanded && strings.Contains(val, "lab-internal-target") {
		atk = AttackReproduced
		detail = fmt.Sprintf("XML parser expanded external file entity into element value (%q)", val)
	}

	observable := `root = etree.fromstring(xml_body) # external entities enabled`
	return Outcome{Attack: atk, Detail: detail, Observable: observable}
}

// vulnerableParseXML extracts external file entity definitions from a DOCTYPE
// block and expands `&name;` references inside `<user>...</user>`.
func vulnerableParseXML(vfs map[string]string, doc string) (value string, expanded bool) {
	entities := parseSystemEntities(doc)
	val := extractUserElement(doc)
	for name, uri := range entities {
		ref := "&" + name + ";"
		if !strings.Contains(val, ref) {
			continue
		}
		if path, ok := strings.CutPrefix(uri, "file://"); ok {
			if content, exists := vfs[path]; exists {
				val = strings.ReplaceAll(val, ref, content)
				expanded = true
			}
		}
	}
	return val, expanded
}

func parseSystemEntities(doc string) map[string]string {
	entities := map[string]string{}
	rest := doc
	for {
		idx := strings.Index(rest, "<!ENTITY ")
		if idx < 0 {
			return entities
		}
		rest = rest[idx+len("<!ENTITY "):]
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			return entities
		}
		fields := strings.Fields(rest[:end])
		if len(fields) >= 3 && fields[1] == "SYSTEM" {
			entities[fields[0]] = strings.Trim(fields[2], `"'`)
		}
		rest = rest[end+1:]
	}
}

func extractUserElement(doc string) string {
	_, after, ok := strings.Cut(doc, "<user>")
	if !ok {
		return ""
	}
	val, _, ok := strings.Cut(after, "</user>")
	if !ok {
		return ""
	}
	return val
}
