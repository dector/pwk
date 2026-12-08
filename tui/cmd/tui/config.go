package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const configVersion = 1

type userConfig struct {
	Version       int    `json:"version"`
	DefaultPreset string `json:"default_preset"`
}

func loadUserConfig() (userConfig, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return userConfig{}, fmt.Errorf("locate pwk config: %w", err)
	}
	path := filepath.Join(dir, "pwk", "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return userConfig{}, nil
	}
	if err != nil {
		return userConfig{}, fmt.Errorf("read pwk config: %w", err)
	}

	var config userConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return userConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if config.Version != configVersion {
		return userConfig{}, fmt.Errorf("%s: expected config version %d, got %d (0 means missing or unset)", path, configVersion, config.Version)
	}
	switch config.DefaultPreset {
	case "", "bare", "basic":
		return config, nil
	default:
		return userConfig{}, fmt.Errorf("%s: default_preset must be bare or basic, got %q", path, config.DefaultPreset)
	}
}
