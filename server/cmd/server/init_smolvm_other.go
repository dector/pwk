//go:build !linux

package main

import "errors"

func startSmolVMIfDetected() error { return nil }

func runSmolVMBackground() error {
	return errors.New("smolvm background startup is only supported on Linux")
}
