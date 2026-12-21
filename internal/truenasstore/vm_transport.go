package truenasstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

// VMStatus represents the nested status field returned by TrueNAS vm.query.
type VMStatus struct {
	State       string `json:"state"`
	DomainState string `json:"domain_state"`
}

// VMDeviceAttributes holds the subset of vm.device attributes used by CDROM seed attachment.
type VMDeviceAttributes struct {
	DType string `json:"dtype"`
	Path  string `json:"path,omitempty"`
}

// VMDeviceRecord models an entry in vm.device.query or VMRecord.Devices.
type VMDeviceRecord struct {
	ID         int                `json:"id"`
	VM         int                `json:"vm"`
	Order      int                `json:"order"`
	Attributes VMDeviceAttributes `json:"attributes"`
}

// VMRecord models the TrueNAS vm.query payload.
type VMRecord struct {
	ID          int              `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	VCPUs       int              `json:"vcpus"`
	MemoryMiB   int64            `json:"memory"`
	Autostart   bool             `json:"autostart"`
	Status      VMStatus         `json:"status"`
	Devices     []VMDeviceRecord `json:"devices"`
}

// VMUpdateRequest models vm.update fields managed by the provider.
type VMUpdateRequest struct {
	Description *string `json:"description,omitempty"`
	VCPUs       *int    `json:"vcpus,omitempty"`
	MemoryMiB   *int64  `json:"memory,omitempty"`
	Autostart   *bool   `json:"autostart,omitempty"`
}

// GetVMByName queries vm.query by exact name and fails closed on ambiguity.
func (s *Store) GetVMByName(ctx context.Context, name string) (VMRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VMRecord{}, err
	}
	if strings.TrimSpace(name) == "" {
		return VMRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.callDirect(ctx, "vm.query", []any{
		[][]any{{"name", "=", name}},
	})
	if err != nil {
		return VMRecord{}, err
	}
	var items []VMRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return VMRecord{}, fmt.Errorf("decode vm.query by name: %w", err)
	}
	if len(items) == 0 {
		return VMRecord{}, provider.ErrNotFound
	}
	if len(items) > 1 {
		return VMRecord{}, fmt.Errorf("multiple VMs returned for %q: %w", name, provider.ErrManagedDrift)
	}
	if items[0].Name != name || items[0].ID <= 0 {
		return VMRecord{}, provider.ErrManagedDrift
	}
	return items[0], nil
}

// GetVM queries vm.query by exact numeric ID and fails closed on missing/ambiguous results.
func (s *Store) GetVM(ctx context.Context, id int) (VMRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VMRecord{}, err
	}
	if id <= 0 {
		return VMRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.callDirect(ctx, "vm.query", []any{
		[][]any{{"id", "=", id}},
	})
	if err != nil {
		return VMRecord{}, err
	}
	var items []VMRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return VMRecord{}, fmt.Errorf("decode vm.query by id: %w", err)
	}
	if len(items) == 0 {
		return VMRecord{}, provider.ErrNotFound
	}
	if len(items) > 1 || items[0].ID != id {
		return VMRecord{}, provider.ErrManagedDrift
	}
	return items[0], nil
}

// ListVMs queries all vm.query entries.
func (s *Store) ListVMs(ctx context.Context) ([]VMRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return nil, err
	}
	raw, err := s.callDirect(ctx, "vm.query", nil)
	if err != nil {
		return nil, err
	}
	var items []VMRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("decode vm.query list: %w", err)
	}
	return items, nil
}

// CloneVM invokes vm.clone(templateID, name) and reads back the cloned VM by exact name.
func (s *Store) CloneVM(ctx context.Context, templateID int, name string) (VMRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VMRecord{}, err
	}
	if templateID <= 0 || strings.TrimSpace(name) == "" {
		return VMRecord{}, provider.ErrManagedDrift
	}
	if _, err := s.callDirect(ctx, "vm.clone", []any{templateID, name}); err != nil {
		return VMRecord{}, fmt.Errorf("vm.clone %d -> %q: %w", templateID, name, err)
	}
	return s.GetVMByName(ctx, name)
}

// UpdateVM invokes vm.update for the exact VM ID.
func (s *Store) UpdateVM(ctx context.Context, id int, req VMUpdateRequest) (VMRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VMRecord{}, err
	}
	if id <= 0 {
		return VMRecord{}, provider.ErrManagedDrift
	}
	if _, err := s.callDirect(ctx, "vm.update", []any{id, req}); err != nil {
		return VMRecord{}, fmt.Errorf("vm.update %d: %w", id, err)
	}
	return s.GetVM(ctx, id)
}

// StartVM invokes vm.start for the exact VM ID.
func (s *Store) StartVM(ctx context.Context, id int) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if id <= 0 {
		return provider.ErrManagedDrift
	}
	_, err := s.callDirect(ctx, "vm.start", []any{id, map[string]any{}})
	return err
}

// StopVM invokes vm.stop for the exact VM ID.
// When force is false, force_after_timeout is enabled so a wedged guest does not remain RUNNING.
func (s *Store) StopVM(ctx context.Context, id int, force bool) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if id <= 0 {
		return provider.ErrManagedDrift
	}
	opts := map[string]any{"force": force}
	if !force {
		opts["force_after_timeout"] = true
	}
	_, err := s.caller.CallAndWait(ctx, "vm.stop", []any{id, opts})
	return err
}

// DeleteVM invokes vm.delete with zvols=true so the cloned boot ZVOL is removed cleanly.
func (s *Store) DeleteVM(ctx context.Context, id int) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if id <= 0 {
		return provider.ErrManagedDrift
	}
	_, err := s.callDirect(ctx, "vm.delete", []any{id, map[string]any{"zvols": true, "force": false}})
	return err
}

// AttachVMCDROM attaches an ISO path as a CDROM vm.device to the exact VM ID.
func (s *Store) AttachVMCDROM(ctx context.Context, vmID int, isoPath string) (VMDeviceRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VMDeviceRecord{}, err
	}
	if vmID <= 0 || !strings.HasPrefix(isoPath, "/") {
		return VMDeviceRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.callDirect(ctx, "vm.device.create", []any{map[string]any{
		"vm": vmID,
		"attributes": map[string]any{
			"dtype": "CDROM",
			"path":  isoPath,
		},
	}})
	if err != nil {
		return VMDeviceRecord{}, fmt.Errorf("vm.device.create CDROM on vm %d: %w", vmID, err)
	}
	var dev VMDeviceRecord
	if err := json.Unmarshal(raw, &dev); err != nil {
		return VMDeviceRecord{}, fmt.Errorf("decode vm.device.create: %w", err)
	}
	if dev.ID <= 0 || dev.VM != vmID {
		return VMDeviceRecord{}, provider.ErrManagedDrift
	}
	return dev, nil
}

// DetachVMCDROM removes every CDROM device on vmID matching isoPath without deleting zvols.
func (s *Store) DetachVMCDROM(ctx context.Context, vmID int, isoPath string) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if vmID <= 0 || strings.TrimSpace(isoPath) == "" {
		return provider.ErrManagedDrift
	}
	raw, err := s.callDirect(ctx, "vm.device.query", []any{
		[][]any{{"vm", "=", vmID}},
	})
	if err != nil {
		return err
	}
	var devices []VMDeviceRecord
	if err := json.Unmarshal(raw, &devices); err != nil {
		return fmt.Errorf("decode vm.device.query: %w", err)
	}
	for _, dev := range devices {
		if dev.Attributes.DType == "CDROM" && dev.Attributes.Path == isoPath {
			if _, err := s.callDirect(ctx, "vm.device.delete", []any{
				dev.ID,
				map[string]any{"zvol": false, "raw_file": false, "force": false},
			}); err != nil {
				return fmt.Errorf("vm.device.delete %d: %w", dev.ID, err)
			}
		}
	}
	return nil
}

// DatasetPropValue models a TrueNAS pool.dataset property object when extra.properties is requested.
type DatasetPropValue struct {
	RawValue string `json:"rawvalue"`
	Value    string `json:"value"`
}

// DatasetRecord models a TrueNAS pool.dataset.query entry with ZFS GUID and createtxg.
type DatasetRecord struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Type       string           `json:"type"`
	Mountpoint string           `json:"mountpoint"`
	GUID       DatasetPropValue `json:"guid"`
	CreateTXG  DatasetPropValue `json:"createtxg"`
}

// GetDataset queries pool.dataset.query by exact ID with ZFS guid and createtxg properties.
func (s *Store) GetDataset(ctx context.Context, dataset string) (DatasetRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return DatasetRecord{}, err
	}
	if strings.TrimSpace(dataset) == "" {
		return DatasetRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.callDirect(ctx, "pool.dataset.query", []any{
		[][]any{{"id", "=", dataset}},
		map[string]any{
			"extra": map[string]any{
				"properties": []string{"guid", "createtxg"},
			},
		},
	})
	if err != nil {
		return DatasetRecord{}, err
	}
	var items []DatasetRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return DatasetRecord{}, fmt.Errorf("decode pool.dataset.query: %w", err)
	}
	if len(items) == 0 {
		return DatasetRecord{}, provider.ErrNotFound
	}
	if len(items) > 1 || items[0].ID != dataset || strings.TrimSpace(items[0].GUID.Value) == "" {
		return DatasetRecord{}, provider.ErrManagedDrift
	}
	return items[0], nil
}

// CreateVMSeedDataset creates a per-runner filesystem dataset for NoCloud seed staging.
func (s *Store) CreateVMSeedDataset(ctx context.Context, dataset string) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if strings.TrimSpace(dataset) == "" {
		return provider.ErrManagedDrift
	}
	_, err := s.callDirect(ctx, "pool.dataset.create", []any{map[string]any{
		"name": dataset,
		"type": "FILESYSTEM",
	}})
	return err
}

// DeleteVMSeedDataset removes a per-runner NoCloud seed dataset.
func (s *Store) DeleteVMSeedDataset(ctx context.Context, dataset string) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if strings.TrimSpace(dataset) == "" {
		return provider.ErrManagedDrift
	}
	_, err := s.callDirect(ctx, "pool.dataset.delete", []any{
		dataset,
		map[string]any{"recursive": false, "force": false},
	})
	return err
}
