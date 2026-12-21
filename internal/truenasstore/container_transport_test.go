package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

type containerRPCCall struct {
	method string
	params any
}

type fakeContainerCaller struct {
	calls []containerRPCCall
	reply func(method string, params any) (json.RawMessage, error)
}

func (f *fakeContainerCaller) CallAndWait(ctx context.Context, method string, params any) (json.RawMessage, error) {
	f.calls = append(f.calls, containerRPCCall{method: method, params: params})
	return f.reply(method, params)
}

func TestContainerTransportLifecycleAndFailClosedGuards(t *testing.T) {
	caller := &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			switch method {
			case "system.version":
				return json.RawMessage(`"TrueNAS-26.0.0-BETA.3"`), nil
			case "container.image.query_registry":
				return json.RawMessage(`[{"name":"ubuntu:noble:amd64:default","version":"20261210_07:42"}]`), nil
			case "container.create":
				return json.RawMessage(`{"id":42,"name":"garm-c1","status":"STOPPED","dataset":"Apps/.truenas_containers/containers/garm-c1","idmap_type":"DEFAULT","capabilities_policy":"NO_NEW_PRIVILEGES","init":"/sbin/init"}`), nil
			case "container.query":
				return json.RawMessage(`[{"id":42,"name":"garm-c1","status":"RUNNING","dataset":"Apps/.truenas_containers/containers/garm-c1"}]`), nil
			case "container.update":
				return json.RawMessage(`{"id":42,"name":"garm-c1","init":"/sbin/init","initenv":{}}`), nil
			case "filesystem.put", "container.start", "container.stop", "container.delete":
				return json.RawMessage(`null`), nil
			case "filesystem.stat":
				return json.RawMessage(`{"size":128,"mode":493}`), nil
			default:
				return nil, errors.New("unexpected method: " + method)
			}
		},
	}

	store := New(nil, caller)
	ctx := context.Background()

	ver, err := store.ContainerSystemVersion(ctx)
	if err != nil || ver != "TrueNAS-26.0.0-BETA.3" {
		t.Fatalf("unexpected version: %q err=%v", ver, err)
	}
	img, err := store.ResolveContainerImage(ctx, "ubuntu:noble:amd64:default")
	if err != nil || img.Version != "20261210_07:42" {
		t.Fatalf("unexpected image: %#v err=%v", img, err)
	}
	created, err := store.CreateContainer(ctx, ContainerCreateRequest{
		Name: "garm-c1", Image: img, IDMapType: "DEFAULT", CapabilitiesPolicy: "NO_NEW_PRIVILEGES", Init: "/sbin/init",
	})
	if err != nil || created.ID != 42 {
		t.Fatalf("unexpected create: %#v err=%v", created, err)
	}
	if err := store.PutContainerFile(ctx, "/mnt/.truenas_containers/Apps/containers/garm-c1/run/garm-bootstrap", []byte("hi"), 0o755); err != nil {
		t.Fatalf("PutContainerFile failed: %v", err)
	}
	st, err := store.StatContainerFile(ctx, "/mnt/.truenas_containers/Apps/containers/garm-c1/run/garm-bootstrap")
	if err != nil || st.Size != 128 {
		t.Fatalf("StatContainerFile failed: %#v err=%v", st, err)
	}
	if err := store.StartContainer(ctx, 42); err != nil {
		t.Fatalf("StartContainer failed: %v", err)
	}
	got, err := store.GetContainer(ctx, 42)
	if err != nil || got.State != "RUNNING" {
		t.Fatalf("GetContainer failed: %#v err=%v", got, err)
	}
	if _, err := store.UpdateContainer(ctx, 42, ContainerUpdateRequest{Init: "/sbin/init", InitEnv: map[string]string{}}); err != nil {
		t.Fatalf("UpdateContainer failed: %v", err)
	}
	if err := store.StopContainer(ctx, 42, true); err != nil {
		t.Fatalf("StopContainer failed: %v", err)
	}
	if err := store.DeleteContainer(ctx, 42); err != nil {
		t.Fatalf("DeleteContainer failed: %v", err)
	}

	// Fail closed on duplicate container.query result.
	dupStore := New(nil, &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			return json.RawMessage(`[{"id":1,"name":"garm-c1"},{"id":2,"name":"garm-c1"}]`), nil
		},
	})
	if _, err := dupStore.GetContainerByName(ctx, "garm-c1"); !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("expected ErrManagedDrift on duplicate name, got %v", err)
	}
}
