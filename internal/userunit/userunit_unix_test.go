//go:build linux || darwin

package userunit

import (
	"path/filepath"
	"testing"
)

func TestConfigHomeIsXDGConfigHomeOrDotConfig(t *testing.T) {
	for _, test := range []struct {
		name        string
		environment map[string]string
		want        string
		shouldFail  bool
	}{
		{"XDG_CONFIG_HOME", map[string]string{"XDG_CONFIG_HOME": "/srv/config", "HOME": "/home/goblin"}, "/srv/config", false},
		{"a relative XDG_CONFIG_HOME is ignored", map[string]string{"XDG_CONFIG_HOME": "config", "HOME": "/home/goblin"}, "/home/goblin/.config", false},
		{"HOME alone", map[string]string{"HOME": "/home/goblin"}, "/home/goblin/.config", false},
		{"neither", map[string]string{}, "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			got, err := ConfigHome(func(name string) string { return test.environment[name] })

			// Assert
			if test.shouldFail {
				if err == nil {
					t.Fatalf("ConfigHome = %q, want a refusal", got)
				}
				return
			}
			if err != nil || filepath.ToSlash(got) != test.want {
				t.Fatalf("ConfigHome = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}
