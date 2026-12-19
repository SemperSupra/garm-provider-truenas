package provider

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeClient struct {
	apps        map[string]App
	createCount int
	deleteCount int
	getErr      error
}

func newFakeClient() *fakeClient { return &fakeClient{apps: map[string]App{}} }

func (f *fakeClient) CreateApp(_ context.Context, spec AppSpec) (App, error) {
	f.createCount++
	app := App{Spec: spec, State: StateRunning}
	f.apps[spec.Name] = app
	return app, nil
}

func (f *fakeClient) GetApp(_ context.Context, name string) (App, error) {
	if f.getErr != nil {
		return App{}, f.getErr
	}
	app, ok := f.apps[name]
	if !ok {
		return App{}, ErrNotFound
	}
	return app, nil
}

func (f *fakeClient) ListApps(context.Context) ([]App, error) {
	out := make([]App, 0, len(f.apps))
	for _, app := range f.apps {
		out = append(out, app)
	}
	return out, nil
}

func (f *fakeClient) DeleteApp(_ context.Context, name string) error {
	f.deleteCount++
	delete(f.apps, name)
	return nil
}

func validBootstrap() Bootstrap {
	return Bootstrap{
		Name:        "garm-test-runner",
		OSType:      "linux",
		Arch:        "amd64",
		Flavor:      FlavorLinuxGeneral,
		PoolID:      "pool-1",
		CallbackURL: "https://garm.example.invalid/api/v1/callbacks",
		MetadataURL: "https://garm.example.invalid/api/v1/metadata",
		Token:       "test-only-token",
	}
}

func TestRunnerPayloadMatchesCurrentGHAAgentReference(t *testing.T) {
	if RunnerVersion != "2.337.0" {
		t.Fatalf("unexpected fixed runner version: %s", RunnerVersion)
	}
	if RunnerImage != "ghcr.io/actions/actions-runner:2.337.0@sha256:e5496277be5d09bc968b3d64911b74e219ac4a3f2edce956a3ecf9271bea1ef4" {
		t.Fatalf("unexpected runner image identity: %s", RunnerImage)
	}
	if RunnerToolFilename != "actions-runner-linux-x64-2.337.0.tar.gz" {
		t.Fatalf("unexpected runner filename: %s", RunnerToolFilename)
	}
	if RunnerToolSHA256 != "70920811a4f8ad4328818682bca5c6469c1c942fab52448868071d0063816613" {
		t.Fatalf("unexpected runner tool checksum: %s", RunnerToolSHA256)
	}
}

func TestCreateUsesLockedSecurityProfile(t *testing.T) {
	client := newFakeClient()
	manager, err := NewManager(client, "controller-1234567890")
	if err != nil {
		t.Fatal(err)
	}
	instance, err := manager.Create(context.Background(), validBootstrap())
	if err != nil {
		t.Fatal(err)
	}
	app := client.apps[instance.ProviderID]
	if app.Spec.Image != RunnerImage {
		t.Fatalf("unexpected image: %s", app.Spec.Image)
	}
	if app.Spec.CPU != GeneralCPU || app.Spec.MemoryBytes != GeneralMemoryBytes {
		t.Fatalf("unexpected resource profile: %#v", app.Spec)
	}
	if app.Spec.RunAsUser != "1001:1001" || !app.Spec.NoNewPrivileges || app.Spec.WorkdirTmpfs || !app.Spec.CredentialTmpfs {
		t.Fatalf("security invariants missing: %#v", app.Spec)
	}
	if app.Spec.RunnerDownloadURL != RunnerToolURL || app.Spec.RunnerFilename != RunnerToolFilename || app.Spec.RunnerSHA256 != RunnerToolSHA256 {
		t.Fatalf("verified runner tool contract missing: %#v", app.Spec)
	}
	if len(app.Spec.CapDrop) != 1 || app.Spec.CapDrop[0] != "ALL" {
		t.Fatalf("capabilities not dropped: %#v", app.Spec.CapDrop)
	}
	if len(app.Spec.HostMounts) != 0 || app.Spec.DockerSocket {
		t.Fatalf("host access unexpectedly enabled: %#v", app.Spec)
	}
}

func TestCreateIsIdempotent(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-1")
	first, err := manager.Create(context.Background(), validBootstrap())
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Create(context.Background(), validBootstrap())
	if err != nil {
		t.Fatal(err)
	}
	if first.ProviderID != second.ProviderID {
		t.Fatalf("provider id changed: %q != %q", first.ProviderID, second.ProviderID)
	}
	if client.createCount != 1 {
		t.Fatalf("expected one create, got %d", client.createCount)
	}
}

