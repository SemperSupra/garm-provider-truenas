package truenasstore

import (
	"context"
	"errors"
	"testing"

	truenas "github.com/deevus/truenas-go"
	tnclient "github.com/deevus/truenas-go/client"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestPublicListRequiresDetailForEveryPlausibleManagedSummary(t *testing.T) {
	spec := fixedSpec()
	compose, err := composeConfig(spec)
	if err != nil {
		t.Fatal(err)
	}
	apps := &truenas.MockAppService{
		ListAppsFunc: func(context.Context) ([]truenas.App, error) {
			return []truenas.App{{Name: spec.Name}, {Name: "garm-example-vanished"}}, nil
		},
		GetAppWithConfigFunc: func(_ context.Context, name string) (*truenas.App, error) {
			if name == spec.Name {
				return appFromCompose(name, "STOPPED", compose), nil
			}
			return nil, nil
		},
	}
	store := New(apps, &tnclient.MockClient{})
	got, err := store.ListApps(context.Background())
	if !errors.Is(err, provider.ErrManagedDrift) || got != nil {
		t.Fatalf("partial inventory must not be accepted: got %d entries, err %v", len(got), err)
	}
}

func TestPublicListIgnoresClearlyUnrelatedSummary(t *testing.T) {
	apps := &truenas.MockAppService{
		ListAppsFunc: func(context.Context) ([]truenas.App, error) {
			return []truenas.App{{Name: "ordinary-app"}}, nil
		},
		GetAppWithConfigFunc: func(context.Context, string) (*truenas.App, error) {
			t.Fatal("unrelated inventory should not require detail")
			return nil, nil
		},
	}
	store := New(apps, &tnclient.MockClient{})
	got, err := store.ListApps(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("unrelated inventory: got %d entries, err %v", len(got), err)
	}
}
