package truenasstore

import (
	"context"
	"errors"
	"testing"

	truenas "github.com/deevus/truenas-go"
	tnclient "github.com/deevus/truenas-go/client"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestPublicInventoryRepeatedName(t *testing.T) {
	name := fixedSpec().Name
	compose, err := composeConfig(fixedSpec())
	if err != nil {
		t.Fatal(err)
	}
	details := 0
	svc := &truenas.MockAppService{
		ListAppsFunc: func(context.Context) ([]truenas.App, error) {
			return []truenas.App{{Name: name}, {Name: name}}, nil
		},
		GetAppWithConfigFunc: func(_ context.Context, n string) (*truenas.App, error) {
			details++
			return appFromCompose(n, "STOPPED", compose), nil
		},
	}
	got, err := New(svc, &tnclient.MockClient{}).ListApps(context.Background())
	if !errors.Is(err, provider.ErrManagedDrift) || got != nil || details != 0 {
		t.Fatalf("repeated inventory: rows=%d detail reads=%d err=%v", len(got), details, err)
	}
}
