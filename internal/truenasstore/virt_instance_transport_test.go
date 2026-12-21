package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestVirtInstanceContainerTransportAndGuards(t *testing.T) {
	caller := &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			switch method {
			case "virt.instance.image_choices":
				return json.RawMessage(`{"ubuntu/noble/default":{"label":"Ubuntu noble","os":"Ubuntu","release":"noble","archs":["amd64"],"variant":"default","instance_types":["CONTAINER","VM"]},"ubuntu/noble/desktop":{"label":"Desktop","os":"Ubuntu","release":"noble","archs":["amd64"],"variant":"desktop","instance_types":["VM"]}}`), nil
			case "virt.instance.create":
				return json.RawMessage(`{"id":"garm-v1","name":"garm-v1","type":"CONTAINER","status":"STOPPED","environment":{"GARM_TEST":"1"}}`), nil
			case "virt.instance.update":
				return json.RawMessage(`{"id":"garm-v1","name":"garm-v1","type":"CONTAINER","status":"RUNNING","environment":{}}`), nil
			case "virt.instance.query":
				return json.RawMessage(`[{"id":"garm-v1","name":"garm-v1","type":"CONTAINER","status":"RUNNING","userns_idmap":{"uid":{"hostid":2147000001,"maprange":568,"nsid":0}}}]`), nil
			case "virt.instance.stop":
				args, ok := params.([]any)
				if !ok || len(args) != 2 {
					return nil, errors.New("virt.instance.stop requires [id, opts]")
				}
				opts, _ := args[1].(map[string]any)
				if force, _ := opts["force"].(bool); !force {
					if timeout, _ := opts["timeout"].(int); timeout <= 0 {
						return nil, errors.New("timeout required when force is false")
					}
				}
				return json.RawMessage(`null`), nil
			case "virt.instance.start", "virt.instance.delete":
				return json.RawMessage(`null`), nil
			default:
				return nil, errors.New("unexpected method: " + method)
			}
		},
	}

	store := New(nil, caller)
	ctx := context.Background()

	choice, err := store.ResolveVirtContainerImage(ctx, "ubuntu/noble/default")
	if err != nil || choice.Release != "noble" {
		t.Fatalf("ResolveVirtContainerImage failed: %#v err=%v", choice, err)
	}
	if _, err := store.ResolveVirtContainerImage(ctx, "ubuntu/noble/desktop"); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for VM-only image, got %v", err)
	}

	created, err := store.CreateVirtInstance(ctx, VirtInstanceCreateRequest{
		Name:         "garm-v1",
		Image:        "ubuntu/noble/default",
		InstanceType: "CONTAINER",
		Environment:  map[string]string{"GARM_TEST": "1"},
	})
	if err != nil || created.ID != "garm-v1" {
		t.Fatalf("CreateVirtInstance failed: %#v err=%v", created, err)
	}
	if err := store.StartVirtInstance(ctx, "garm-v1"); err != nil {
		t.Fatalf("StartVirtInstance failed: %v", err)
	}
	scrubbed, err := store.UpdateVirtInstance(ctx, "garm-v1", VirtInstanceUpdateRequest{})
	if err != nil || len(scrubbed.Environment) != 0 {
		t.Fatalf("UpdateVirtInstance failed: %#v err=%v", scrubbed, err)
	}
	got, err := store.GetVirtInstanceByName(ctx, "garm-v1")
	if err != nil || got.Status != "RUNNING" {
		t.Fatalf("GetVirtInstanceByName failed: %#v err=%v", got, err)
	}
	if err := store.StopVirtInstance(ctx, "garm-v1", true); err != nil {
		t.Fatalf("StopVirtInstance failed: %v", err)
	}
	if err := store.DeleteVirtInstance(ctx, "garm-v1"); err != nil {
		t.Fatalf("DeleteVirtInstance failed: %v", err)
	}

	dupStore := New(nil, &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			return json.RawMessage(`[{"id":"1","name":"garm-v1"},{"id":"2","name":"garm-v1"}]`), nil
		},
	})
	if _, err := dupStore.GetVirtInstanceByName(ctx, "garm-v1"); !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("expected ErrManagedDrift on duplicate virt instance, got %v", err)
	}
}

func TestVirtSeedDeviceWireAndAdmission(t *testing.T) {
	seed := VirtDeviceSpec{
		DevType:     "DISK",
		Source:      "/mnt/testpool/seed-fixture",
		Destination: "/opt/garm",
		ReadOnly:    true,
	}
	req := VirtInstanceCreateRequest{Name: "garm-v1", InstanceType: "CONTAINER", Devices: []VirtDeviceSpec{seed}}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Devices []struct {
			Kind   string `json:"dev_type"`
			From   string `json:"source"`
			To     string `json:"destination"`
			Locked bool   `json:"readonly"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || len(wire.Devices) != 1 {
		t.Fatalf("seed device encoding: %v", err)
	}
	d := wire.Devices[0]
	if d.Kind != "DISK" || d.From != seed.Source || d.To != "/opt/garm" || !d.Locked {
		t.Fatal("seed device wire mismatch")
	}

	calls := 0
	store := New(nil, &fakeContainerCaller{
		reply: func(string, any) (json.RawMessage, error) {
			calls++
			return nil, errors.New("unexpected native call")
		},
	})
	writable, masked, foreign, other := seed, seed, seed, seed
	writable.ReadOnly = false
	masked.Destination = "/run/garm"
	foreign.Source = "/mnt/other"
	other.DevType = "NIC"
	for _, devices := range [][]VirtDeviceSpec{{seed}, {writable}, {masked}, {foreign}, {other}, {seed, seed}, {{}}} {
		req.Devices = devices
		if _, err := store.CreateVirtInstance(context.Background(), req); !errors.Is(err, provider.ErrUnsupported) {
			t.Fatalf("unbound devices: %v", err)
		}
	}
	if calls != 0 {
		t.Fatalf("unexpected native calls: %d", calls)
	}
}
