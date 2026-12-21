package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	truenas "github.com/deevus/truenas-go"
	tnclient "github.com/deevus/truenas-go/client"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func fixedSpec() provider.AppSpec {
	return provider.AppSpec{
		Name:              "garm-controller-runner-1",
		Image:             provider.RunnerImage,
		ControllerID:      "controller-123",
		PoolID:            "pool-123",
		CPU:               provider.GeneralCPU,
		MemoryBytes:       provider.GeneralMemoryBytes,
		RunAsUser:         "1001:1001",
		CapDrop:           []string{"ALL"},
		NoNewPrivileges:   true,
		WorkdirTmpfs:      false,
		CredentialTmpfs:   true,
		HostMounts:        []string{},
		DockerSocket:      false,
		CallbackURL:       "https://garm.example.invalid/api/v1/callbacks",
		MetadataURL:       "https://garm.example.invalid/api/v1/metadata",
		BootstrapToken:    "ephemeral-test-token",
		RunnerDownloadURL: provider.RunnerToolURL,
		RunnerFilename:    provider.RunnerToolFilename,
		RunnerSHA256:      provider.RunnerToolSHA256,
		ExecutionProfile:  provider.FlavorLinuxGeneral,
	}
}

func appFromCompose(name, state, compose string) *truenas.App {
	return &truenas.App{
		Name:  name,
		State: state,
		Config: map[string]any{
			"custom_compose_config_string": compose,
		},
	}
}

func TestCreateUsesFixedCustomComposeAndRecoversOwnership(t *testing.T) {
	spec := fixedSpec()
	var captured truenas.CreateAppOpts
	var compose string
	apps := &truenas.MockAppService{
		CreateAppFunc: func(_ context.Context, opts truenas.CreateAppOpts) (*truenas.App, error) {
			captured = opts
			compose = opts.CustomComposeConfig
			return &truenas.App{Name: opts.Name}, nil
		},
		GetAppWithConfigFunc: func(_ context.Context, name string) (*truenas.App, error) {
			return appFromCompose(name, "RUNNING", compose), nil
		},
	}
	store := New(apps, &tnclient.MockClient{})

	got, err := store.CreateApp(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if !captured.CustomApp || captured.Name != spec.Name || captured.CustomComposeConfig == "" {
		t.Fatalf("unexpected create options: %#v", captured)
	}
	if got.Spec.ControllerID != spec.ControllerID || got.Spec.PoolID != spec.PoolID {
		t.Fatalf("ownership did not round-trip: %#v", got.Spec)
	}
	if got.State != provider.StateRunning {
		t.Fatalf("unexpected state: %s", got.State)
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(captured.CustomComposeConfig), &doc); err != nil {
		t.Fatalf("Compose is not deterministic JSON/YAML: %v", err)
	}
	services := doc["services"].(map[string]any)
	runner := services["runner"].(map[string]any)
	if runner["image"] != provider.RunnerImage {
		t.Fatalf("unexpected image: %v", runner["image"])
	}
	labels := runner["labels"].(map[string]any)
	if labels[labelManaged] != "true" || labels[labelController] != spec.ControllerID || labels[labelPool] != spec.PoolID {
		t.Fatalf("ownership labels missing: %#v", labels)
	}
	if _, ok := runner["volumes"]; ok {
		t.Fatal("host volume configuration must not be generated")
	}
	if runner["privileged"] == true {
		t.Fatal("privileged runner must not be generated")
	}

	entrypoint, ok := runner["entrypoint"].([]any)
	if !ok || len(entrypoint) != 3 || entrypoint[0] != "/bin/sh" || entrypoint[1] != "-c" {
		t.Fatalf("bootstrap must use deterministic shell entrypoint: %#v", runner["entrypoint"])
	}
	if script, _ := entrypoint[2].(string); !strings.Contains(script, "sha256sum -c") || !strings.Contains(script, "credentials/runner") {
		t.Fatalf("bootstrap entrypoint is missing verified download/JIT behavior")
	}

	tmpfs, ok := runner["tmpfs"].([]any)
	if !ok || len(tmpfs) != 1 {
		t.Fatalf("expected credential-only tmpfs, got %#v", runner["tmpfs"])
	}
	mount, _ := tmpfs[0].(string)
	if !strings.HasPrefix(mount, "/run/garm-jit:") || !strings.Contains(mount, "noexec") {
		t.Fatalf("JIT tmpfs must be non-executable: %q", mount)
	}
	if strings.Contains(mount, "/home/runner/_work") || strings.Contains(mount, "/home/runner/actions-runner") {
		t.Fatalf("runner/work executable paths must not be tmpfs mounted: %q", mount)
	}

	env := runner["environment"].(map[string]any)
	if env["GARM_RUNNER_DOWNLOAD_URL"] != provider.RunnerToolURL || env["GARM_RUNNER_FILENAME"] != provider.RunnerToolFilename || env["GARM_RUNNER_SHA256"] != provider.RunnerToolSHA256 {
		t.Fatalf("verified runner payload metadata missing from Compose: %#v", env)
	}
	if _, ok := env["GARM_RUNNER_TEMP_DOWNLOAD_TOKEN"]; ok {
		t.Fatal("temporary runner download token must not be persisted in Compose")
	}
}

func TestComposeRejectsProfileEscape(t *testing.T) {
	spec := fixedSpec()
	spec.HostMounts = []string{"/mnt/tank:/data"}
	if _, err := composeConfig(spec); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("host mount escape should be rejected, got %v", err)
	}

	spec = fixedSpec()
	spec.Image = "ubuntu:latest"
	if _, err := composeConfig(spec); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("mutable/unapproved image should be rejected, got %v", err)
	}

	spec = fixedSpec()
	spec.WorkdirTmpfs = true
	if _, err := composeConfig(spec); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("noexec workdir tmpfs should be rejected, got %v", err)
	}

	spec = fixedSpec()
	spec.RunnerSHA256 = strings.Repeat("0", 64)
	if _, err := composeConfig(spec); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("unverified runner payload should be rejected, got %v", err)
	}
}

