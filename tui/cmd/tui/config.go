package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const configVersion = 1

type userConfig struct {
	Version       int      `json:"version"`
	DefaultPreset string   `json:"default_preset"`
	Timezone      string   `json:"timezone"`
	Models        []string `json:"models"`
	SpanishOff    bool     `json:"spanish_off"`

	location *time.Location
}

func (c userConfig) displayLocation() *time.Location {
	if c.location == nil {
		return time.Local
	}
	return c.location
}

func userConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate pwk config: %w", err)
	}
	return filepath.Join(dir, "pwk", "config.json"), nil
}

func loadUserConfig() (userConfig, error) {
	path, err := userConfigPath()
	if err != nil {
		return userConfig{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return userConfig{}, nil
	}
	if err != nil {
		return userConfig{}, fmt.Errorf("read pwk config: %w", err)
	}

	return parseUserConfig(path, data)
}

func parseUserConfig(path string, data []byte) (userConfig, error) {
	var config userConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return userConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if config.Version != configVersion {
		return userConfig{}, fmt.Errorf("%s: expected config version %d, got %d (0 means missing or unset)", path, configVersion, config.Version)
	}
	switch config.DefaultPreset {
	case "", "bare", "basic":
	default:
		return userConfig{}, fmt.Errorf("%s: default_preset must be bare or basic, got %q", path, config.DefaultPreset)
	}
	if config.Timezone != "" {
		location, err := time.LoadLocation(config.Timezone)
		if err != nil {
			return userConfig{}, fmt.Errorf("%s: invalid timezone %q: %w", path, config.Timezone, err)
		}
		config.location = location
	}
	return config, nil
}

func initUserConfig() (string, error) {
	path, err := userConfigPath()
	if err != nil {
		return "", err
	}
	if err := fillUserConfig(path); err != nil {
		return "", err
	}
	return path, nil
}

func readUserConfigFields(path string) (map[string]json.RawMessage, error) {
	fields := make(map[string]json.RawMessage)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if fields == nil {
			return nil, fmt.Errorf("%s: expected a JSON object", path)
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return fields, nil
}

func fillUserConfig(path string) error {
	fields, err := readUserConfigFields(path)
	if err != nil {
		return err
	}
	defaults := map[string]any{
		"version":        configVersion,
		"default_preset": "bare",
		"timezone":       "Local",
		"models":         []string{},
	}
	changed := false
	for name, value := range defaults {
		if hasConfigField(fields, name) {
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		fields[name] = encoded
		changed = true
	}
	return saveUserConfigFields(path, fields, changed)
}

func saveSpanishPreference(off bool) error {
	path, err := userConfigPath()
	if err != nil {
		return err
	}
	fields, err := readUserConfigFields(path)
	if err != nil {
		return err
	}
	if !hasConfigField(fields, "version") {
		fields["version"], _ = json.Marshal(configVersion)
	}
	for key := range fields {
		if strings.EqualFold(key, "spanish_off") {
			delete(fields, key)
		}
	}
	fields["spanish_off"], _ = json.Marshal(off)
	return saveUserConfigFields(path, fields, true)
}

func saveUserConfigFields(path string, fields map[string]json.RawMessage, changed bool) error {
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if _, err := parseUserConfig(path, data); err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if err := writeUserConfig(path, append(data, '\n')); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func hasConfigField(fields map[string]json.RawMessage, name string) bool {
	// The config decoder also accepts case-insensitive field names.
	for key := range fields {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

func writeUserConfig(path string, data []byte) error {
	mode := os.FileMode(0600)
	if _, err := os.Lstat(path); err == nil {
		// Update the config itself rather than replacing a symlink to it.
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("config is not a regular file")
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	modeErr := file.Chmod(mode)
	if err := errors.Join(writeErr, modeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
