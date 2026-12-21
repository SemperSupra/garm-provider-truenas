package truenasstore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestCheckVirtSeed(t *testing.T) {
	id := VirtSeedIdentity{"controller", "tank", "42", "guest", "tank/seeds/guest", "123"}
	disk := VirtDeviceSpec{"DISK", "/mnt/tank/seeds/guest", "/opt/garm", true}
	row := VirtSeedObservation{id, disk.Source, true}
	guest := VirtInstanceRecord{ID: "42", Name: "guest", Type: "CONTAINER", Status: "STOPPED"}
	run := func(t *testing.T, device VirtDeviceSpec, rows []VirtSeedObservation, last VirtInstanceRecord, ok bool) {
		t.Helper()
		queries, reads := 0, 0
		store := New(nil, &fakeContainerCaller{reply: func(method string, _ any) (json.RawMessage, error) {
			if method != "virt.instance.query" {
				t.Fatalf("unexpected method %s", method)
			}
			queries++
			if queries == 1 {
				return json.Marshal([]VirtInstanceRecord{guest})
			}
			return json.Marshal([]VirtInstanceRecord{last})
		}})
		err := store.CheckVirtSeed(context.Background(), id, device, func(_ context.Context, ds string) ([]VirtSeedObservation, error) {
			reads++
			if ds != id.Dataset {
				return nil, errors.New("wrong dataset")
			}
			return rows, nil
		})
		if (err == nil) != ok || (ok && (queries != 2 || reads != 1)) {
			t.Fatalf("queries=%d reads=%d err=%v want success=%v", queries, reads, err, ok)
		}
	}
	rows := []VirtSeedObservation{row}
	run(t, disk, rows, guest, true)
	run(t, disk, nil, guest, false)
	run(t, disk, []VirtSeedObservation{row, row}, guest, false)
	for _, change := range []func(*VirtSeedObservation){
		func(r *VirtSeedObservation) { r.Identity.Controller = "other" },
		func(r *VirtSeedObservation) { r.Identity.Pool = "other" },
		func(r *VirtSeedObservation) { r.Identity.InstanceID = "43" },
		func(r *VirtSeedObservation) { r.Identity.Name = "other" },
		func(r *VirtSeedObservation) { r.Identity.Dataset = "tank/other" },
		func(r *VirtSeedObservation) { r.Identity.DatasetGUID = "124" },
		func(r *VirtSeedObservation) { r.Mountpoint = "/mnt/tank/other" },
		func(r *VirtSeedObservation) { r.Mounted = false },
	} {
		bad := row
		change(&bad)
		run(t, disk, []VirtSeedObservation{bad}, guest, false)
	}
	for _, change := range []func(*VirtDeviceSpec){
		func(d *VirtDeviceSpec) { d.Source = "/mnt/tank/other" },
		func(d *VirtDeviceSpec) { d.Destination = "/run/garm" },
		func(d *VirtDeviceSpec) { d.ReadOnly = false },
		func(d *VirtDeviceSpec) { d.DevType = "NIC" },
	} {
		bad := disk
		change(&bad)
		run(t, bad, rows, guest, false)
	}
	changed := guest
	changed.ID = "43"
	run(t, disk, rows, changed, false)
	changed = guest
	changed.Status = "RUNNING"
	run(t, disk, rows, changed, false)
}
