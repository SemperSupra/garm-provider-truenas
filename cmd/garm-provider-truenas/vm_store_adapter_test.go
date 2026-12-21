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

func TestVMManagerWithTruenasVMClientEndToEnd(t *testing.T) {
	var vmExists bool
	var vmName string
	var vmDesc string
	var vmState = "STOPPED"
	var vmVCPUs int
	var vmMemMiB int64
	var attachedISO string
	var putBytes int

	caller := &fakeContainerCallerAdapter{
		fn: func(method string, params any) (json.RawMessage, error) {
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
						b, _ := json.Marshal([]truenasstore.VMRecord{{
							ID:          21,
							Name:        vmbackend.TemplateRuntimeName,
							Description: string(desc),
							Status:      truenasstore.VMStatus{State: "STOPPED"},
						}})
						return b, nil
					}
				}
				if !vmExists {
					return json.RawMessage(`[]`), nil
				}
				devs := []truenasstore.VMDeviceRecord{{
					ID:         1,
					VM:         42,
					Attributes: truenasstore.VMDeviceAttributes{DType: "DISK", Path: "/dev/zvol/Apps/" + vmbackend.TemplateRuntimeName + "_clone"},
				}}
				if attachedISO != "" {
					devs = append(devs, truenasstore.VMDeviceRecord{
						ID:         99,
						VM:         42,
						Attributes: truenasstore.VMDeviceAttributes{DType: "CDROM", Path: attachedISO},
					})
				}
				b, _ := json.Marshal([]truenasstore.VMRecord{{
					ID:          42,
					Name:        vmName,
					Description: vmDesc,
					VCPUs:       vmVCPUs,
					MemoryMiB:   vmMemMiB,
					Autostart:   false,
					Status:      truenasstore.VMStatus{State: vmState},
					Devices:     devs,
				}})
				return b, nil
			case "vm.clone":
				vmExists = true
				vmName = params.([]any)[1].(string)
				vmState = "STOPPED"
				return json.RawMessage(`42`), nil
			case "vm.update":
				req := params.([]any)[1].(truenasstore.VMUpdateRequest)
				if req.Description != nil {
					vmDesc = *req.Description
				}
				if req.VCPUs != nil {
					vmVCPUs = *req.VCPUs
				}
				if req.MemoryMiB != nil {
					vmMemMiB = *req.MemoryMiB
				}
				return json.RawMessage(`true`), nil
			case "pool.dataset.create", "pool.dataset.delete":
				return json.RawMessage(`true`), nil
			case "filesystem.put":
				b64 := params.([]any)[1].(map[string]any)["content"].(string)
				putBytes = (len(b64) / 4) * 3
				return json.RawMessage(`true`), nil
			case "filesystem.stat":
				// BuildNoCloudISO returns sector-aligned bytes (multiple of 2048); adjust for base64 padding if any.
				sz := (putBytes / 2048) * 2048
				b, _ := json.Marshal(map[string]any{"size": sz, "mode": 0o600})
				return b, nil
			case "vm.device.create":
				attrs := params.([]any)[0].(map[string]any)["attributes"].(map[string]any)
				attachedISO = attrs["path"].(string)
				return json.RawMessage(`{"id":99,"vm":42,"attributes":{"dtype":"CDROM","path":"` + attachedISO + `"}}`), nil
			case "vm.device.query":
				if attachedISO == "" {
					return json.RawMessage(`[]`), nil
				}
				return json.RawMessage(`[{"id":99,"vm":42,"attributes":{"dtype":"CDROM","path":"` + attachedISO + `"}}]`), nil
			case "vm.device.delete":
				attachedISO = ""
				return json.RawMessage(`true`), nil
			case "vm.start":
				vmState = "RUNNING"
				return json.RawMessage(`true`), nil
			case "vm.stop":
				vmState = "STOPPED"
				return json.RawMessage(`true`), nil
			case "vm.delete":
				vmExists = false
				return json.RawMessage(`true`), nil
			default:
				return nil, errors.New("unexpected method: " + method)
			}
		},
	}

	mgr, err := vmbackend.New(&truenasVMClient{store: truenasstore.New(nil, caller), seedParent: "Apps"}, "ctrl-1", "TrueNAS-25.10.7")
	if err != nil {
		t.Fatalf("vmbackend.New failed: %v", err)
	}
	ctx := context.Background()
	inst, err := mgr.Create(ctx, provider.Bootstrap{
		Name:        "runner-1",
		OSType:      "linux",
		Arch:        "amd64",
		Flavor:      vmbackend.FlavorLinuxGeneral,
		PoolID:      "pool-1",
		CallbackURL: "https://garm.example.invalid/cb",
		MetadataURL: "https://garm.example.invalid/meta",
		Token:       "tok-secret",
	})
	if err != nil || inst.ProviderID != "vm:42" || inst.Status != "running" {
		t.Fatalf("Create failed: %#v err=%v", inst, err)
	}
	if _, err := mgr.Get(ctx, inst.ProviderID); err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if err := mgr.Stop(ctx, inst.ProviderID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := mgr.Delete(ctx, inst.ProviderID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
}

type fakeContainerCallerAdapter struct {
	fn func(method string, params any) (json.RawMessage, error)
}

func (f *fakeContainerCallerAdapter) CallAndWait(_ context.Context, method string, params any) (json.RawMessage, error) {
	return f.fn(method, params)
}
