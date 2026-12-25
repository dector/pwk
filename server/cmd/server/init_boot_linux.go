package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func installBootService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if exec.CommandContext(ctx, "systemctl", "--user", "show").Run() == nil {
		return installUserService()
	}
	const dir = "/etc/vm/boot.d"
	if err := checkVMBootDir(dir); err != nil {
		return fmt.Errorf("no working systemd user manager or usable vm boot hooks v1 (plain SmolVM does not provide them): %w", err)
	}
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		return errors.New("vm boot hooks run as root; only guest root can register pwkd for itself. Use plain +init for the current user")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	// The hook will execute this path as root on every cold start.
	for path := executable; path != "/"; path = filepath.Dir(path) {
		if _, err := checkBootPath(path, path != executable); err != nil {
			return err
		}
	}
	env, err := vmBootEnv()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "pwkd")
	if err := registerVMHook(path, vmHook(executable, env)); err != nil {
		return err
	}
	fmt.Printf("Enabled pwkd at boot via %s\n", path)
	return startSmolVMBackground(env)
}

func checkBootPath(path string, directory bool) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	mode := info.Mode()
	validType := mode.IsRegular()
	if directory {
		validType = info.IsDir() && mode.Perm()&0500 == 0500
	}
	const unsafe = 0022 | os.ModeSetuid | os.ModeSetgid | os.ModeSticky
	if !validType || info.Sys().(*syscall.Stat_t).Uid != 0 || mode&unsafe != 0 {
		return nil, fmt.Errorf("unsafe boot path %s: require root ownership, no links, special bits or group/other writes", path)
	}
	return info, nil
}

func checkVMBootDir(dir string) error {
	base := filepath.Dir(dir)
	marker := filepath.Join(base, "boot.version")
	for _, path := range []string{base, dir, marker} {
		if _, err := checkBootPath(path, path != marker); err != nil {
			return err
		}
	}
	version, err := os.ReadFile(marker)
	if err != nil {
		return err
	}
	if string(version) != "1\n" {
		return fmt.Errorf("expected version 1 in %s", marker)
	}
	return nil
}

func vmBootEnv() ([]string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	state, err := serviceStateDir()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(config) || !filepath.IsAbs(state) {
		return nil, errors.New("VM boot requires absolute config and data directories")
	}
	env := []string{"XDG_CONFIG_HOME=" + config, "XDG_DATA_HOME=" + filepath.Dir(state)}
	if home := os.Getenv("HOME"); home != "" {
		env = append(env, "HOME="+home)
	}
	for _, v := range []struct{ key, fallback string }{{"DATABASE_PATH", "pwk.db"}, {"ENGINE_DATA_DIR", ".pwk/engine"}} {
		path := os.Getenv(v.key)
		if path == "" {
			path = filepath.Join(state, v.fallback)
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		env = append(env, v.key+"="+path)
	}
	return env, nil
}

func vmHook(executable string, env []string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	for _, v := range env {
		fmt.Fprintf(&script, "export %s\n", quote(v))
	}
	fmt.Fprintf(&script, "exec %s %s\n", quote(executable), vmBootServeArg)
	return script.String()
}

func registerVMHook(path, script string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".pwkd-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(script)
	if err := errors.Join(writeErr, file.Chmod(0700), file.Close()); err != nil {
		return err
	}
	// Publish atomically without replacing a hook installed concurrently.
	if err := os.Link(file.Name(), path); !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := checkBootPath(path, false)
	if err != nil {
		return err
	}
	if info.Mode().Perm() == 0700 && info.Size() == int64(len(script)) {
		existing, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(existing) == script {
			return nil
		}
	}
	return fmt.Errorf("refusing to replace existing hook %s; inspect and remove it before changing registration", path)
}
