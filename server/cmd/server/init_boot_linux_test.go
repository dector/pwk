package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVMHookPaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	tricky := `a'b $(echo bad) $HOME`
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, tricky))
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("DATABASE_PATH", tricky)
	t.Setenv("ENGINE_DATA_DIR", "")
	t.Setenv("PWK_PROVIDER_API_KEY", "not-in-hook")
	env, err := vmBootEnv()
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, tricky+".sh")
	if err := os.WriteFile(exe, []byte(`#!/bin/sh
printf '%s\n' "$1" "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$DATABASE_PATH" "$ENGINE_DATA_DIR"
`), 0700); err != nil {
		t.Fatal(err)
	}
	script := vmHook(exe, env)
	if strings.Contains(script, "not-in-hook") {
		t.Fatal("leaked key")
	}
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = "/"
	cmd.Env = []string{}
	out, err := cmd.CombinedOutput()
	want := strings.Join([]string{vmBootServeArg, dir, filepath.Join(dir, tricky), dir, filepath.Join(dir, tricky), filepath.Join(dir, "pwkd/.pwk/engine"), ""}, "\n")
	if err != nil || string(out) != want {
		t.Fatalf("hook: %v, got %q; want %q", err, out, want)
	}
}

func TestVMSharedLock(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	starts := 0
	start := func(string, *os.File) error { starts++; return nil }
	if err := withVMLock(func(string, *os.File) error { return withVMLock(start) }); err != nil {
		t.Fatal(err)
	}
	if starts != 0 {
		t.Fatal("duplicate start")
	}
	if err := withVMLock(start); err != nil || starts != 1 {
		t.Fatalf("lock not released: %v", err)
	}
}

func TestVMBootRegistration(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "boot.d")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "boot.version")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(marker, "1\n")
	if os.Geteuid() != 0 {
		if err := checkVMBootDir(dir); err == nil {
			t.Fatal("accepted non-root directory")
		}
		t.Skip("run under unshare -Ur to test root-owned registration")
	}
	if err := checkVMBootDir(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pwkd")
	for range 2 {
		if err := registerVMHook(path, "script"); err != nil {
			t.Fatal(err)
		}
	}
	if err := registerVMHook(path, "other!"); err == nil {
		t.Fatal("replaced unrelated hook")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "script" {
		t.Fatalf("hook changed: %q, %v", got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(marker, path); err != nil {
		t.Fatal(err)
	}
	if err := registerVMHook(path, "script"); err == nil {
		t.Fatal("accepted symlink")
	}
	write(marker, "1\n\n")
	if err := checkVMBootDir(dir); err == nil {
		t.Fatal("accepted malformed version")
	}
	write(marker, "1\n")
	if err := os.Chmod(dir, 0775); err != nil {
		t.Fatal(err)
	}
	if err := checkVMBootDir(dir); err == nil {
		t.Fatal("accepted writable directory")
	}
}
