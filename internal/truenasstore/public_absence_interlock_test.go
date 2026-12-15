package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	truenas "github.com/deevus/truenas-go"
	tnclient "github.com/deevus/truenas-go/client"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestPublicSDKEmptyIsUnverifiedAbsence(t *testing.T) {
	calls := 0
	c := &tnclient.MockClient{
		CallFunc: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
			if method != "app.query" {
				t.Fatalf("unexpected RPC %s", method)
			}
			return json.RawMessage("[]"), nil
		},
		CallAndWaitFunc: func(context.Context, string, any) (json.RawMessage, error) {
			calls++
			return nil, errors.New("fixture blocks effect")
		},
	}
	store := newSDKStore(c, truenas.Version{})
	manager, err := provider.NewManager(store, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Run("point-read", func(t *testing.T) {
		_, err := store.GetApp(ctx, "garm-fixture-runner")
		if err == nil || errors.Is(err, provider.ErrNotFound) {
			t.Fatalf("unverified absence: %v", err)
		}
	})
	t.Run("delete", func(t *testing.T) {
		if err := manager.Delete(ctx, "garm-fixture-runner"); err == nil {
			t.Fatal("unverified deletion reported successful")
		}
	})
	t.Run("remove-all", func(t *testing.T) {
		if err := manager.RemoveAll(ctx); err == nil {
			t.Fatal("unverified empty inventory reported successful")
		}
	})
	t.Run("create", func(t *testing.T) {
		_, err := manager.Create(ctx, provider.Bootstrap{
			Name: "runner", OSType: "linux", Arch: "amd64", Flavor: provider.FlavorLinuxGeneral,
			PoolID: "fixture", CallbackURL: "https://callback.invalid", MetadataURL: "https://metadata.invalid", Token: "fixture",
		})
		if err == nil || calls != 0 {
			t.Fatalf("unverified absence reached effect: calls=%d err=%v", calls, err)
		}
	})
}
