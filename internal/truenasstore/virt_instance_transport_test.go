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
			case "virt.instance.start", "virt.instance.delete", "virt.instance.device_add", "virt.instance.device_delete":
				return json.RawMessage(`null`), nil
			case "virt.instance.device_list":
				return json.RawMessage(`[{"name":"disk0","dev_type":"DISK","source":"/mnt/Apps/garm-seed-1","destination":"/opt/garm","readonly":true}]`), nil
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

	if _, err := store.CreateVirtInstance(ctx, VirtInstanceCreateRequest{
		Name:         "garm-v1",
		Image:        "ubuntu/noble/default",
		InstanceType: "CONTAINER",
		Devices: []VirtDeviceSpec{{
			DevType:     "DISK",
			Source:      "/mnt/Apps/garm-seed-1",
			Destination: "/opt/garm",
			ReadOnly:    true,
		}},
	}); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for unbound create-time devices, got %v", err)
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
	if err := store.AddVirtDevice(ctx, "garm-v1", VirtDeviceSpec{DevType: "DISK", Source: "/mnt/Apps/garm-seed-1", Destination: "/opt/garm", ReadOnly: true}); err != nil {
		t.Fatalf("AddVirtDevice failed: %v", err)
	}
	devs, err := store.ListVirtDevices(ctx, "garm-v1")
	if err != nil || len(devs) != 1 || devs[0].Name != "disk0" {
		t.Fatalf("ListVirtDevices failed: %#v err=%v", devs, err)
	}
	if err := store.DeleteVirtDevice(ctx, "garm-v1", "disk0"); err != nil {
		t.Fatalf("DeleteVirtDevice failed: %v", err)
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
