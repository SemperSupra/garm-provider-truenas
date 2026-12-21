package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"
	"testing"

	garmErrors "github.com/cloudbase/garm-provider-common/errors"
	garmParams "github.com/cloudbase/garm-provider-common/params"

	"github.com/SemperSupra/garm-provider-truenas/internal/containerbackend"
	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
	"github.com/SemperSupra/garm-provider-truenas/internal/truenasstore"
)

type mockContainerClient struct {
	mu      sync.Mutex
	nextID  int
	version string
	items   map[int]containerbackend.Container
	files   map[string]containerbackend.FileStat
}

func newMockContainerClient() *mockContainerClient {
	return &mockContainerClient{
		nextID:  1,
		version: "TrueNAS-26.0.0-BETA.3",
		items:   make(map[int]containerbackend.Container),
		files:   make(map[string]containerbackend.FileStat),
	}
}

func (m *mockContainerClient) SystemVersion(context.Context) (string, error) {
	return m.version, nil
}

func (m *mockContainerClient) ResolveImage(_ context.Context, family string) (containerbackend.Image, error) {
	return containerbackend.Image{Name: family, Version: "20261118_07:42"}, nil
}

func (m *mockContainerClient) GetByName(_ context.Context, name string) (containerbackend.Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.items {
		if item.Name == name {
			return item, nil
		}
	}
	return containerbackend.Container{}, provider.ErrNotFound
}

func (m *mockContainerClient) Get(_ context.Context, id int) (containerbackend.Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.items[id]
	if !ok {
		return containerbackend.Container{}, provider.ErrNotFound
	}
	return item, nil
}

func (m *mockContainerClient) List(context.Context) ([]containerbackend.Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]containerbackend.Container, 0, len(m.items))
	for _, item := range m.items {
		out = append(out, item)
	}
	return out, nil
}

func (m *mockContainerClient) Create(_ context.Context, spec containerbackend.CreateSpec) (containerbackend.Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	envCopy := make(map[string]string, len(spec.InitEnv))
	for k, v := range spec.InitEnv {
		envCopy[k] = v
	}
	item := containerbackend.Container{
		ID:                 id,
		Name:               spec.Name,
		Description:        spec.Description,
		State:              "STOPPED",
		Dataset:            path.Join("rdtepool/.truenas_containers/containers", spec.Name),
		Image:              spec.Image,
		Autostart:          spec.Autostart,
		IDMapType:          spec.IDMapType,
		CapabilitiesPolicy: spec.CapabilitiesPolicy,
		Init:               spec.Init,
		InitEnv:            envCopy,
	}
	m.items[id] = item
	return item, nil
}

func (m *mockContainerClient) Update(_ context.Context, id int, spec containerbackend.UpdateSpec) (containerbackend.Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.items[id]
	if !ok {
		return containerbackend.Container{}, provider.ErrNotFound
	}
	item.Init = spec.Init
	envCopy := make(map[string]string, len(spec.InitEnv))
	for k, v := range spec.InitEnv {
		envCopy[k] = v
	}
	item.InitEnv = envCopy
	m.items[id] = item
	return item, nil
}

func (m *mockContainerClient) PutFile(_ context.Context, filePath string, data []byte, mode int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[filePath] = containerbackend.FileStat{Size: int64(len(data)), Mode: mode}
	return nil
}

func (m *mockContainerClient) StatFile(_ context.Context, filePath string) (containerbackend.FileStat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.files[filePath]
	if !ok {
		return containerbackend.FileStat{}, provider.ErrNotFound
	}
	return st, nil
}

func (m *mockContainerClient) Start(_ context.Context, id int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.items[id]
	if !ok {
		return provider.ErrNotFound
	}
	item.State = "RUNNING"
	m.items[id] = item
	// Simulate the init wrapper consuming and deleting the one-shot token file.
	for fp := range m.files {
		if strings.HasSuffix(fp, "/var/lib/garm-container/bootstrap-instance-token") {
			delete(m.files, fp)
		}
	}
	return nil
}

func (m *mockContainerClient) Stop(_ context.Context, id int, _ bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.items[id]
	if !ok {
		return provider.ErrNotFound
	}
	item.State = "STOPPED"
	m.items[id] = item
	return nil
}

