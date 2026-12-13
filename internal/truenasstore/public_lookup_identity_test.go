package truenasstore

import (
	"context"
	"errors"
	"testing"

	truenas "github.com/deevus/truenas-go"
	tnclient "github.com/deevus/truenas-go/client"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestPublicGetRejectsWrongNativeReadbackIdentity(t *testing.T) {
	spec := fixedSpec()
	compose, err := composeConfig(spec)
	if err != nil {
		t.Fatal(err)
	}
	apps := &truenas.MockAppService{
		GetAppWithConfigFunc: func(context.Context, string) (*truenas.App, error) {
			return appFromCompose("garm-example-other", "STOPPED", compose), nil
		},
	}
	store := New(apps, &tnclient.MockClient{})
	if _, err := store.GetApp(context.Background(), spec.Name); !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("GetApp accepted mismatched native identity: %v", err)
	}
}

func TestPublicListRejectsSummaryDetailIdentityMismatch(t *testing.T) {
	spec := fixedSpec()
	compose, err := composeConfig(spec)
	if err != nil {
		t.Fatal(err)
	}
	apps := &truenas.MockAppService{
		ListAppsFunc: func(context.Context) ([]truenas.App, error) {
			return []truenas.App{{Name: spec.Name, State: "STOPPED"}}, nil
		},
		GetAppWithConfigFunc: func(context.Context, string) (*truenas.App, error) {
			return appFromCompose("garm-example-other", "STOPPED", compose), nil
		},
	}
	store := New(apps, &tnclient.MockClient{})
	if _, err := store.ListApps(context.Background()); !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("ListApps accepted mismatched summary/detail identity: %v", err)
	}
}
