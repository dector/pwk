package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/dector/kdly"
	"github.com/dector/kdly/pkg/parser"
	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/joho/godotenv"
)

const (
	defaultProviderURL = "http://127.0.0.1:23162/v1"
	maxProviderConfig  = 64 << 10
)

type providerSettings struct {
	baseURL string
	apiKey  *string // nil is missing; an empty string explicitly disables auth.
}

func providerConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pwkd", "pwkd.kdl"), nil
}

func loadProviderConfig() (durable.ProviderConfig, error) {
	var saved providerSettings
	if path, err := providerConfigPath(); err == nil {
		saved, err = readProviderSettings(path)
		if err != nil {
			return durable.ProviderConfig{}, err
		}
	}
	settings, model, err := resolveProviderSettings(saved)
	if err != nil {
		return durable.ProviderConfig{}, err
	}
	config := durable.ProviderConfig{BaseURL: settings.baseURL, Model: model}
	if config.BaseURL == "" {
		config.BaseURL = defaultProviderURL
	}
	if settings.apiKey != nil {
		config.APIKey = *settings.apiKey
	}
	return config, nil
}

func resolveProviderSettings(saved providerSettings) (providerSettings, string, error) {
	var dotenv map[string]string
	if path := os.Getenv("PWK_MOEJS_ENV_FILE"); path != "" {
		var err error
		dotenv, err = godotenv.Read(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			// Parse errors can include the secret itself.
			return providerSettings{}, "", errors.New("could not read provider settings from PWK_MOEJS_ENV_FILE")
		}
	}
	lookup := func(key string) (string, bool) {
		if value, ok := os.LookupEnv(key); ok {
			return value, true
		}
		value, ok := dotenv[key]
		return value, ok
	}
	if value, ok := lookup("PWK_PROVIDER_BASE_URL"); ok {
		saved.baseURL = strings.TrimSpace(value)
	}
	if value, ok := lookup("PWK_PROVIDER_API_KEY"); ok {
		saved.apiKey = &value
	}
	model, _ := lookup("PWK_MODEL")
	return saved, model, nil
}

func readProviderSettings(path string) (providerSettings, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return providerSettings{}, nil
	}
	if err != nil {
		return providerSettings{}, err
	}
	if !info.Mode().IsRegular() {
		return providerSettings{}, fmt.Errorf("%s: expected a regular config file", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return providerSettings{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxProviderConfig+1))
	if err != nil {
		return providerSettings{}, err
	}
	settings, err := parseProviderSettings(data)
	if err != nil {
		return providerSettings{}, fmt.Errorf("%s: %w", path, err)
	}
	return settings, nil
}

func parseProviderSettings(data []byte) (providerSettings, error) {
	var settings providerSettings
	if len(data) > maxProviderConfig || !utf8.Valid(data) {
		return settings, errors.New("expected a UTF-8 config file at most 64 KiB")
	}
	parsed, err := kdly.NewParser().WithNoComments().WithNoTypeAnnotations().WithAllowDuplicateProperties().Parse(string(data))
	if err != nil {
		return settings, errors.New("invalid KDL syntax")
	}
	if len(parsed.Nodes) == 0 {
		return settings, nil
	}
	provider := parsed.Nodes[0]
	if len(parsed.Nodes) != 1 || provider.Name != "provider" || len(provider.Arguments) != 0 || len(provider.Properties) != 0 {
		return settings, errors.New("expected a single provider block")
	}
	hasURL := false
	for _, node := range provider.Children {
		switch node.Name {
		case "base-url":
			if hasURL || len(node.Arguments) != 1 || len(node.Properties) != 0 || len(node.Children) != 0 || node.Arguments[0].Type != kdly.ValueTypeString {
				return settings, errors.New("expected one base-url string")
			}
			hasURL = true
			settings.baseURL = strings.TrimSpace(node.Arguments[0].Value)
		case "api":
			if settings.apiKey != nil || len(node.Arguments) != 0 || len(node.Properties) != 1 || len(node.Children) != 0 || node.Properties[0].Key != "key" || node.Properties[0].Value.Type != kdly.ValueTypeString {
				return settings, errors.New("expected one api node with a string key property")
			}
			value := node.Properties[0].Value.Value
			settings.apiKey = &value
		default:
			return settings, errors.New("unexpected setting in provider block")
		}
	}
	return settings, nil
}

func saveProviderSettings(path string, settings providerSettings) error {
	doc := &kdly.Document{Document: &parser.Document{Nodes: []kdly.Node{
		{Name: "provider", Children: []kdly.Node{
			{Name: "base-url", Arguments: []kdly.Value{{Type: kdly.ValueTypeString, Value: settings.baseURL}}},
			{Name: "api", Properties: []kdly.Property{{Key: "key", Value: kdly.Value{Type: kdly.ValueTypeString, Value: *settings.apiKey}}}},
		}},
	}}}
	data := []byte(kdly.ToKDL(doc) + "\n")
	// Check that the serializer round-trips the values without exposing a key in errors.
	roundTrip, err := parseProviderSettings(data)
	if err != nil || roundTrip.baseURL != settings.baseURL || roundTrip.apiKey == nil || *roundTrip.apiKey != *settings.apiKey {
		return errors.New("provider settings could not be encoded as KDL")
	}
	return writePrivateFile(path, data, true)
}

func writePrivateFile(path string, data []byte, replace bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".pwkd-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	if replace {
		return os.Rename(file.Name(), path)
	}
	return os.Link(file.Name(), path)
}
