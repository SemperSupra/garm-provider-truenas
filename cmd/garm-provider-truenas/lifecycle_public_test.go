package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	commonExecution "github.com/cloudbase/garm-provider-common/execution/common"
)

const publicDiagnosticID = "0123456789abcdef0123456789abcdef"

func TestPublicDiagnosticCLICompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, version, command string
		badConfig              bool
	}{
		{name: "legacy", version: "", command: "GetVersion"},
		{name: "current", version: commonExecution.Version011, command: "GetSupportedInterfaceVersions"},
		{name: "configuration error", version: commonExecution.Version011, command: "GetSupportedInterfaceVersions", badConfig: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := writeMockConfig(t)
			if tc.badConfig {
				cfg = filepath.Join(t.TempDir(), "missing.json")
			}
			setBaseEnvironment(t, cfg)
			t.Setenv("GARM_INTERFACE_VERSION", tc.version)
			t.Setenv("GARM_COMMAND", tc.command)
			t.Setenv("GARM_PROVIDER_HEARTBEAT_MODE", "off")
			t.Setenv("GARM_PROVIDER_LIFECYCLE_LEVEL", "info")
			t.Setenv("GARM_DIAGNOSTIC_OPERATION_ID", publicDiagnosticID)
			t.Setenv("GARM_PROVIDER_DIAGNOSTICS", "0")
			var plainOut, plainErr bytes.Buffer
			plainCode := runCLI(context.Background(), &plainOut, &plainErr)
			if (plainCode != 0) != tc.badConfig {
				t.Fatalf("unexpected baseline exit %d: %s", plainCode, plainErr.String())
			}

			t.Setenv("GARM_PROVIDER_DIAGNOSTICS", "1")
			t.Setenv("GARM_DIAGNOSTIC_OPERATION_ID", "invalid")
			var invalidOut, invalidErr bytes.Buffer
			invalidCode := runCLI(context.Background(), &invalidOut, &invalidErr)
			if invalidCode != plainCode || invalidOut.String() != plainOut.String() || invalidErr.String() != plainErr.String() {
				t.Fatal("invalid diagnostic negotiation changed legacy output")
			}

			t.Setenv("GARM_DIAGNOSTIC_OPERATION_ID", publicDiagnosticID)
			var observedOut, observedErr bytes.Buffer
			observedCode := runCLI(context.Background(), &observedOut, &observedErr)
			if observedCode != plainCode || observedOut.String() != plainOut.String() {
				t.Fatal("diagnostics changed stdout or exit status")
			}
			want := "completed"
			if tc.badConfig {
				want = "failed"
			}
			var records []lifecycleRecord
			for _, line := range strings.Split(strings.TrimSpace(observedErr.String()), "\n") {
				var record lifecycleRecord
				if err := json.Unmarshal([]byte(line), &record); err != nil {
					t.Fatalf("expected JSON diagnostic: %v", err)
				}
				if record.Schema != "agent-dispatch.lifecycle-event/v1" || record.OperationID != publicDiagnosticID || record.ProducerSeq != uint64(len(records)+1) {
					t.Fatalf("unexpected diagnostic identity: %+v", record)
				}
				if _, err := time.Parse(time.RFC3339Nano, record.Timestamp); err != nil {
					t.Fatal(err)
				}
				records = append(records, record)
			}
			if len(records) < 2 || records[0].Event != "started" || records[len(records)-1].Event != want {
				t.Fatalf("unexpected diagnostic lifecycle: %+v", records)
			}
		})
	}
}

type publicDiagnosticSink chan lifecycleRecord

func (s publicDiagnosticSink) Write(p []byte) (int, error) {
	var record lifecycleRecord
	if err := json.Unmarshal(p, &record); err != nil {
		return 0, err
	}
	s <- record
	return len(p), nil
}

func TestPublicDiagnosticHeartbeat(t *testing.T) {
	sink := make(publicDiagnosticSink, 64)
	_, lifecycle := startProviderLifecycleMode(context.Background(), sink, publicDiagnosticID, 2, 10*time.Millisecond, "on")
	defer lifecycle.finish(0)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case record := <-sink:
			if record.Event == "heartbeat" {
				if record.OperationID != publicDiagnosticID {
					t.Fatal("heartbeat identity mismatch")
				}
				return
			}
		case <-deadline.C:
			t.Fatal("cooperative heartbeat not observed")
		}
	}
}

func TestPublicDiagnosticHeartbeatConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		level      int
		interval   time.Duration
		want       bool
	}{
		{name: "explicit off", mode: "off", level: 2, interval: time.Second},
		{name: "zero interval", mode: "on", level: 2},
		{name: "explicit on", mode: "on", level: 1, interval: time.Second, want: true},
		{name: "inherit", mode: "inherit", level: 2, interval: time.Second, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sink bytes.Buffer
			_, lifecycle := startProviderLifecycleMode(context.Background(), &sink, publicDiagnosticID, tc.level, tc.interval, tc.mode)
			defer lifecycle.finish(0)
			if lifecycle.heartbeatEnabled != tc.want {
				t.Fatalf("heartbeat enabled = %v, want %v", lifecycle.heartbeatEnabled, tc.want)
			}
		})
	}
}
