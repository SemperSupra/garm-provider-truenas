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

// VirtSeedObservation must come from an independent dataset inventory.
type VirtSeedObservation struct {
	Identity   VirtSeedIdentity
	Mountpoint string
	Mounted    bool
}

// CheckVirtSeed checks a proposed device against a stopped guest and a unique
// inventory row. It does not attach devices or issue reusable authorization.
// The caller must supply trusted allocation state and a fresh inventory reader.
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
