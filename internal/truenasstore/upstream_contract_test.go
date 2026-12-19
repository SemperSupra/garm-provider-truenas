package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	tnclient "github.com/deevus/truenas-go/client"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

const ixAppsContractFixture = "testdata/truenas-25.04.1-apps-contract.json"

type ixAppsContract struct {
	SchemaVersion int    `json:"schema_version"`
	ProfileID     string `json:"profile_id"`
	Middleware    struct {
		Commit      string            `json:"commit"`
		SourceBlobs map[string]string `json:"source_blobs"`
	} `json:"middleware"`
	StateMapping []struct {
		TrueNAS  string `json:"truenas"`
		Provider string `json:"provider"`
	} `json:"state_mapping"`
	UnknownStateProvider string   `json:"unknown_state_provider"`
	ActiveWorkloadFields []string `json:"active_workload_fields"`
	ComposeTimeout       int      `json:"compose_action_timeout_seconds"`
	DeleteContract       struct {
		Method                           string `json:"method"`
		RemoveImages                     *bool  `json:"remove_images"`
		RemoveIXVolumes                  *bool  `json:"remove_ix_volumes"`
		ComposeDownRemovesComposeVolumes bool   `json:"truenas_compose_down_removes_compose_volumes"`
		IXVolumesRemovedOnlyWhenAsked    bool   `json:"ix_volume_datasets_removed_only_when_requested"`
	} `json:"delete_contract"`
}

func loadIXAppsContract(t *testing.T) ixAppsContract {
	t.Helper()
	data, err := os.ReadFile(ixAppsContractFixture)
	if err != nil {
		t.Fatal(err)
	}
	var contract ixAppsContract
	if err := json.Unmarshal(data, &contract); err != nil {
		t.Fatal(err)
	}
	if contract.SchemaVersion != 1 {
		t.Fatalf("unsupported fixture schema: %d", contract.SchemaVersion)
	}
	if contract.ProfileID != "truenas-scale-25.04.1-apps" {
		t.Fatalf("unexpected source profile: %q", contract.ProfileID)
	}
	if contract.Middleware.Commit != "74ab5a2d373be4097dece257d00e1086376333ba" {
		t.Fatalf("unexpected middleware source commit: %q", contract.Middleware.Commit)
	}
	return contract
}

func TestIXDerivedAppsStateContract(t *testing.T) {
	contract := loadIXAppsContract(t)
	for _, tc := range contract.StateMapping {
		if got := mapState(tc.TrueNAS); string(got) != tc.Provider {
			t.Fatalf("source-derived state mapping %q: got %q want %q", tc.TrueNAS, got, tc.Provider)
		}
	}
	if got := mapState("UPSTREAM-UNKNOWN-STATE"); string(got) != contract.UnknownStateProvider {
		t.Fatalf("unknown state must remain fail-closed: got %q want %q", got, contract.UnknownStateProvider)
	}

	wantFields := []string{"containers", "used_ports", "container_details", "volumes", "images", "networks"}
	if !reflect.DeepEqual(contract.ActiveWorkloadFields, wantFields) {
		t.Fatalf("upstream observed-workload fixture drifted: got %#v want %#v", contract.ActiveWorkloadFields, wantFields)
	}
	if contract.ComposeTimeout != 1200 {
		t.Fatalf("unexpected observed TrueNAS Compose timeout: %d", contract.ComposeTimeout)
	}
}

// Decode into fresh pointers so a missing key or null cannot satisfy a false pin.
func (c *ixAppsContract) matchesWithheldDeleteOptions() bool {
	d := &c.DeleteContract
	return d.RemoveImages != nil && *d.RemoveImages == withheldDeleteRemoveImages &&
		d.RemoveIXVolumes != nil && *d.RemoveIXVolumes == withheldDeleteRemoveIXVolumes
}

func TestIXDeleteOptionsRequireExplicitBooleans(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want bool
	}{
		{"explicit false", `{"remove_images":false,"remove_ix_volumes":false}`, true},
		{"missing images", `{"remove_ix_volumes":false}`, false},
		{"missing volumes", `{"remove_images":false}`, false},
		{"null images", `{"remove_images":null,"remove_ix_volumes":false}`, false},
		{"null volumes", `{"remove_images":false,"remove_ix_volumes":null}`, false},
		{"changed images", `{"remove_images":true,"remove_ix_volumes":false}`, false},
		{"changed volumes", `{"remove_images":false,"remove_ix_volumes":true}`, false},
		{"string images", `{"remove_images":"false","remove_ix_volumes":false}`, false},
		{"string volumes", `{"remove_images":false,"remove_ix_volumes":"false"}`, false},
		{"numeric images", `{"remove_images":0,"remove_ix_volumes":false}`, false},
		{"numeric volumes", `{"remove_images":false,"remove_ix_volumes":0}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var contract ixAppsContract
			err := json.Unmarshal([]byte(tc.data), &contract.DeleteContract)
			if got := err == nil && contract.matchesWithheldDeleteOptions(); got != tc.want {
				t.Fatalf("option match = %t, want %t (decode error: %v)", got, tc.want, err)
			}
		})
	}
}

func TestIXDerivedAppsDeleteContract(t *testing.T) {
	contract := loadIXAppsContract(t)
	called := false
	caller := &tnclient.MockClient{
		CallAndWaitFunc: func(_ context.Context, _ string, _ any) (json.RawMessage, error) {
			called = true
			return nil, nil
		},
	}
	store := New(nil, caller)
	if err := store.DeleteApp(context.Background(), "garm-controller-runner-1"); !errors.Is(err, provider.ErrRetirementWithheld) {
		t.Fatalf("expected fail-closed retirement, got %v", err)
	}
	if called {
		t.Fatalf("withheld retirement invoked %s", contract.DeleteContract.Method)
	}
	// Pin the withheld contract: fixture must match the code constants.
	// Re-pin both together before any positive delete path is enabled.
	if contract.DeleteContract.Method != withheldDeleteMethod || !contract.matchesWithheldDeleteOptions() {
		t.Fatalf("expected method=%q and explicit booleans remove_images=%t remove_ix_volumes=%t",
			withheldDeleteMethod, withheldDeleteRemoveImages, withheldDeleteRemoveIXVolumes)
	}
	if !contract.DeleteContract.ComposeDownRemovesComposeVolumes || !contract.DeleteContract.IXVolumesRemovedOnlyWhenAsked {
		t.Fatal("fixture must preserve the distinction between Compose-volume teardown and ixVolume dataset deletion")
	}

	// Provider StateStopping remains provider-side fail-closed protection even
	// though the 25.04.1 query-derived stable App state set does not include it.
	if provider.StateStopping != "STOPPING" {
		t.Fatalf("unexpected provider stopping sentinel: %q", provider.StateStopping)
	}
}
