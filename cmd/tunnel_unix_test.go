//go:build !windows

package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The test binary doubles as a fake `aws` CLI and session-manager-plugin, selected by these variables.
const (
	fakeAWSRoleEnv    = "DEVSY_PROVIDER_AWS_TEST_FAKE_ROLE"
	fakePluginModeEnv = "DEVSY_PROVIDER_AWS_TEST_PLUGIN_MODE"
	fakePluginPIDEnv  = "DEVSY_PROVIDER_AWS_TEST_PLUGIN_PID_FILE"

	pluginExitsOnInterrupt  = "plugin"
	pluginIgnoresInterrupts = "stubborn-plugin"
)

func TestMain(m *testing.M) {
	switch os.Getenv(fakeAWSRoleEnv) {
	case "cli":
		os.Exit(runFakeAWSCLI())
	case pluginExitsOnInterrupt, pluginIgnoresInterrupts:
		os.Exit(runFakePlugin())
	}
	os.Exit(m.Run())
}

func TestTunnelManagerCloseStopsPlugin(t *testing.T) {
	pidFile := installFakeAWS(t, pluginExitsOnInterrupt)
	tunnel := startFakeTunnel(t, 30*time.Second)
	pluginPID := readPluginPID(t, pidFile)

	started := time.Now()
	require.NoError(t, tunnel.Close())

	assert.Less(
		t,
		time.Since(started),
		5*time.Second,
		"plugin should exit on SIGINT, not the timeout",
	)
	assertStopped(t, tunnel, pluginPID)
}

func TestTunnelManagerCloseKillsPluginThatIgnoresInterrupt(t *testing.T) {
	pidFile := installFakeAWS(t, pluginIgnoresInterrupts)
	tunnel := startFakeTunnel(t, 200*time.Millisecond)
	pluginPID := readPluginPID(t, pidFile)

	require.NoError(t, tunnel.Close())

	assertStopped(t, tunnel, pluginPID)
}

func TestTunnelManagerCloseIsIdempotent(t *testing.T) {
	installFakeAWS(t, pluginExitsOnInterrupt)
	tunnel := startFakeTunnel(t, 30*time.Second)

	require.NoError(t, tunnel.Close())
	require.NoError(t, tunnel.Close())
}

func installFakeAWS(t *testing.T, pluginMode string) string {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, os.Symlink(self, filepath.Join(dir, "aws")))
	pidFile := filepath.Join(dir, "plugin.pid")

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(fakeAWSRoleEnv, "cli")
	t.Setenv(fakePluginModeEnv, pluginMode)
	t.Setenv(fakePluginPIDEnv, pidFile)
	return pidFile
}

func startFakeTunnel(t *testing.T, stopTimeout time.Duration) *TunnelManager {
	t.Helper()
	port, err := findAvailablePort()
	require.NoError(t, err)

	tunnel := &TunnelManager{port: port, stopTimeout: stopTimeout}
	require.NoError(t, tunnel.Start(context.Background(), []string{strconv.Itoa(port)}))
	t.Cleanup(func() { _ = signalProcessGroup(tunnel.cmd, syscall.SIGKILL) })
	return tunnel
}

func readPluginPID(t *testing.T, pidFile string) int {
	t.Helper()
	data, err := os.ReadFile(pidFile) //nolint:gosec // test-owned temp file
	require.NoError(t, err)
	pid, err := strconv.Atoi(string(data))
	require.NoError(t, err)
	return pid
}

func assertStopped(t *testing.T, tunnel *TunnelManager, pluginPID int) {
	t.Helper()
	assert.Eventually(t, func() bool {
		return errors.Is(syscall.Kill(pluginPID, 0), syscall.ESRCH)
	}, 5*time.Second, 20*time.Millisecond, "session-manager-plugin is still running")

	listener, err := net.Listen("tcp", tunnel.Address())
	require.NoError(t, err, "tunnel port is still held")
	_ = listener.Close()
}

func runFakeAWSCLI() int {
	signal.Ignore(os.Interrupt)

	self, err := os.Executable()
	if err != nil {
		return 1
	}
	//nolint:gosec // test helper re-executes its own binary
	plugin := exec.Command(self, os.Args[1:]...)
	plugin.Env = append(os.Environ(), fakeAWSRoleEnv+"="+os.Getenv(fakePluginModeEnv))
	if err := plugin.Run(); err != nil {
		return 1
	}
	return 0
}

func runFakePlugin() int {
	interrupts := make(chan os.Signal, 1)
	if os.Getenv(fakeAWSRoleEnv) == pluginIgnoresInterrupts {
		signal.Ignore(os.Interrupt)
	} else {
		signal.Notify(interrupts, os.Interrupt)
	}

	pid := fmt.Appendf(nil, "%d", os.Getpid())
	//nolint:gosec // path is a temp file set by the parent test
	if err := os.WriteFile(os.Getenv(fakePluginPIDEnv), pid, 0o600); err != nil {
		return 1
	}

	listener, err := net.Listen("tcp", "127.0.0.1:"+os.Args[len(os.Args)-1])
	if err != nil {
		return 1
	}
	defer func() { _ = listener.Close() }()
	go acceptAndDiscard(listener)

	<-interrupts
	return 0
}

func acceptAndDiscard(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
	}
}