func fixedComposeDoc(t *testing.T) map[string]any {
	t.Helper()
	compose, err := composeConfig(fixedSpec())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(compose), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func encodeComposeDoc(t *testing.T, doc map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func runnerService(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	services := doc["services"].(map[string]any)
	return services["runner"].(map[string]any)
}

func TestDecodeAppRevalidatesEntireRealizedProfile(t *testing.T) {
	baseline := fixedComposeDoc(t)
	got, err := decodeApp(*appFromCompose(fixedSpec().Name, "STOPPED", encodeComposeDoc(t, baseline)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.CallbackURL != fixedSpec().CallbackURL || got.Spec.MetadataURL != fixedSpec().MetadataURL {
		t.Fatalf("callback/metadata did not round-trip from realized Compose: %#v", got.Spec)
	}

	tests := map[string]func(map[string]any){
		"extra-service": func(doc map[string]any) {
			doc["services"].(map[string]any)["sidecar"] = map[string]any{"image": "busybox:latest"}
		},
		"unexpected-field": func(doc map[string]any) {
			runnerService(t, doc)["privileged"] = true
		},
		"image": func(doc map[string]any) {
			runnerService(t, doc)["image"] = "ubuntu:latest"
		},
		"user": func(doc map[string]any) {
			runnerService(t, doc)["user"] = "0:0"
		},
		"restart": func(doc map[string]any) {
			runnerService(t, doc)["restart"] = "always"
		},
		"entrypoint": func(doc map[string]any) {
			runnerService(t, doc)["entrypoint"] = []any{"/bin/sh", "-c", "sleep infinity"}
		},
		"capabilities": func(doc map[string]any) {
			runnerService(t, doc)["cap_drop"] = []any{}
		},
		"security-opt": func(doc map[string]any) {
			runnerService(t, doc)["security_opt"] = []any{}
		},
		"cpu": func(doc map[string]any) {
			runnerService(t, doc)["cpus"] = float64(provider.GeneralCPU + 1)
		},
		"memory": func(doc map[string]any) {
			runnerService(t, doc)["mem_limit"] = float64(provider.GeneralMemoryBytes * 2)
		},
		"tmpfs": func(doc map[string]any) {
			runnerService(t, doc)["tmpfs"] = []any{"/run/garm-jit:rw"}
		},
		"host-mount": func(doc map[string]any) {
			runnerService(t, doc)["volumes"] = []any{"/var/run/docker.sock:/var/run/docker.sock"}
		},
		"extra-label": func(doc map[string]any) {
			runnerService(t, doc)["labels"].(map[string]any)["user.injected"] = "true"
		},
		"profile": func(doc map[string]any) {
			runnerService(t, doc)["labels"].(map[string]any)[labelProfile] = "other-profile"
		},
		"callback-empty": func(doc map[string]any) {
			runnerService(t, doc)["environment"].(map[string]any)["GARM_CALLBACK_URL"] = ""
		},
		"metadata-empty": func(doc map[string]any) {
			runnerService(t, doc)["environment"].(map[string]any)["GARM_METADATA_URL"] = ""
		},
		"token-empty": func(doc map[string]any) {
			runnerService(t, doc)["environment"].(map[string]any)["GARM_INSTANCE_TOKEN"] = ""
		},
		"runner-url": func(doc map[string]any) {
			runnerService(t, doc)["environment"].(map[string]any)["GARM_RUNNER_DOWNLOAD_URL"] = "https://example.invalid/runner.tgz"
		},
		"runner-filename": func(doc map[string]any) {
			runnerService(t, doc)["environment"].(map[string]any)["GARM_RUNNER_FILENAME"] = "runner.tgz"
		},
		"runner-sha": func(doc map[string]any) {
			runnerService(t, doc)["environment"].(map[string]any)["GARM_RUNNER_SHA256"] = strings.Repeat("0", 64)
		},
		"extra-environment": func(doc map[string]any) {
			runnerService(t, doc)["environment"].(map[string]any)["UNQUALIFIED"] = "true"
		},
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			doc := fixedComposeDoc(t)
			mutate(doc)
			_, err := decodeApp(*appFromCompose(fixedSpec().Name, "STOPPED", encodeComposeDoc(t, doc)))
			if !errors.Is(err, provider.ErrManagedDrift) {
				t.Fatalf("expected managed drift classification, got %v", err)
			}
		})
	}
}

func TestDecodeAppRequiresCallbackGatewayFieldLabelConsistency(t *testing.T) {
	doc := fixedComposeDoc(t)
	runner := runnerService(t, doc)
	runner["extra_hosts"] = []any{"garm.example.invalid:host-gateway"}
	_, err := decodeApp(*appFromCompose(fixedSpec().Name, "STOPPED", encodeComposeDoc(t, doc)))
	if !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("extra_hosts without provider ownership label must fail managed drift, got %v", err)
	}

	doc = fixedComposeDoc(t)
	runner = runnerService(t, doc)
	runner["labels"].(map[string]any)[labelCallbackHostGateway] = "true"
	_, err = decodeApp(*appFromCompose(fixedSpec().Name, "STOPPED", encodeComposeDoc(t, doc)))
	if !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("gateway ownership label without extra_hosts must fail managed drift, got %v", err)
	}
}

