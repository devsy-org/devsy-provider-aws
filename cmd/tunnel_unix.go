//go:build !windows

package cmd

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// The AWS CLI runs session-manager-plugin as a child, so the tunnel is signalled as a process group.
func setTunnelProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// SIGINT makes session-manager-plugin terminate its SSM session and exit; the AWS CLI ignores
// SIGINT and exits once the plugin has. SIGKILL then clears anything that is still running.
func stopTunnel(cmd *exec.Cmd, exited <-chan struct{}, timeout time.Duration) error {
	interruptErr := signalProcessGroup(cmd, syscall.SIGINT)
	if interruptErr == nil {
		select {
		case <-exited:
		case <-time.After(timeout):
		}
	}
	return errors.Join(interruptErr, signalProcessGroup(cmd, syscall.SIGKILL))
}

func signalProcessGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	err := syscall.Kill(-cmd.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
