package cmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/devsy-org/devsy-provider-aws/pkg/aws"
	"github.com/devsy-org/devsy/pkg/log"
	"go.uber.org/zap/zapcore"
)

func TestSessionManagerTunnelFailureHint(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fakeAWS string
		wantErr string
	}{
		{"process start failure", "", "start tunnel"},
		{"port timeout", "#!/bin/sh\nexec /bin/sleep 30\n", "tunnel port not ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.fakeAWS != "" && runtime.GOOS == "windows" {
				t.Skip("fake aws CLI is a shell script")
			}
			assertSSMUnreachableHint(t, tc.fakeAWS, tc.wantErr)
		})
	}
}

// assertSSMUnreachableHint runs a Session Manager connect against a fake aws
// CLI on PATH (none when script is empty) and checks the failure diagnostic.
func assertSSMUnreachableHint(t *testing.T, script, wantErr string) {
	t.Helper()
	installFakeAWS(t, script)
	logs := log.InitTestObserved(t, zapcore.DebugLevel)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	strategy := &SessionManagerStrategy{}
	defer func() { _ = strategy.Close() }()
	_, err := strategy.Connect(ctx, &aws.Machine{InstanceID: "i-123"}, nil)
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("connect error = %v, want %q", err, wantErr)
	}

	entries := logs.All()
	if len(entries) != 1 || entries[0].Message != "AWS operation failed" {
		t.Fatalf("unexpected diagnostics: %#v", entries)
	}
	attrs := entries[0].ContextMap()
	for key, want := range map[string]string{
		"aws_step":    "ssm.start_session",
		"instance_id": "i-123",
		"error_code":  aws.ErrorCodeSSMUnreachable,
		"remediation": aws.RemediationSSMUnreachable,
	} {
		if attrs[key] != want {
			t.Errorf("%s = %v, want %s", key, attrs[key], want)
		}
	}
}

func installFakeAWS(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if script != "" {
		//nolint:gosec // test fake must be executable
		err := os.WriteFile(filepath.Join(bin, "aws"), []byte(script), 0o700)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}
