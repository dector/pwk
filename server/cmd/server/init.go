package main

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/term"
)

func runInit(args []string) error {
	withSystemd := len(args) == 1 && args[0] == "--systemd"
	withBoot := len(args) == 1 && args[0] == "--boot"
	if len(args) != 0 && !withSystemd && !withBoot {
		return errors.New("usage: pwkd +init [--systemd | --boot]")
	}
	if withSystemd && runtime.GOOS != "linux" {
		return errors.New("--systemd is only supported on Linux")
	}
	path, err := providerConfigPath()
	if err != nil {
		return err
	}
	saved, err := readProviderSettings(path)
	if err != nil {
		return err
	}
	settings, _, err := resolveProviderSettings(saved)
	if err != nil {
		return err
	}
	if err := promptForProviderSettings(&settings); err != nil {
		return err
	}
	if err := saveProviderSettings(path, settings); err != nil {
		return err
	}
	fmt.Printf("Saved provider settings to %s\n", path)
	if withSystemd {
		return installUserService()
	}
	if withBoot {
		return installBootService()
	}
	return startSmolVMIfDetected()
}

const vmBootServeArg = "+vm-serve"
const smolVMServeArg = "+smolvm-serve"

func serviceStateDir() (string, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, "pwkd"), nil
}

func promptForProviderSettings(settings *providerSettings) error {
	fd := int(os.Stdin.Fd())
	if (settings.baseURL == "" || settings.apiKey == nil) && !term.IsTerminal(fd) {
		return errors.New("missing provider settings: run +init in a terminal or set PWK_PROVIDER_BASE_URL and PWK_PROVIDER_API_KEY (empty for no authentication)")
	}
	if settings.baseURL == "" {
		fmt.Fprintf(os.Stderr, "Provider base URL [%s]: ", defaultProviderURL)
		value, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return fmt.Errorf("read provider base URL: %w", err)
		}
		settings.baseURL = strings.TrimSpace(value)
		if settings.baseURL == "" {
			settings.baseURL = defaultProviderURL
		}
	}
	baseURL, err := url.Parse(settings.baseURL)
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Hostname() == "" || baseURL.User != nil {
		return errors.New("provider base URL must be an HTTP(S) URL without embedded credentials")
	}
	if settings.apiKey == nil {
		fmt.Fprint(os.Stderr, "Provider API key (Enter for none): ")
		secret, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return fmt.Errorf("read provider API key: %w", err)
		}
		value := string(secret)
		settings.apiKey = &value
	}
	return nil
}
