package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestVMTransportLifecycleAndGuards(t *testing.T) {
	var deletedDeviceID int
	var deletedDataset string

	caller := &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			switch method {
			case "vm.clone":
				return json.RawMessage(`null`), nil
			case "vm.update":
				return json.RawMessage(`{"id":42}`), nil
			case "vm.query":
				return json.RawMessage(`[{"id":42,"name":"garm-vm-1","description":"{}","vcpus":2,"memory":4096,"autostart":false,"status":{"state":"STOPPED","domain_state":"SHUTOFF"},"devices":[]}]`), nil
			case "vm.device.create":
				return json.RawMessage(`{"id":99,"vm":42,"order":1001,"attributes":{"dtype":"CDROM","path":"/mnt/Apps/garm-seed-42/seed.iso"}}`), nil
			case "vm.device.query":
				return json.RawMessage(`[{"id":99,"vm":42,"order":1001,"attributes":{"dtype":"CDROM","path":"/mnt/Apps/garm-seed-42/seed.iso"}}]`), nil
			case "vm.device.delete":
				args := params.([]any)
				deletedDeviceID = args[0].(int)
				return json.RawMessage(`true`), nil
			case "pool.dataset.create":
				return json.RawMessage(`{"id":"Apps/garm-seed-42"}`), nil
			case "pool.dataset.query":
				return json.RawMessage(`[{"id":"Apps/garm-seed-42","name":"Apps/garm-seed-42","type":"FILESYSTEM","mountpoint":"/mnt/Apps/garm-seed-42","guid":{"rawvalue":"5951114056050275593","value":"5951114056050275593"},"createtxg":{"rawvalue":"4242","value":"4242"}}]`), nil
			case "pool.dataset.delete":
				args := params.([]any)
				deletedDataset = args[0].(string)
				return json.RawMessage(`true`), nil
			case "vm.start", "vm.stop", "vm.delete":
				return json.RawMessage(`true`), nil
			default:
				return nil, errors.New("unexpected method: " + method)
			}
		},
	}

	store := New(nil, caller)
	ctx := context.Background()

	cloned, err := store.CloneVM(ctx, 10, "garm-vm-1")
	if err != nil || cloned.ID != 42 {
		t.Fatalf("CloneVM failed: %#v err=%v", cloned, err)
	}
	desc := "owned"
	vcpus := 2
	mem := int64(4096)
	autostart := false
	updated, err := store.UpdateVM(ctx, 42, VMUpdateRequest{
		Description: &desc, VCPUs: &vcpus, MemoryMiB: &mem, Autostart: &autostart,
	})
	if err != nil || updated.VCPUs != 2 {
		t.Fatalf("UpdateVM failed: %#v err=%v", updated, err)
	}
	if err := store.CreateVMSeedDataset(ctx, "Apps/garm-seed-42"); err != nil {
		t.Fatalf("CreateVMSeedDataset failed: %v", err)
	}
	ds, err := store.GetDataset(ctx, "Apps/garm-seed-42")
	if err != nil || ds.GUID.Value != "5951114056050275593" || ds.CreateTXG.Value != "4242" {
		t.Fatalf("GetDataset failed: %#v err=%v", ds, err)
	}
	dev, err := store.AttachVMCDROM(ctx, 42, "/mnt/Apps/garm-seed-42/seed.iso")
	if err != nil || dev.ID != 99 {
		t.Fatalf("AttachVMCDROM failed: %#v err=%v", dev, err)
	}
	if err := store.StartVM(ctx, 42); err != nil {
		t.Fatalf("StartVM failed: %v", err)
	}
	if err := store.StopVM(ctx, 42, false); err != nil {
		t.Fatalf("StopVM failed: %v", err)
	}
	if err := store.DetachVMCDROM(ctx, 42, "/mnt/Apps/garm-seed-42/seed.iso"); err != nil || deletedDeviceID != 99 {
		t.Fatalf("DetachVMCDROM failed: deletedDeviceID=%d err=%v", deletedDeviceID, err)
	}
	if err := store.DeleteVMSeedDataset(ctx, "Apps/garm-seed-42"); err != nil || deletedDataset != "Apps/garm-seed-42" {
		t.Fatalf("DeleteVMSeedDataset failed: deletedDataset=%q err=%v", deletedDataset, err)
	}
	if err := store.DeleteVM(ctx, 42); err != nil {
		t.Fatalf("DeleteVM failed: %v", err)
	}

	dupStore := New(nil, &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			return json.RawMessage(`[{"id":1,"name":"garm-vm-1"},{"id":2,"name":"garm-vm-1"}]`), nil
		},
	})
	if _, err := dupStore.GetVMByName(ctx, "garm-vm-1"); !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("expected ErrManagedDrift on duplicate VM, got %v", err)
	}
}
