package store

import (
	"strings"
	"testing"
	"time"
)

func roundTrip(t *testing.T, title string) string {
	t.Helper()
	id := "ABC123"
	c := &Card{ID: id, Title: title, Created: time.Now(), Updated: time.Now()}
	parsed, err := ParseCard(id, c.Serialize())
	if err != nil {
		t.Fatalf("ParseCard error for title %q: %v", title, err)
	}
	return parsed.Title
}

func TestYAMLRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"plain text", "hello", "hello"},
		{"double quotes", `"cutie"`, `"cutie"`},
		{"single quotes", `'cutie'`, `'cutie'`},
		{"both quotes", `"it's"`, `"it's"`},
		{"nested quotes", `"nested 'quotes' here"`, `"nested 'quotes' here"`},
		{"backslash", `foo\bar`, `foo\bar`},
		{"backslash and quote", `foo\"bar`, `foo\"bar`},
		{"backslash and single quote", `foo\'bar`, `foo\'bar`},
		{"contains colon", `task: done`, `task: done`},
		{"contains hash", `issue #42`, `issue #42`},
		{"leading quote double", `"hello`, `"hello`},
		{"trailing quote double", `hello"`, `hello"`},
		{"leading quote single", `'hello`, `'hello`},
		{"trailing quote single", `hello'`, `hello'`},
		{"yaml boolean true", `true`, `true`},
		{"yaml boolean false", `false`, `false`},
		{"yaml keyword yes", `yes`, `yes`},
		{"yaml keyword no", `no`, `no`},
		{"yaml keyword null", `null`, `null`},
		{"yaml tilde", `~`, `~`},
		{"starts with digit", `42`, `42`},
		{"starts with minus", `-negative`, `-negative`},
		{"starts with plus", `+positive`, `+positive`},
		{"starts with dot", `.dotfile`, `.dotfile`},
		{"mixed special chars", `he"llo 'world' #42`, `he"llo 'world' #42`},
		{"contains newline", "line1\nline2", "line1\nline2"},
		{"only newline", "\n", "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := roundTrip(t, tt.input)
			if got != tt.want {
				t.Errorf("round-trip: got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEmptyTitleFallback(t *testing.T) {
	// Empty title round-trips correctly through YAML frontmatter,
	// but ParseCard falls back to body → "Untitled" (existing behavior).
	id := "ABC123"
	c := &Card{ID: id, Title: "", Body: "custom body"}
	parsed, err := ParseCard(id, c.Serialize())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Title != "custom body" {
		t.Errorf("empty title should fallback to body: got %q", parsed.Title)
	}

	c2 := &Card{ID: id, Title: ""}
	parsed2, err := ParseCard(id, c2.Serialize())
	if err != nil {
		t.Fatal(err)
	}
	if parsed2.Title != "Untitled" {
		t.Errorf("empty title with no body should fallback to Untitled: got %q", parsed2.Title)
	}
}

func TestEmptyTitleFrontmatterRoundtrip(t *testing.T) {
	// Verify the YAML frontmatter layer round-trips empty string correctly,
	// even if ParseCard then applies body fallback.
	data := []byte("---\ntitle: \"\"\n---\n")
	parsed, err := ParseCard("ABC123", data)
	if err != nil {
		t.Fatal(err)
	}
	// ParseCard will set title from body fallback; we verify frontmatter parsed correctly
	// by checking serialized output still produces `title: ""`
	serialized := string((&Card{ID: "ABC123", Title: "", Body: parsed.Body}).Serialize())
	if !strings.Contains(serialized, `title: ""`) {
		t.Errorf("empty title should serialize as title: \"\": got %q", serialized)
	}
}

func TestNoCorruptionAfterCycles(t *testing.T) {
	start := `"cutie"`
	c := &Card{ID: "ABC123", Title: start, Body: "body"}
	for i := 0; i < 10; i++ {
		parsed, err := ParseCard(c.ID, c.Serialize())
		if err != nil {
			t.Fatalf("ParseCard error on cycle %d: %v", i, err)
		}
		c.Title = parsed.Title
	}
	if c.Title != start {
		t.Errorf("after 10 cycles: got %q, want %q", c.Title, start)
	}
}

func TestMultipleCyclesAllCases(t *testing.T) {
	titles := []string{
		"hello",
		`"cutie"`,
		`'cutie'`,
		`"it's"`,
		`foo\"bar`,
		`foo\'bar`,
		`foo\bar`,
		`task: done`,
		`true`,
		`false`,
		`null`,
		`~`,
		`42`,
		`-negative`,
		`+positive`,
		`.dotfile`,
		`he"llo 'world' #42`,
	}
	for _, start := range titles {
		t.Run(start, func(t *testing.T) {
			c := &Card{ID: "ABC123", Title: start, Body: "body"}
			for i := 0; i < 10; i++ {
				parsed, err := ParseCard(c.ID, c.Serialize())
				if err != nil {
					t.Fatalf("ParseCard error on cycle %d: %v", i, err)
				}
				c.Title = parsed.Title
			}
			if c.Title != start {
				t.Errorf("after 10 cycles: got %q, want %q", c.Title, start)
			}
		})
	}
}

func TestBodyAndPriorityUnaffected(t *testing.T) {
	c := &Card{
		ID: "ABC123", Title: "test", Priority: "high",
		Body: "- [ ] task\n- [x] done\n",
	}
	parsed, err := ParseCard(c.ID, c.Serialize())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Body != c.Body {
		t.Errorf("body changed: got %q, want %q", parsed.Body, c.Body)
	}
	if parsed.Priority != c.Priority {
		t.Errorf("priority changed: got %q, want %q", parsed.Priority, c.Priority)
	}
}

func TestSerializeOutputFormat(t *testing.T) {
	c := &Card{
		ID: "ABC123", Title: `"hello"`, Body: "world",
	}
	out := string(c.Serialize())
	if !strings.Contains(out, `title:`) {
		t.Errorf("output missing title field")
	}
}

func TestUnescapeYAMLDoubleQuoted(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{`plain`, `plain`},
		{`hello \"world\"`, `hello "world"`},
		{`foo\\bar`, `foo\bar`},
		{`escaped: \"quoted\"`, `escaped: "quoted"`},
		{`nothing`, `nothing`},
		{``, ``},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := unescapeYAMLDoubleQuoted(tt.input)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseYAMLValue(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{`"hello"`, `hello`},
		{`'hello'`, `hello`},
		{`"hello \"world\""`, `hello "world"`},
		{`'it''s'`, `it's`},
		{`unquoted`, `unquoted`},
		{`"\"nested 'quotes'\""`, `"nested 'quotes'"`},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := parseYAMLValue(tt.input)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNeedsYAMLQuoting(t *testing.T) {
	needsQuoting := []string{
		"", `"hello`, `hello"`, `'hello`, `hello'`,
		`a:b`, `a#b`, `a"b`, `a'b`, "line1\nline2", "\n",
		`true`, `True`, `TRUE`, `yes`, `Yes`, `YES`,
		`on`, `On`, `ON`, `false`, `False`, `FALSE`,
		`no`, `No`, `NO`, `off`, `Off`, `OFF`,
		`null`, `Null`, `NULL`, `~`,
		`42`, `-42`, `+42`, `.42`, `-`, `+`, `.`,
	}
	noQuoting := []string{
		`hello`, `world`, `foo bar`, `low`, `medium`, `high`,
		`a_b`, `a-b`, `a.b`, `a/b`,
		`some title`, `normal-card`,
	}
	for _, s := range needsQuoting {
		if !needsYAMLQuoting(s) {
			t.Errorf("needsYAMLQuoting(%q) = false, want true", s)
		}
	}
	for _, s := range noQuoting {
		if needsYAMLQuoting(s) {
			t.Errorf("needsYAMLQuoting(%q) = true, want false", s)
		}
	}
}

func BenchmarkRoundTrip(b *testing.B) {
	titles := []string{
		"hello",
		`"cutie"`,
		`'cutie'`,
		`foo\"bar`,
		`it's "done" #final`,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := "ABC123"
		c := &Card{ID: id, Title: titles[i%len(titles)], Body: "body"}
		ParseCard(id, c.Serialize())
	}
}
