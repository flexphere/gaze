package main

import "testing"

func TestResolveRendererType(t *testing.T) {
	tests := []struct {
		name     string
		flag     string
		env      map[string]string
		expected string
	}{
		{"flag wins over Paseo", "kitty", map[string]string{"PASEO_TERMINAL_ID": "abc"}, "kitty"},
		{"Paseo terminal", "", map[string]string{"PASEO_TERMINAL_ID": "abc"}, "xterm"},
		{"tmux inside Paseo terminal", "", map[string]string{"PASEO_TERMINAL_ID": "abc", "TMUX": "/tmp/tmux"}, "kitty"},
		{"other terminal", "", map[string]string{}, "kitty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveRendererType(tt.flag, func(k string) string { return tt.env[k] })
			if got != tt.expected {
				t.Errorf("resolveRendererType() = %q, want %q", got, tt.expected)
			}
		})
	}
}
