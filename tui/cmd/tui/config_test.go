package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultPresetOverride(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("HOME", configHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("APPDATA", configHome)
	t.Setenv("SERVER_URL", "http://127.0.0.1:10790")
	path, err := userConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"default_preset":"basic"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ override, want string }{{"bare", "bare"}, {"", "basic"}} {
		t.Setenv("PWK_DEFAULT_PRESET", tc.override)
		_, config, _, err := loadClientConfig()
		if err != nil || config.DefaultPreset != tc.want {
			t.Fatalf("override %q: preset = %q, err = %v", tc.override, config.DefaultPreset, err)
		}
	}
	t.Setenv("PWK_DEFAULT_PRESET", "unknown")
	if _, _, _, err := loadClientConfig(); err == nil {
		t.Fatal("accepted an invalid preset override")
	}
}
