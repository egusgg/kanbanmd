package store

import (
	"fmt"
	"regexp"
	"strings"
)

// Board is the high-level layout: title + ordered columns, each with an ordered list of card ids.
type Board struct {
	Title   string
	Columns []Column
}

// Column is a named lane with ordered card references.
type Column struct {
	Name    string
	CardIDs []string
}

var cardLinkRe = regexp.MustCompile(`\(cards/([^)]+\.md)\)`)

// ParseBoard extracts column structure from board.md. Columns are `## Headings`;
// card references are markdown links like `- [Title](cards/<id>-<slug>.md)`.
func ParseBoard(data []byte) *Board {
	b := &Board{}
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	var cur *Column
	for _, line := range strings.Split(s, "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trim, "# "):
			if b.Title == "" {
				b.Title = strings.TrimSpace(strings.TrimPrefix(trim, "# "))
			}
		case strings.HasPrefix(trim, "## "):
			name := strings.TrimSpace(strings.TrimPrefix(trim, "## "))
			b.Columns = append(b.Columns, Column{Name: name})
			cur = &b.Columns[len(b.Columns)-1]
		default:
			if cur == nil {
				continue
			}
			m := cardLinkRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			id, _, ok := ParseCardFilename(m[1])
			if !ok {
				continue
			}
			cur.CardIDs = append(cur.CardIDs, id)
		}
	}
	return b
}

// SerializeBoard produces a human-editable board.md. `titles` and `filenames` are looked up by card id.
func SerializeBoard(b *Board, titles, filenames map[string]string) []byte {
	var out strings.Builder
	title := b.Title
	if title == "" {
		title = "Board"
	}
	fmt.Fprintf(&out, "# %s\n\n", title)
	for _, col := range b.Columns {
		fmt.Fprintf(&out, "## %s\n\n", col.Name)
		for _, id := range col.CardIDs {
			t := titles[id]
			if t == "" {
				t = id
			}
			fn := filenames[id]
			if fn == "" {
				fn = id + ".md"
			}
			fmt.Fprintf(&out, "- [%s](cards/%s)\n", escapeLinkText(t), fn)
		}
		out.WriteString("\n")
	}
	return []byte(out.String())
}

// escapeLinkText escapes characters that would break a markdown link's text portion.
func escapeLinkText(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "[", `\[`)
	s = strings.ReplaceAll(s, "]", `\]`)
	return s
}
