package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	truenas "github.com/deevus/truenas-go"
	tnclient "github.com/deevus/truenas-go/client"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestPublicSDKWireIntegrity(t *testing.T) {
	spec := fixedSpec()
	compose, err := composeConfig(spec)
	if err != nil {
		t.Fatal(err)
	}
	row, err := json.Marshal(map[string]any{"name": spec.Name, "state": "STOPPED", "config": json.RawMessage(compose)})
	if err != nil {
		t.Fatal(err)
	}
	valid := string(row)
	duplicate := strings.Replace(valid, "\"state\":\"STOPPED\"", "\"state\":\"RUNNING\",\"state\":\"STOPPED\"", 1)
	alias := strings.Replace(valid, "\"state\":\"STOPPED\"", "\"STATE\":\"RUNNING\",\"state\":\"STOPPED\"", 1)
	if duplicate == valid || alias == valid {
		t.Fatal("fixture did not mutate")
	}
	for _, tc := range []struct {
		name, response string
		wantError      bool
	}{
		{"single", "[" + valid + "]", false},
		{"multiple", "[" + valid + "," + valid + "]", true},
		{"duplicate-key", "[" + duplicate + "]", true},
		{"case-alias", "[" + alias + "]", true},
		{"null", "null", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &tnclient.MockClient{
				CallFunc: func(_ context.Context, method string, params any) (json.RawMessage, error) {
					if method != "app.query" || params == nil {
						t.Fatalf("unexpected call: %s", method)
					}
					return json.RawMessage(tc.response), nil
				},
			}
			got, err := newSDKStore(c, truenas.Version{}).GetApp(context.Background(), spec.Name)
			if tc.wantError {
				if !errors.Is(err, provider.ErrManagedDrift) {
					t.Fatalf("expected managed drift, got %v", err)
				}
			} else if err != nil || got.Spec.Name != spec.Name {
				t.Fatalf("valid record rejected: %v", err)
			}
		})
	}
}
