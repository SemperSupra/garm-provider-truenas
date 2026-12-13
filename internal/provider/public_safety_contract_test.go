package provider

// Public-safe, fully synthetic contract regression. This tests deterministic
// provider behavior and is not evidence of native TrueNAS worker idleness,
// host retirement, or an atomic state/generation fence.
import (
    "context"
    "errors"
    "testing"
)

type syntheticInventory struct {
    *fakeClient
    entries []App
}

func (s *syntheticInventory) ListApps(context.Context) ([]App, error) {
    return append([]App(nil), s.entries...), nil
}

func TestPublicUnknownLifecycleCannotAuthorizeDeletion(t *testing.T) {
    for _, state := range []State{"", "FUTURE_STATE"} {
        t.Run(string(state), func(t *testing.T) {
            client := newFakeClient()
            manager, err := NewManager(client, "control-public")
            if err != nil { t.Fatal(err) }
            inst, err := manager.Create(context.Background(), validBootstrap())
            if err != nil { t.Fatal(err) }
            app := client.apps[inst.ProviderID]
            app.State = state
            client.apps[inst.ProviderID] = app

            if err := manager.Delete(context.Background(), inst.ProviderID); !errors.Is(err, ErrActive) {
                t.Fatalf("unrecognized state %q: expected refusal, got %v", state, err)
            }
            if client.deleteCount != 0 { t.Fatal("unrecognized state reached delete") }
        })
    }
}

func TestPublicBulkPreflightRefusesMixedSnapshotBeforeEffects(t *testing.T) {
    owned := func(name string, state State) App {
        return App{Spec: AppSpec{Name: name, ControllerID: "control-public", PoolID: "pool-1"}, State: state}
    }
    for _, entries := range [][]App{
        {owned("one", StateStopped), owned("two", StateRunning)},
        {owned("two", StateRunning), owned("one", StateStopped)},
        {owned("one", StateStopped), owned("two", State("FUTURE_STATE"))},
    } {
        client := &syntheticInventory{fakeClient: newFakeClient(), entries: entries}
        manager, err := NewManager(client, "control-public")
        if err != nil { t.Fatal(err) }
        if err := manager.RemoveAll(context.Background()); !errors.Is(err, ErrActive) {
            t.Fatalf("expected complete preflight refusal, got %v", err)
        }
        if client.deleteCount != 0 { t.Fatal("mixed/unknown snapshot caused partial effect") }
    }
}

func TestPublicBulkPreflightRejectsDuplicateIdentity(t *testing.T) {
    app := App{Spec: AppSpec{Name: "duplicate", ControllerID: "control-public", PoolID: "pool-1"}, State: StateStopped}
    client := &syntheticInventory{fakeClient: newFakeClient(), entries: []App{app, app}}
    manager, err := NewManager(client, "control-public")
    if err != nil { t.Fatal(err) }
    if err := manager.RemoveAll(context.Background()); !errors.Is(err, ErrManagedDrift) {
        t.Fatalf("duplicate expected managed drift, got %v", err)
    }
    if client.deleteCount != 0 { t.Fatal("duplicate snapshot caused a delete") }
}
