package main

import "testing"

func TestTrayTooltip(t *testing.T) {
	tests := []struct {
		version string
		want    string
	}{
		{version: "v0.4.0", want: "TriageDeck v0.4.0"},
		{version: "0.4.0", want: "TriageDeck v0.4.0"},
		{version: "dev", want: "TriageDeck (dev)"},
		{version: "", want: "TriageDeck (dev)"},
	}
	for _, tt := range tests {
		if got := trayTooltip(tt.version); got != tt.want {
			t.Errorf("trayTooltip(%q) = %q; want %q", tt.version, got, tt.want)
		}
	}
}
