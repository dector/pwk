package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const serviceName = "pwkd.service"

func installUserService() error {
	systemctl, err := exec.LookPath("systemctl")
	if err != nil {
		return errors.New("systemctl not found; provider settings were saved without installing a service")
	}
	configHome, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	stateDir := filepath.Join(dataHome, "pwkd")
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	for _, path := range []string{configHome, stateDir, executable} {
		if !filepath.IsAbs(path) || strings.ContainsFunc(path, unicode.IsControl) {
			return errors.New("systemd requires absolute executable, config, and data paths without control characters")
		}
	}
	if strings.TrimSpace(stateDir) != stateDir {
		return errors.New("systemd data path must not end with whitespace")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	unit := fmt.Sprintf(`[Unit]
Description=PWK server

[Service]
Type=exec
ExecStart=%s
WorkingDirectory=%s
Environment=%s
Environment=DATABASE_PATH=pwk.db
Environment=ENGINE_DATA_DIR=.pwk/engine
Restart=on-failure

[Install]
WantedBy=default.target
`, unitQuoted(":"+executable), escapeSpecifiers(stateDir), unitQuoted("XDG_CONFIG_HOME="+configHome))
	path := filepath.Join(configHome, "systemd", "user", serviceName)
	if err := writePrivateFile(path, []byte(unit), false); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != int64(len(unit)) {
			return fmt.Errorf("refusing to replace existing unit %s", path)
		}
		existing, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(existing, []byte(unit)) {
			return fmt.Errorf("refusing to replace existing unit %s", path)
		}
	}
	for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", "--now", serviceName}} {
		cmd := exec.Command(systemctl, args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
		}
	}
	fmt.Printf("Enabled and started %s (data: %s)\n", serviceName, stateDir)
	warnAboutLingering()
	return nil
}

func warnAboutLingering() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "loginctl", "show-user", strconv.Itoa(os.Getuid()), "-p", "Linger", "--value").Output()
	if err == nil && strings.TrimSpace(string(output)) == "yes" {
		return
	}
	if err == nil && strings.TrimSpace(string(output)) == "no" {
		fmt.Fprintln(os.Stderr, "Warning: lingering is off. pwkd may stop after logout and won't start at boot before you log in.")
	} else {
		fmt.Fprintln(os.Stderr, "Warning: could not check lingering. Without it, pwkd may stop after logout and won't start at boot before you log in.")
	}
	fmt.Fprintln(os.Stderr, `To enable lingering: sudo loginctl enable-linger "$(id -un)"`)
}

func escapeSpecifiers(value string) string {
	return strings.ReplaceAll(value, "%", "%%")
}

func unitQuoted(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(escapeSpecifiers(value)) + `"`
}
