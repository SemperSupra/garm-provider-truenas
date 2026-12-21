package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

func TestCheckVirtSeedAndAttachVerifiedVirtSeed(t *testing.T) {
	var addedDev bool
	caller := &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			switch method {
			case "virt.instance.query":
				return json.RawMessage(`[{"id":"garm-v1","name":"garm-v1","type":"CONTAINER","status":"STOPPED","autostart":false}]`), nil
			case "pool.dataset.query":
				return json.RawMessage(`[{"id":"Apps/garm-seed-1","name":"Apps/garm-seed-1","type":"FILESYSTEM","mountpoint":"/mnt/Apps/garm-seed-1","guid":{"rawvalue":"9988776655","value":"9988776655"},"createtxg":{"rawvalue":"101","value":"101"}}]`), nil
			case "virt.instance.device_add":
				addedDev = true
				return json.RawMessage(`null`), nil
			default:
				return nil, errors.New("unexpected method: " + method)
			}
		},
	}

	store := New(nil, caller)
	ctx := context.Background()
	want := VirtSeedIdentity{
		Controller:  "ctrl-1",
		Pool:        "Apps",
		InstanceID:  "garm-v1",
		Name:        "garm-v1",
		Dataset:     "Apps/garm-seed-1",
		DatasetGUID: "9988776655",
	}
	dev := VirtDeviceSpec{
		DevType:     "DISK",
		Source:      "/mnt/Apps/garm-seed-1",
		Destination: "/opt/garm",
		ReadOnly:    true,
	}

	if err := store.AttachVerifiedVirtSeed(ctx, want, dev); err != nil || !addedDev {
		t.Fatalf("AttachVerifiedVirtSeed failed: added=%v err=%v", addedDev, err)
	}

	// Mismatched ZFS GUID must fail closed with ErrManagedDrift.
	badGUID := want
	badGUID.DatasetGUID = "1111111111"
	if err := store.AttachVerifiedVirtSeed(ctx, badGUID, dev); !errors.Is(err, provider.ErrManagedDrift) {
		t.Fatalf("expected ErrManagedDrift on ZFS GUID mismatch, got %v", err)
	}

	// /run/garm target path must be rejected fail-closed.
	badDest := dev
	badDest.Destination = "/run/garm"
	if err := store.AttachVerifiedVirtSeed(ctx, want, badDest); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for /run/garm destination, got %v", err)
	}
}