func TestOwnedNameFitsTrueNASAndAvoidsLongNameAlias(t *testing.T) {
	first := ownedName("controller-1234567890", strings.Repeat("runner-a", 12))
	second := ownedName("controller-1234567890", strings.Repeat("runner-a", 11)+"runner-b")
	if len(first) > TrueNASAppNameMax || len(second) > TrueNASAppNameMax {
		t.Fatalf("TrueNAS app-name limit exceeded: %q / %q", first, second)
	}
	if first == second {
		t.Fatalf("distinct long names aliased after shortening: %q", first)
	}
	if !strings.HasPrefix(first, "garm-") {
		t.Fatalf("owned name lost provider prefix: %q", first)
	}
}

func TestCreateRejectsNameWithoutAlphanumericIdentity(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-1")
	in := validBootstrap()
	in.Name = "---___---"
	if _, err := manager.Create(context.Background(), in); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
}

func TestDeleteRefusesActiveRunner(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-1")
	instance, err := manager.Create(context.Background(), validBootstrap())
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Delete(context.Background(), instance.ProviderID); !errors.Is(err, ErrActive) {
		t.Fatalf("expected ErrActive, got %v", err)
	}
	if client.deleteCount != 0 {
		t.Fatalf("active runner was deleted")
	}
}

func TestDeleteRefusesManagedRuntimeDriftWithoutCallingDelete(t *testing.T) {
	client := newFakeClient()
	client.getErr = ErrManagedDrift
	manager, _ := NewManager(client, "controller-1")
	if err := manager.Delete(context.Background(), "garm-controller-1-runner"); !errors.Is(err, ErrManagedDrift) {
		t.Fatalf("expected ErrManagedDrift, got %v", err)
	}
	if client.deleteCount != 0 {
		t.Fatalf("drifted managed runner reached delete authority")
	}
}

func TestDeleteWithholdsStoppedOwnedRunner(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-1")
	instance, err := manager.Create(context.Background(), validBootstrap())
	if err != nil {
		t.Fatal(err)
	}
	app := client.apps[instance.ProviderID]
	app.State = StateStopped
	client.apps[instance.ProviderID] = app
	for attempt := 0; attempt < 2; attempt++ {
		if err := manager.Delete(context.Background(), instance.ProviderID); !errors.Is(err, ErrRetirementWithheld) {
			t.Fatalf("attempt %d: expected retirement withheld, got %v", attempt+1, err)
		}
	}
	if client.deleteCount != 0 {
		t.Fatalf("withheld retirement reached delete authority %d times", client.deleteCount)
	}
}

func TestDeleteNotFoundIsWithheld(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-1")
	if err := manager.Delete(context.Background(), "missing"); !errors.Is(err, ErrRetirementWithheld) {
		t.Fatalf("expected retirement withheld for unverified absence, got %v", err)
	}
	if client.deleteCount != 0 {
		t.Fatalf("missing instance reached delete authority")
	}
}

func TestForeignInstanceCannotBeDeleted(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-a")
	client.apps["foreign"] = App{Spec: AppSpec{Name: "foreign", ControllerID: "controller-b", PoolID: "pool-1"}, State: StateStopped}
	if err := manager.Delete(context.Background(), "foreign"); !errors.Is(err, ErrForeign) {
		t.Fatalf("expected ErrForeign, got %v", err)
	}
	if client.deleteCount != 0 {
		t.Fatalf("foreign instance was deleted")
	}
}

func TestListFiltersControllerAndPool(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-a")
	client.apps["mine"] = App{Spec: AppSpec{Name: "mine", ControllerID: "controller-a", PoolID: "pool-a"}, State: StateRunning}
	client.apps["other-pool"] = App{Spec: AppSpec{Name: "other-pool", ControllerID: "controller-a", PoolID: "pool-b"}, State: StateRunning}
	client.apps["foreign"] = App{Spec: AppSpec{Name: "foreign", ControllerID: "controller-b", PoolID: "pool-a"}, State: StateRunning}
	instances, err := manager.List(context.Background(), "pool-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 1 || instances[0].ProviderID != "mine" {
		t.Fatalf("unexpected instances: %#v", instances)
	}
}

func TestUnsupportedRequestFailsClosed(t *testing.T) {
	client := newFakeClient()
	manager, _ := NewManager(client, "controller-1")
	in := validBootstrap()
	in.Flavor = "arbitrary-compose"
	if _, err := manager.Create(context.Background(), in); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
}
