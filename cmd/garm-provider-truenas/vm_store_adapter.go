package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
	"github.com/SemperSupra/garm-provider-truenas/internal/truenasstore"
	"github.com/SemperSupra/garm-provider-truenas/internal/vmbackend"
)

// truenasVMClient adapts truenasstore.Store's classic vm-v1 RPC methods to vmbackend.Client.
type truenasVMClient struct {
	store          *truenasstore.Store
	seedParent     string
	cachedTemplate *vmbackend.Template
}

var _ vmbackend.Client = (*truenasVMClient)(nil)

func (c *truenasVMClient) SystemVersion(ctx context.Context) (string, error) {
	return c.store.ContainerSystemVersion(ctx)
}

func (c *truenasVMClient) ResolveTemplate(ctx context.Context, family string) (vmbackend.Template, error) {
	if c.cachedTemplate != nil {
		return *c.cachedTemplate, nil
	}
	rec, err := c.store.GetVMByName(ctx, vmbackend.TemplateRuntimeName)
	if err != nil {
		return vmbackend.Template{}, err
	}
	var tpl vmbackend.Template
	if err := json.Unmarshal([]byte(rec.Description), &tpl); err != nil {
		return vmbackend.Template{}, fmt.Errorf("template %q metadata drift: %w", rec.Name, provider.ErrManagedDrift)
	}
	tpl.ID = rec.ID
	tpl.RuntimeName = rec.Name
	if tpl.Name == "" {
		tpl.Name = family
	}
	c.cachedTemplate = &tpl
	return tpl, nil
}

func (c *truenasVMClient) GetByName(ctx context.Context, name string) (vmbackend.VM, error) {
	rec, err := c.store.GetVMByName(ctx, name)
	if err != nil {
		return vmbackend.VM{}, err
	}
	return c.toBackendVM(ctx, rec), nil
}

func (c *truenasVMClient) Get(ctx context.Context, id int) (vmbackend.VM, error) {
	rec, err := c.store.GetVM(ctx, id)
	if err != nil {
		return vmbackend.VM{}, err
	}
	return c.toBackendVM(ctx, rec), nil
}

func (c *truenasVMClient) List(ctx context.Context) ([]vmbackend.VM, error) {
	recs, err := c.store.ListVMs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]vmbackend.VM, 0, len(recs))
	for _, rec := range recs {
		out = append(out, c.toBackendVM(ctx, rec))
	}
	return out, nil
}

func (c *truenasVMClient) Clone(ctx context.Context, templateID int, spec vmbackend.CloneSpec) (vmbackend.VM, error) {
	cloned, err := c.store.CloneVM(ctx, templateID, spec.Name)
	if err != nil {
		return vmbackend.VM{}, err
	}
	memMiB := spec.MemoryBytes / (1024 * 1024)
	updated, err := c.store.UpdateVM(ctx, cloned.ID, truenasstore.VMUpdateRequest{
		Description: &spec.Description,
		VCPUs:       &spec.VCPUs,
		MemoryMiB:   &memMiB,
		Autostart:   &spec.Autostart,
	})
	if err != nil {
		return vmbackend.VM{}, err
	}
	return c.toBackendVM(ctx, updated), nil
}

func (c *truenasVMClient) StageSeed(ctx context.Context, vmID int, spec vmbackend.SeedSpec) (string, error) {
	parent := strings.Trim(c.seedParent, "/")
	if parent == "" {
		return "", fmt.Errorf("VM seed parent dataset is required: %w", provider.ErrUnsupported)
	}
	isoBytes, err := truenasstore.BuildNoCloudISO([]byte(spec.MetaData), []byte(spec.UserData))
	if err != nil {
		return "", fmt.Errorf("build NoCloud ISO: %w", err)
	}
	dataset := fmt.Sprintf("%s/garm-vm-seed-%d", parent, vmID)
	if err := c.store.CreateVMSeedDataset(ctx, dataset); err != nil {
		return "", err
	}
	isoPath := "/mnt/" + dataset + "/seed.iso"
	if err := c.store.PutContainerFile(ctx, isoPath, isoBytes, 0o600); err != nil {
		return "", err
	}
	st, err := c.store.StatContainerFile(ctx, isoPath)
	if err != nil {
		return "", fmt.Errorf("stat staged NoCloud ISO: %w", err)
	}
	if st.Size != int64(len(isoBytes)) {
		return "", fmt.Errorf("staged NoCloud ISO size %d != %d: %w", st.Size, len(isoBytes), provider.ErrManagedDrift)
	}
	return isoPath, nil
}

func (c *truenasVMClient) AttachSeed(ctx context.Context, vmID int, ref string) error {
	_, err := c.store.AttachVMCDROM(ctx, vmID, ref)
	return err
}

func (c *truenasVMClient) DetachSeed(ctx context.Context, vmID int, ref string) error {
	return c.store.DetachVMCDROM(ctx, vmID, ref)
}

func (c *truenasVMClient) DeleteSeed(ctx context.Context, ref string) error {
	dataset := strings.TrimPrefix(strings.TrimSuffix(ref, "/seed.iso"), "/mnt/")
	if dataset == "" || dataset == ref {
		return provider.ErrManagedDrift
	}
	return c.store.DeleteVMSeedDataset(ctx, dataset)
}

func (c *truenasVMClient) BootstrapConsumed(context.Context, int) (bool, error) {
	return false, fmt.Errorf("VM serial bootstrap consumption probe not yet qualified: %w", provider.ErrUnsupported)
}

func (c *truenasVMClient) Start(ctx context.Context, id int) error {
	return c.store.StartVM(ctx, id)
}

func (c *truenasVMClient) Stop(ctx context.Context, id int, force bool) error {
	return c.store.StopVM(ctx, id, force)
}

func (c *truenasVMClient) Delete(ctx context.Context, id int) error {
	return c.store.DeleteVM(ctx, id)
}

func (c *truenasVMClient) toBackendVM(ctx context.Context, rec truenasstore.VMRecord) vmbackend.VM {
	var seedRef string
	var hasClonedTemplateZVOL bool
	for _, dev := range rec.Devices {
		if dev.Attributes.DType == "CDROM" && strings.HasSuffix(dev.Attributes.Path, "/seed.iso") {
			seedRef = dev.Attributes.Path
		}
		if dev.Attributes.DType == "DISK" &&
			strings.HasPrefix(dev.Attributes.Path, "/dev/zvol/") &&
			strings.Contains(dev.Attributes.Path, "/"+vmbackend.TemplateRuntimeName+"_") {
			hasClonedTemplateZVOL = true
		}
	}
	var tpl vmbackend.Template
	if hasClonedTemplateZVOL {
		if resolved, err := c.ResolveTemplate(ctx, vmbackend.TemplateFamily); err == nil {
			tpl = resolved
		}
	}
	return vmbackend.VM{
		ID:          rec.ID,
		Name:        rec.Name,
		Description: rec.Description,
		State:       rec.Status.State,
		Autostart:   rec.Autostart,
		VCPUs:       rec.VCPUs,
		MemoryBytes: rec.MemoryMiB * 1024 * 1024,
		Template:    tpl,
		SeedRef:     seedRef,
	}
}
