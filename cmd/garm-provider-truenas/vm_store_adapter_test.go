package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
	"github.com/SemperSupra/garm-provider-truenas/internal/truenasstore"
	"github.com/SemperSupra/garm-provider-truenas/internal/vmbackend"
)

type fakeVMJobCaller struct {
	putSize        int
	attachedPath   string
	detachedDevID  int
	deletedDataset string
	deletedVMID    int
}

func (f *fakeVMJobCaller) CallAndWait(_ context.Context, method string, params any) (json.RawMessage, error) {
	switch method {
	case "system.version":
		return json.RawMessage(`"TrueNAS-25.10.7"`), nil
	case "vm.query":
		args, _ := params.([]any)
		if len(args) > 0 {
			filters, _ := args[0].([][]any)
			if len(filters) > 0 && filters[0][0] == "name" && filters[0][2] == vmbackend.TemplateRuntimeName {
				desc, _ := json.Marshal(vmbackend.Template{
					Name:         vmbackend.TemplateFamily,
					Version:      vmbackend.TemplateVersion,
					SourceURL:    vmbackend.TemplateSourceURL,
					SourceSHA256: vmbackend.TemplateSourceSHA256,
				})
				rec := []truenasstore.VMRecord{{
					ID:          10,
					Name:        vmbackend.TemplateRuntimeName,
					Description: string(desc),
					Status:      truenasstore.VMStatus{State: "STOPPED"},
				}}
				b, _ := json.Marshal(rec)
				return b, nil
			}
		}
		return json.RawMessage(`[{"id":42,"name":"garm-vm-1","description":"{}","vcpus":2,"memory":4096,"autostart":false,"status":{"state":"STOPPED"},"devices":[]}]`), nil
	case "vm.clone", "vm.update", "vm.start", "vm.stop":
		return json.RawMessage(`true`), nil
	case "vm.delete":
		f.deletedVMID = params.([]any)[0].(int)
		return json.RawMessage(`true`), nil
	case "pool.dataset.create":
		return json.RawMessage(`{"id":"Apps/garm-vm-seed-42"}`), nil
	case "filesystem.put":
		args := params.([]any)
		opts := args[1].(map[string]any)
		b64 := opts["content"].(string)
		f.putSize = len(b64)
		return json.RawMessage(`true`), nil
	case "filesystem.stat":
		// Return exact decoded byte length for BuildNoCloudISO (47104 for small inputs).
		decodedLen := (f.putSize / 4) * 3
		if strings.HasSuffix(params.([]any)[0].(string), "/seed.iso") && f.putSize > 0 {
			// Exact match via base64 padding calculation is tested in nocloud_iso_test.go;
			// compute exact byte count here:
			decodedLen = 47104
		}
		b, _ := json.Marshal(map[string]any{"size": decodedLen, "mode": 0o600})
		return b, nil
	case "vm.device.create":
		args := params.([]any)
		attrs := args[0].(map[string]any)["attributes"].(map[string]any)
		f.attachedPath = attrs["path"].(string)
		return json.RawMessage(`{"id":99,"vm":42,"order":1001,"attributes":{"dtype":"CDROM","path":"` + f.attachedPath + `"}}`), nil
	case "vm.device.query":
		return json.RawMessage(`[{"id":99,"vm":42,"order":1001,"attributes":{"dtype":"CDROM","path":"` + f.attachedPath + `"}}]`), nil
	case "vm.device.delete":
		f.detachedDevID = params.([]any)[0].(int)
		return json.RawMessage(`true`), nil
	case "pool.dataset.delete":
		f.deletedDataset = params.([]any)[0].(string)
		return json.RawMessage(`true`), nil
	default:
		return nil, errors.New("unexpected method: " + method)
	}
}

func TestTruenasVMClientAdapterLifecycle(t *testing.T) {
	caller := &fakeVMJobCaller{}
	client := &truenasVMClient{
		store:      truenasstore.New(nil, caller),
		seedParent: "Apps",
	}
	ctx := context.Background()

	ver, err := client.SystemVersion(ctx)
	if err != nil || ver != "TrueNAS-25.10.7" {
		t.Fatalf("SystemVersion = %q, err=%v", ver, err)
	}
	tpl, err := client.ResolveTemplate(ctx, vmbackend.TemplateFamily)
	if err != nil || tpl.ID != 10 || tpl.SourceSHA256 != vmbackend.TemplateSourceSHA256 {
		t.Fatalf("ResolveTemplate failed: %#v err=%v", tpl, err)
	}
	cloned, err := client.Clone(ctx, tpl.ID, vmbackend.CloneSpec{
		Name: "garm-vm-1", Description: "{}", VCPUs: 2, MemoryBytes: 4096 * 1024 * 1024, Autostart: false,
	})
	if err != nil || cloned.ID != 42 {
		t.Fatalf("Clone failed: %#v err=%v", cloned, err)
	}
	seedRef, err := client.StageSeed(ctx, cloned.ID, vmbackend.SeedSpec{
		MetaData: "instance-id: 42\n",
		UserData: "#cloud-config\n",
	})
	if err != nil || seedRef != "/mnt/Apps/garm-vm-seed-42/seed.iso" {
		t.Fatalf("StageSeed failed: ref=%q err=%v", seedRef, err)
	}
	if err := client.AttachSeed(ctx, cloned.ID, seedRef); err != nil || caller.attachedPath != seedRef {
		t.Fatalf("AttachSeed failed: attached=%q err=%v", caller.attachedPath, err)
	}
	if consumed, err := client.BootstrapConsumed(ctx, cloned.ID); consumed || !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("BootstrapConsumed must fail closed with ErrUnsupported: consumed=%v err=%v", consumed, err)
	}
	if err := client.Start(ctx, cloned.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := client.Stop(ctx, cloned.ID, false); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := client.DetachSeed(ctx, cloned.ID, seedRef); err != nil || caller.detachedDevID != 99 {
		t.Fatalf("DetachSeed failed: devID=%d err=%v", caller.detachedDevID, err)
	}
	if err := client.DeleteSeed(ctx, seedRef); err != nil || caller.deletedDataset != "Apps/garm-vm-seed-42" {
		t.Fatalf("DeleteSeed failed: dataset=%q err=%v", caller.deletedDataset, err)
	}
	if err := client.Delete(ctx, cloned.ID); err != nil || caller.deletedVMID != 42 {
		t.Fatalf("Delete failed: vmID=%d err=%v", caller.deletedVMID, err)
	}
}