func TestUnknownTrueNASStateFailsClosedAsActive(t *testing.T) {
	if got := mapState("MYSTERY"); got != provider.StateDeploying {
		t.Fatalf("unknown state must map to fail-closed active state, got %s", got)
	}
}

func TestGetRejectsUnmanagedNameCollision(t *testing.T) {
	apps := &truenas.MockAppService{
		GetAppWithConfigFunc: func(_ context.Context, name string) (*truenas.App, error) {
			return &truenas.App{
				Name:  name,
				State: "STOPPED",
				Config: map[string]any{
					"services": map[string]any{
						"runner": map[string]any{
							"image":  provider.RunnerImage,
							"labels": map[string]any{},
						},
					},
				},
			}, nil
		},
	}
	store := New(apps, &tnclient.MockClient{})
	if _, err := store.GetApp(context.Background(), "garm-controller-runner-1"); !errors.Is(err, provider.ErrForeign) {
		t.Fatalf("unmanaged collision should be foreign, got %v", err)
	}
}

func TestPlausibleManagedAppNameMatchesOnlyProviderNameShape(t *testing.T) {
	cases := map[string]bool{
		"plex":                         false,
		"garm-controller":              false,
		"garm--runner":                 false,
		"garm-controller-":             false,
		"garm-controller-runner":       true,
		"garm-controller-123-runner-1": true,
	}
	for name, want := range cases {
		if got := plausibleManagedAppName(name); got != want {
			t.Fatalf("plausibleManagedAppName(%q)=%v want %v", name, got, want)
		}
	}
}

func TestListSkipsNonGARMAppsAndKeepsForeignManagedAppsForManagerFiltering(t *testing.T) {
	local := fixedSpec()
	foreign := fixedSpec()
	foreign.Name = "garm-other-runner-2"
	foreign.ControllerID = "other-controller"

	localCompose, _ := composeConfig(local)
	foreignCompose, _ := composeConfig(foreign)
	configs := map[string]string{local.Name: localCompose, foreign.Name: foreignCompose}
	apps := &truenas.MockAppService{
		ListAppsFunc: func(context.Context) ([]truenas.App, error) {
			return []truenas.App{
				{Name: "plex", State: "RUNNING"},
				{Name: "garm-controller", State: "RUNNING"},
				{Name: foreign.Name, State: "STOPPED"},
				{Name: local.Name, State: "RUNNING"},
			}, nil
		},
		GetAppWithConfigFunc: func(_ context.Context, name string) (*truenas.App, error) {
			if name == "garm-controller" {
				t.Fatal("garm-controller cannot be a provider-created runner name and must not be decoded")
			}
			return appFromCompose(name, "STOPPED", configs[name]), nil
		},
	}
	store := New(apps, &tnclient.MockClient{})
	got, err := store.ListApps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected two managed apps, got %#v", got)
	}
	controllers := []string{got[0].Spec.ControllerID, got[1].Spec.ControllerID}
	if !reflect.DeepEqual(controllers, []string{"controller-123", "other-controller"}) && !reflect.DeepEqual(controllers, []string{"other-controller", "controller-123"}) {
		t.Fatalf("unexpected controllers: %#v", controllers)
	}
}

