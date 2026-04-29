package store

import (
	"fmt"
	"strings"
	"time"
)

// Card is a single kanban card backed by a markdown file.
type Card struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Priority string    `json:"priority,omitempty"` // "" | low | medium | high
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
	Body     string    `json:"body"`
	Filename string    `json:"filename,omitempty"`
}

// Checklist is a named group of task items parsed out of the body.
type Checklist struct {
	Name  string          `json:"name"`
	Items []ChecklistItem `json:"items"`
}

type ChecklistItem struct {
	Text   string `json:"text"`
	Done   bool   `json:"done"`
	Indent int    `json:"indent"`
}

// ProgressTotal returns done/total counts across all task items in the body.
func (c *Card) ProgressTotal() (done, total int) {
	for _, line := range strings.Split(c.Body, "\n") {
		t := strings.TrimLeft(line, " \t")
		switch {
		case strings.HasPrefix(t, "- [ ]") || strings.HasPrefix(t, "* [ ]"):
			total++
		case strings.HasPrefix(t, "- [x]") || strings.HasPrefix(t, "- [X]"),
			strings.HasPrefix(t, "* [x]") || strings.HasPrefix(t, "* [X]"):
			total++
			done++
		}
	}
	return
}

// Checklists parses the body into groups separated by `### heading` lines.
func (c *Card) Checklists() []Checklist {
	var out []Checklist
	cur := Checklist{}
	flush := func() {
		if cur.Name != "" || len(cur.Items) > 0 {
			out = append(out, cur)
		}
		cur = Checklist{}
	}
	for _, line := range strings.Split(c.Body, "\n") {
		if strings.HasPrefix(line, "### ") {
			flush()
			cur.Name = strings.TrimSpace(strings.TrimPrefix(line, "### "))
			continue
		}
		trimmed := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trimmed)
		var done bool
		var text string
		switch {
		case strings.HasPrefix(trimmed, "- [ ]") || strings.HasPrefix(trimmed, "* [ ]"):
			text = strings.TrimSpace(trimmed[5:])
		case strings.HasPrefix(trimmed, "- [x]") || strings.HasPrefix(trimmed, "- [X]") ||
			strings.HasPrefix(trimmed, "* [x]") || strings.HasPrefix(trimmed, "* [X]"):
			done = true
			text = strings.TrimSpace(trimmed[5:])
		default:
			continue
		}
		cur.Items = append(cur.Items, ChecklistItem{Text: text, Done: done, Indent: indent / 2})
	}
	flush()
	return out
}

// ParseCard parses a markdown file (optional YAML frontmatter + body) into a Card.
func ParseCard(id string, data []byte) (*Card, error) {
	c := &Card{ID: id}
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(s, "\n")
	i := 0
	if len(lines) > 0 && lines[0] == "---" {
		j := 1
		for j < len(lines) && lines[j] != "---" {
			j++
		}
		if j < len(lines) {
			for _, fl := range lines[1:j] {
				fl = strings.TrimSpace(fl)
				if fl == "" {
					continue
				}
				colon := strings.Index(fl, ":")
				if colon < 0 {
					continue
				}
				key := strings.TrimSpace(fl[:colon])
				val := parseYAMLValue(strings.TrimSpace(fl[colon+1:]))
				switch key {
				case "title":
					c.Title = val
				case "priority":
					c.Priority = val
				case "created":
					if t, err := time.Parse(time.RFC3339, val); err == nil {
						c.Created = t
					}
				case "updated":
					if t, err := time.Parse(time.RFC3339, val); err == nil {
						c.Updated = t
					}
				}
			}
			i = j + 1
		}
	}
	body := strings.Join(lines[i:], "\n")
	body = strings.TrimPrefix(body, "\n")
	c.Body = body
	if c.Title == "" {
		for _, l := range strings.Split(body, "\n") {
			l = strings.TrimSpace(l)
			if l != "" {
				c.Title = strings.TrimPrefix(l, "# ")
				break
			}
		}
		if c.Title == "" {
			c.Title = "Untitled"
		}
	}
	return c, nil
}

// Serialize writes the card back to markdown with YAML frontmatter.
func (c *Card) Serialize() []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %s\n", yamlString(c.Title))
	if c.Priority != "" {
		fmt.Fprintf(&b, "priority: %s\n", c.Priority)
	}
	if !c.Created.IsZero() {
		fmt.Fprintf(&b, "created: %s\n", c.Created.UTC().Format(time.RFC3339))
	}
	if !c.Updated.IsZero() {
		fmt.Fprintf(&b, "updated: %s\n", c.Updated.UTC().Format(time.RFC3339))
	}
	b.WriteString("---\n")
	if c.Body != "" {
		if !strings.HasPrefix(c.Body, "\n") {
			b.WriteString("\n")
		}
		b.WriteString(c.Body)
		if !strings.HasSuffix(c.Body, "\n") {
			b.WriteString("\n")
		}
	}
	return []byte(b.String())
}

func yamlString(s string) string {
	if s == "" || needsYAMLQuoting(s) {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		s = strings.ReplaceAll(s, "\n", `\n`)
		return `"` + s + `"`
	}
	return s
}

var yamlKeywords = map[string]struct{}{
	"true": {}, "True": {}, "TRUE": {}, "yes": {}, "Yes": {}, "YES": {},
	"on": {}, "On": {}, "ON": {},
	"false": {}, "False": {}, "FALSE": {}, "no": {}, "No": {}, "NO": {},
	"off": {}, "Off": {}, "OFF": {},
	"null": {}, "Null": {}, "NULL": {}, "~": {},
}

func needsYAMLQuoting(s string) bool {
	if strings.ContainsAny(s, ":#\"'\n") {
		return true
	}
	if len(s) == 0 {
		return true
	}
	if _, ok := yamlKeywords[s]; ok {
		return true
	}
	if s[0] == '-' || s[0] == '+' || s[0] == '.' || (s[0] >= '0' && s[0] <= '9') {
		return true
	}
	return false
}

func parseYAMLValue(val string) string {
	if len(val) < 2 {
		return val
	}
	if val[0] == '"' && val[len(val)-1] == '"' {
		return unescapeYAMLDoubleQuoted(val[1 : len(val)-1])
	}
	if val[0] == '\'' && val[len(val)-1] == '\'' {
		return strings.ReplaceAll(val[1:len(val)-1], "''", "'")
	}
	return val
}

func unescapeYAMLDoubleQuoted(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '\\':
				b.WriteByte('\\')
				i++
			case '"':
				b.WriteByte('"')
				i++
			case 'n':
				b.WriteByte('\n')
				i++
			default:
				b.WriteByte(s[i])
			}
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
