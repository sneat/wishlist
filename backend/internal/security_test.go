package internal

import (
	"encoding/json"
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func TestSanitizeHTML(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"plain text", "One\nTwo\n\nThree", "<p>One<br>Two</p><p>Three</p>"},
		{"allowed tags", "<b>Bold</b>", "<b>Bold</b>"},
		{"less-than sign", "For < 5 players", "<p>For &lt; 5 players</p>"},
		{"script", "<script>alert(1)</script>Hi", "Hi"},
	} {
		if got := sanitizeHTML(tt.in); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}

	// The added </p> would otherwise complete this tag.
	if got := sanitizeHTML("<img src=x onerror=alert(1) x="); strings.Contains(got, "<img") {
		t.Errorf("unclosed tag survived: %q", got)
	}
}

func TestLoanedToIsNotPublic(t *testing.T) {
	b := newTestBackend(t)
	items, err := b.FindCollectionByNameOrId("items")
	if err != nil {
		t.Fatal(err)
	}
	record := core.NewRecord(items)
	record.Load(map[string]any{"name": "Abyss", "loaned_to": "Sam"})
	if err = b.Save(record); err != nil {
		t.Fatal(err)
	}

	got, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "Abyss") || strings.Contains(string(got), "loaned_to") {
		t.Errorf("public JSON = %s, want the name without loaned_to", got)
	}
}
