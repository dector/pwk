//go:build !linux

package main

import "errors"

func startSmolVMIfDetected() error { return nil }

func runSmolVMBackground() error {
	return errors.New("smolvm background startup is only supported on Linux")
}

func installBootService() error { return errors.New("--boot is only supported on Linux") }
func runVMBoot() error          { return errors.New("VM boot hooks are only supported on Linux") }
