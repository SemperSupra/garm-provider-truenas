package provider

import (
	"context"
	"errors"
	"testing"
)

type syntheticRedirectedLookup struct {
	*fakeClient
	result App
}

func (s *syntheticRedirectedLookup) GetApp(context.Context, string) (App, error) {
	return s.result, nil
}

func TestPublicLookupRejectsOwnedButDifferentTarget(t *testing.T) {
	client := &syntheticRedirectedLookup{
		fakeClient: newFakeClient(),
		result: App{
			Spec: AppSpec{
				Name:         "garm-example-other",
				ControllerID: "control-public",
				PoolID:       "pool-1",
			},
			State: StateStopped,
		},
	}
	manager, err := NewManager(client, "control-public")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	target := "garm-example-expected"
	if err := manager.Delete(ctx, target); !errors.Is(err, ErrManagedDrift) {
		t.Fatalf("owned but differently named readback must block deletion: %v", err)
	}
	if client.deleteCount != 0 {
		t.Fatal("wrong-target readback reached DeleteApp")
	}
	if _, err := manager.Get(ctx, target); !errors.Is(err, ErrManagedDrift) {
		t.Fatalf("Get accepted wrongly named readback: %v", err)
	}
	if err := manager.Stop(ctx, target); !errors.Is(err, ErrManagedDrift) {
		t.Fatalf("Stop accepted wrongly named readback: %v", err)
	}
}