func (m *mockContainerClient) Delete(_ context.Context, id int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; !ok {
		return provider.ErrNotFound
	}
	delete(m.items, id)
	return nil
}

func validContainerBootstrap(name string) garmParams.BootstrapInstance {
	b := validBootstrap()
	b.Name = name
	b.Flavor = containerbackend.FlavorLinuxGeneral
	b.Image = containerbackend.ImageFamily
	b.PoolID = "pool-container-1"
	return b
}

func TestGARMExternalProviderContainerBackendAdapterLifecycle(t *testing.T) {
	ctx := context.Background()
	client := newMockContainerClient()
	mgr, err := containerbackend.New(client, "ctrl-container-test", "TrueNAS-26.0.0-BETA.3")
	if err != nil {
		t.Fatalf("containerbackend.New: %v", err)
	}

	ep := &externalProvider{
		cfg: config{
			Mode:    "truenas",
			TrueNAS: &trueNASConfig{Host: "truenas.example.invalid", Username: "garm", Backend: trueNASBackendContainer},
		},
		controllerID: "ctrl-container-test",
		managerFactory: func(context.Context) (instanceManager, func() error, error) {
			return mgr, nil, nil
		},
	}

	// Cross-backend Apps image/flavor must be rejected fail-closed.
	badBootstrap := validContainerBootstrap("runner-cross-backend")
	badBootstrap.Flavor = provider.FlavorLinuxGeneral
	if _, err := ep.CreateInstance(ctx, badBootstrap); !errors.Is(err, garmErrors.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for cross-backend Apps flavor, got %v", err)
	}

	// CreateInstance -> GetInstance -> ListInstances -> Stop -> Start (unsupported) -> DeleteInstance.
	created, err := ep.CreateInstance(ctx, validContainerBootstrap("runner-c1"))
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if created.Status != garmParams.InstanceRunning {
		t.Fatalf("created status = %q, want running", created.Status)
	}

	got, err := ep.GetInstance(ctx, created.ProviderID)
	if err != nil {
		t.Fatalf("GetInstance: %v", err)
	}
	if got.ProviderID != created.ProviderID {
		t.Fatalf("GetInstance ProviderID = %q, want %q", got.ProviderID, created.ProviderID)
	}

	listed, err := ep.ListInstances(ctx, "pool-container-1")
	if err != nil {
		t.Fatalf("ListInstances: %v", err)
	}
	if len(listed) != 1 || listed[0].ProviderID != created.ProviderID {
		t.Fatalf("ListInstances = %+v, want 1 matching container", listed)
	}

	if err := ep.Stop(ctx, created.ProviderID, false); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	if err := ep.Start(ctx, created.ProviderID); !errors.Is(err, garmErrors.ErrBadRequest) {
		t.Fatalf("Start on ephemeral container must fail closed with ErrBadRequest, got %v", err)
	}

	if err := ep.DeleteInstance(ctx, created.ProviderID); err != nil {
		t.Fatalf("DeleteInstance: %v", err)
	}

	if _, err := ep.GetInstance(ctx, created.ProviderID); !errors.Is(err, garmErrors.ErrNotFound) {
		t.Fatalf("GetInstance after Delete = %v, want ErrNotFound", err)
	}
}