func TestListFailsClosedForPlausibleManagedNameWithMalformedConfig(t *testing.T) {
	apps := &truenas.MockAppService{
		ListAppsFunc: func(context.Context) ([]truenas.App, error) {
			return []truenas.App{{Name: "garm-foreign-runner", State: "RUNNING"}}, nil
		},
		GetAppWithConfigFunc: func(_ context.Context, name string) (*truenas.App, error) {
			return &truenas.App{
				Name:  name,
				State: "RUNNING",
				Config: map[string]any{
					"services": map[string]any{
						"not-runner": map[string]any{"image": "foreign"},
					},
				},
			}, nil
		},
	}
	store := New(apps, &tnclient.MockClient{})
	if _, err := store.ListApps(context.Background()); err == nil || !strings.Contains(err.Error(), "no runner service") {
		t.Fatalf("plausible managed-name drift must fail closed, got %v", err)
	}
}

func TestDeleteAppWithheldMakesNoNativeCall(t *testing.T) {
	called := false
	caller := &tnclient.MockClient{
		CallAndWaitFunc: func(_ context.Context, _ string, _ any) (json.RawMessage, error) {
			called = true
			return nil, nil
		},
	}
	store := New(&truenas.MockAppService{}, caller)
	if err := store.DeleteApp(context.Background(), "garm-controller-runner-1"); !errors.Is(err, provider.ErrRetirementWithheld) {
		t.Fatalf("expected fail-closed retirement, got %v", err)
	}
	if called {
		t.Fatal("withheld retirement invoked native app.delete")
	}
}

func TestConnectRejectsInsecureTLSBeforeNetwork(t *testing.T) {
	_, _, err := Connect(context.Background(), Config{
		Host:               "truenas.example.invalid",
		Username:           "automation",
		APIKey:             "test-only-key",
		InsecureSkipVerify: true,
	})
	if err == nil {
		t.Fatal("insecure TLS configuration unexpectedly accepted")
	}
}

func TestExpectedAppAndInventory(t *testing.T) {
	ctx := context.Background()
	spec := fixedSpec()
	compose, err := composeConfig(spec)
	if err != nil {
		t.Fatal(err)
	}
	current := appFromCompose(spec.Name, "STOPPED", compose)
	var rows []truenas.App
	apps := &truenas.MockAppService{
		GetAppWithConfigFunc: func(context.Context, string) (*truenas.App, error) {
			return current, nil
		},
		ListAppsFunc: func(context.Context) ([]truenas.App, error) {
			return rows, nil
		},
	}
	caller := &tnclient.MockClient{
		CallAndWaitFunc: func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("unexpected native call")
			return nil, nil
		},
	}
	store := New(apps, caller)
	store.SetAllowAppsDelete(true)
	if err := store.DeleteApp(ctx, spec.Name); !errors.Is(err, provider.ErrRetirementWithheld) {
		t.Fatalf("name-only deletion: %v", err)
	}
	expected, err := store.GetApp(ctx, spec.Name)
	if err != nil {
		t.Fatal(err)
	}
	expected.Spec.PoolID = "another-pool"
	if err := store.DeleteExpectedApp(ctx, expected.Spec); !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("changed pool: %v", err)
	}
	current = nil
	for _, inventory := range [][]truenas.App{nil, {{Name: spec.Name}}, {{Name: ""}}, {{Name: " " + spec.Name}}, {{Name: "other"}, {Name: "other"}}} {
		rows = inventory
		if len(rows) != 1 || rows[0].Name != spec.Name {
			if _, err := store.ListApps(ctx); !errors.Is(err, ErrUnverifiedAbsence) {
				t.Fatalf("invalid inventory: %v", err)
			}
		}
		if _, err := store.GetApp(ctx, spec.Name); !errors.Is(err, ErrUnverifiedAbsence) {
			t.Fatalf("unverified absence: %v", err)
		}
	}
	rows = []truenas.App{}
	if _, err := store.GetApp(ctx, spec.Name); !errors.Is(err, provider.ErrNotFound) {
		t.Fatalf("confirmed absence: %v", err)
	}
}
