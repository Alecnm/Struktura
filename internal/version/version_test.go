package version

import (
	"strings"
	"testing"
)

func TestInfoString(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want string
	}{
		{
			name: "full metadata",
			info: Info{Version: "v1.2.3", Commit: "abc123", Date: "2026-12-26T00:00:00Z"},
			want: "struktura v1.2.3 (commit abc123, built 2026-12-26T00:00:00Z)",
		},
		{
			name: "empty metadata falls back",
			info: Info{},
			want: "struktura dev (commit unknown, built unknown)",
		},
		{
			name: "whitespace metadata falls back",
			info: Info{Version: "  ", Commit: "\t", Date: " "},
			want: "struktura dev (commit unknown, built unknown)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.info.String(); got != tt.want {
				t.Fatalf("Info.String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCurrentReturnsNonEmptyFields(t *testing.T) {
	info := Current()
	if strings.TrimSpace(info.Version) == "" {
		t.Fatal("Current().Version is empty")
	}
	if strings.TrimSpace(info.Commit) == "" {
		t.Fatal("Current().Commit is empty")
	}
	if strings.TrimSpace(info.Date) == "" {
		t.Fatal("Current().Date is empty")
	}
	if !strings.HasPrefix(String(), "struktura ") {
		t.Fatalf("String() = %q, want struktura prefix", String())
	}
}
