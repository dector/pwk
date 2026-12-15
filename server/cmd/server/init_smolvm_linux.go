package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func startSmolVMIfDetected() error {
	if !isSmolVM() {
		return nil
	}
	if err := startSmolVMBackground(); err != nil {
		return fmt.Errorf("start pwkd in smolvm: %w", err)
	}
	return nil
}

func isSmolVM() bool {
	// Image-based machines use the smolvm agent as the container's init.
	cmdline, _ := os.ReadFile("/proc/1/cmdline")
	if strings.HasPrefix(string(cmdline), "/run/smolvm/init\x00container-init\x00") {
		return true
	}
	// In a bare guest, libkrun is PID 1 and launches the smolvm agent as init.
	comm, _ := os.ReadFile("/proc/1/comm")
	if strings.TrimSpace(string(comm)) != "memfd:init.krun" {
		return false
	}
	init, _ := os.Readlink("/sbin/init")
	return init == "/usr/local/bin/smolvm-agent"
}

// The child inherits the lock so it lasts exactly as long as the server does.
const smolVMLockFD = 3

func startSmolVMBackground() error {
	stateDir, err := serviceStateDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(stateDir, "pwkd.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	logPath := filepath.Join(stateDir, "pwkd.log")
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			fmt.Printf("pwkd is already running in the background (log: %s)\n", logPath)
			return nil
		}
		return err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(executable, smolVMServeArg)
	cmd.Env = os.Environ()
	// Keep the caller's working directory so relative overrides still work.
	if os.Getenv("DATABASE_PATH") == "" {
		cmd.Env = append(cmd.Env, "DATABASE_PATH="+filepath.Join(stateDir, "pwk.db"))
	}
	if os.Getenv("ENGINE_DATA_DIR") == "" {
		cmd.Env = append(cmd.Env, "ENGINE_DATA_DIR="+filepath.Join(stateDir, ".pwk", "engine"))
	}
	cmd.Stdout, cmd.Stderr = log, log
	cmd.ExtraFiles = []*os.File{lock}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	fmt.Printf("Launched pwkd in the background for this VM boot (PID %d, log: %s). Autostart is not configured.\n", pid, logPath)
	return nil
}

func runSmolVMBackground() error {
	lock := os.NewFile(smolVMLockFD, "pwkd.lock")
	if _, err := lock.Stat(); err != nil {
		return fmt.Errorf("missing background server lock: %w", err)
	}
	syscall.CloseOnExec(smolVMLockFD)
	defer lock.Close()
	return run()
}