func TestContainerManagerWithTruenasContainerClientEndToEnd(t *testing.T) {
	var exists bool
	var name, desc, initCmd string
	var initEnv map[string]string
	var state = "STOPPED"
	files := map[string]containerbackend.FileStat{}

	caller := &fakeContainerCallerAdapter{
		fn: func(method string, params any) (json.RawMessage, error) {
			switch method {
			case "system.version":
				return json.RawMessage(`"TrueNAS-26.0.0-BETA.3"`), nil
			case "container.image.query_registry":
				b, _ := json.Marshal([]truenasstore.ContainerImage{{Name: containerbackend.ImageFamily, Version: "20261118_07:42"}})
				return b, nil
			case "container.query":
				if !exists {
					return json.RawMessage(`[]`), nil
				}
				b, _ := json.Marshal([]truenasstore.ContainerRecord{{
					ID:                 77,
					Name:               name,
					Description:        desc,
					State:              state,
					Dataset:            "rdtepool/.truenas_containers/containers/" + name,
					Image:              truenasstore.ContainerImage{Name: containerbackend.ImageFamily, Version: "20261118_07:42"},
					Autostart:          false,
					IDMapType:          "DEFAULT",
					CapabilitiesPolicy: "DEFAULT",
					Init:               initCmd,
					InitEnv:            initEnv,
				}})
				return b, nil
			case "container.create":
				req := params.([]any)[0].(truenasstore.ContainerCreateRequest)
				exists = true
				name = req.Name
				desc = req.Description
				initCmd = req.Init
				initEnv = req.InitEnv
				state = "STOPPED"
				b, _ := json.Marshal(truenasstore.ContainerRecord{
					ID:                 77,
					Name:               name,
					Description:        desc,
					State:              state,
					Dataset:            "rdtepool/.truenas_containers/containers/" + name,
					Image:              req.Image,
					Autostart:          req.Autostart,
					IDMapType:          req.IDMapType,
					CapabilitiesPolicy: req.CapabilitiesPolicy,
					Init:               initCmd,
					InitEnv:            initEnv,
				})
				return b, nil
			case "filesystem.put":
				args := params.([]any)
				p := args[0].(string)
				opts := args[1].(map[string]any)
				raw, _ := base64.StdEncoding.DecodeString(opts["content"].(string))
				files[p] = containerbackend.FileStat{Size: int64(len(raw)), Mode: opts["mode"].(int)}
				return json.RawMessage(`true`), nil
			case "filesystem.stat":
				p := params.([]any)[0].(string)
				st, ok := files[p]
				if !ok {
					return nil, provider.ErrNotFound
				}
				b, _ := json.Marshal(map[string]any{"size": st.Size, "mode": st.Mode})
				return b, nil
			case "container.start":
				state = "RUNNING"
				for k := range files {
					if strings.HasSuffix(k, containerbackend.BootstrapTokenPath) {
						delete(files, k)
					}
				}
				return json.RawMessage(`true`), nil
			case "container.update":
				req := params.([]any)[1].(truenasstore.ContainerUpdateRequest)
				initCmd = req.Init
				initEnv = req.InitEnv
				b, _ := json.Marshal(truenasstore.ContainerRecord{
					ID:                 77,
					Name:               name,
					Description:        desc,
					State:              state,
					Dataset:            "rdtepool/.truenas_containers/containers/" + name,
					Image:              truenasstore.ContainerImage{Name: containerbackend.ImageFamily, Version: "20261118_07:42"},
					Autostart:          false,
					IDMapType:          "DEFAULT",
					CapabilitiesPolicy: "DEFAULT",
					Init:               initCmd,
					InitEnv:            initEnv,
				})
				return b, nil
			case "container.stop":
				state = "STOPPED"
				return json.RawMessage(`true`), nil
			case "container.delete":
				exists = false
				return json.RawMessage(`true`), nil
			default:
				return nil, errors.New("unexpected method: " + method)
			}
		},
	}

	mgr, err := containerbackend.New(&truenasContainerClient{store: truenasstore.New(nil, caller)}, "ctrl-1", "TrueNAS-26.0.0-BETA.3")
	if err != nil {
		t.Fatalf("containerbackend.New failed: %v", err)
	}
	ctx := context.Background()
	inst, err := mgr.Create(ctx, provider.Bootstrap{
		Name:        "runner-c1",
		OSType:      "linux",
		Arch:        "amd64",
		Flavor:      containerbackend.FlavorLinuxGeneral,
		PoolID:      "pool-c1",
		CallbackURL: "https://garm.example.invalid/cb",
		MetadataURL: "https://garm.example.invalid/meta",
		Token:       "tok-secret",
	})
	if err != nil || inst.ProviderID != "container:77" || inst.Status != "running" {
		t.Fatalf("Create failed: %#v err=%v", inst, err)
	}
	if _, err := mgr.Get(ctx, inst.ProviderID); err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if listed, err := mgr.List(ctx, "pool-c1"); err != nil || len(listed) != 1 {
		t.Fatalf("List failed: %#v err=%v", listed, err)
	}
	if err := mgr.Stop(ctx, inst.ProviderID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := mgr.Delete(ctx, inst.ProviderID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
}
