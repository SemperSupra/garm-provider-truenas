package truenasstore

import (
	"context"
	"path"
	"strings"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

// VirtSeedIdentity comes from provider allocation state, never a create request.
type VirtSeedIdentity struct {
	Controller, Pool, InstanceID, Name, Dataset, DatasetGUID string
}

// VirtSeedObservation comes from an independent native pool.dataset.query inventory read.
type VirtSeedObservation struct {
	Identity   VirtSeedIdentity
	CreateTXG  string
	Mountpoint string
	Mounted    bool
}

// CheckVirtSeed checks a proposed device against a stopped guest and a unique
// inventory row. It does not attach devices or issue reusable authorization.
func (s *Store) CheckVirtSeed(ctx context.Context, want VirtSeedIdentity, device VirtDeviceSpec,
	read func(context.Context, string) ([]VirtSeedObservation, error),
) error {
	for _, value := range []string{want.Controller, want.Pool, want.InstanceID, want.Name, want.DatasetGUID} {
		if strings.TrimSpace(value) != value || value == "" || strings.ContainsAny(value, "/\\\x00") || value == "." || value == ".." {
			return provider.ErrUnsupported
		}
	}
	ds := want.Dataset
	if read == nil || !strings.HasPrefix(ds, want.Pool+"/") || path.Clean(ds) != ds || strings.ContainsAny(ds, "@#\\\x00") {
		return provider.ErrUnsupported
	}
	source := "/mnt/" + ds
	if device != (VirtDeviceSpec{DevType: "DISK", Source: source, Destination: "/opt/garm", ReadOnly: true}) {
		return provider.ErrUnsupported
	}
	checkGuest := func() error {
		got, err := s.GetVirtInstanceByName(ctx, want.Name)
		if err != nil {
			return err
		}
		if got.ID != want.InstanceID || got.Type != "CONTAINER" || got.Status != "STOPPED" || got.Autostart {
			return provider.ErrManagedDrift
		}
		return nil
	}
	if err := checkGuest(); err != nil {
		return err
	}
	rows, err := read(ctx, ds)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].Identity != want || !rows[0].Mounted || rows[0].Mountpoint != source {
		return provider.ErrManagedDrift
	}
	return checkGuest()
}

// ReadVirtSeedDataset queries native TrueNAS pool.dataset.query (with ZFS guid and createtxg)
// and binds the observed dataset record to the caller's expected allocation identity.
func (s *Store) ReadVirtSeedDataset(ctx context.Context, expected VirtSeedIdentity) ([]VirtSeedObservation, error) {
	ds, err := s.GetDataset(ctx, expected.Dataset)
	if err != nil {
		return nil, err
	}
	observed := expected
	observed.DatasetGUID = ds.GUID.Value
	return []VirtSeedObservation{{
		Identity:   observed,
		CreateTXG:  ds.CreateTXG.Value,
		Mountpoint: ds.Mountpoint,
		Mounted:    ds.Type == "FILESYSTEM" && strings.TrimSpace(ds.Mountpoint) == "/mnt/"+expected.Dataset,
	}}, nil
}

// AttachVerifiedVirtSeed validates the stopped guest and native dataset inventory
// via CheckVirtSeed and attaches the DISK device via virt.instance.device_add.
func (s *Store) AttachVerifiedVirtSeed(ctx context.Context, want VirtSeedIdentity, device VirtDeviceSpec) error {
	if err := s.CheckVirtSeed(ctx, want, device, func(ctx context.Context, _ string) ([]VirtSeedObservation, error) {
		return s.ReadVirtSeedDataset(ctx, want)
	}); err != nil {
		return err
	}
	return s.AddVirtDevice(ctx, want.InstanceID, device)
}
