//go:build !unix

package durable

import (
	"errors"
	"os"
	"os/exec"
)

func moeShellPrepareProcess(*exec.Cmd) error {
	return errors.New("PWK's Bash backend requires a Unix host")
}

func moeShellKillProcess(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

func moeShellExitCode(state *os.ProcessState) int { return state.ExitCode() }
