package truenasstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

// VirtImageChoice describes an entry from TrueNAS 25.10.7 virt.instance.image_choices.
type VirtImageChoice struct {
	Label         string   `json:"label"`
	OS            string   `json:"os"`
	Release       string   `json:"release"`
	Archs         []string `json:"archs"`
	Variant       string   `json:"variant"`
	InstanceTypes []string `json:"instance_types"`
}

// VirtInstanceRecord is the normalized TrueNAS 25.10.7 virt.instance.query payload.
type VirtInstanceRecord struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Status      string            `json:"status"`
	Autostart   bool              `json:"autostart"`
	CPU         string            `json:"cpu"`
	Memory      int64             `json:"memory"`
	Environment map[string]string `json:"environment,omitempty"`
	UsernsIDMap json.RawMessage   `json:"userns_idmap,omitempty"`
}

// VirtDeviceSpec models a device entry in virt.instance.create / device_add / device_list.
type VirtDeviceSpec struct {
	Name        string `json:"name,omitempty"`
	DevType     string `json:"dev_type"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination,omitempty"`
	ReadOnly    bool   `json:"readonly,omitempty"`
}

// VirtInstanceCreateRequest models the supported virt.instance.create arguments for CONTAINER.
type VirtInstanceCreateRequest struct {
	Name         string            `json:"name"`
	Image        string            `json:"image"`
	InstanceType string            `json:"instance_type"`
	Autostart    bool              `json:"autostart"`
	CPU          string            `json:"cpu,omitempty"`
	Memory       int64             `json:"memory,omitempty"`
	Environment  map[string]string `json:"environment,omitempty"`
	Devices      []VirtDeviceSpec  `json:"devices,omitempty"`
}

// VirtInstanceUpdateRequest models virt.instance.update arguments (such as scrubbing environment).
type VirtInstanceUpdateRequest struct {
	Environment map[string]string `json:"environment"`
}

// ResolveVirtContainerImage verifies that imageName exists in virt.instance.image_choices
// and supports CONTAINER on amd64.
func (s *Store) ResolveVirtContainerImage(ctx context.Context, imageName string) (VirtImageChoice, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VirtImageChoice{}, err
	}
	if strings.TrimSpace(imageName) == "" {
		return VirtImageChoice{}, provider.ErrUnsupported
	}
	raw, err := s.callDirect(ctx, "virt.instance.image_choices", nil)
	if err != nil {
		return VirtImageChoice{}, fmt.Errorf("query virt.instance.image_choices: %w", err)
	}
	var choices map[string]VirtImageChoice
	if err := json.Unmarshal(raw, &choices); err != nil {
		return VirtImageChoice{}, fmt.Errorf("decode virt.instance.image_choices: %w", err)
	}
	choice, ok := choices[imageName]
	if !ok {
		return VirtImageChoice{}, fmt.Errorf("virt image %q not found: %w", imageName, provider.ErrNotFound)
	}
	if !slices.Contains(choice.InstanceTypes, "CONTAINER") || !slices.Contains(choice.Archs, "amd64") {
		return VirtImageChoice{}, fmt.Errorf("virt image %q does not support amd64 CONTAINER: %w", imageName, provider.ErrUnsupported)
	}
	return choice, nil
}

// GetVirtInstanceByName queries virt.instance.query by exact name and fails closed on ambiguity.
func (s *Store) GetVirtInstanceByName(ctx context.Context, name string) (VirtInstanceRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VirtInstanceRecord{}, err
	}
	if strings.TrimSpace(name) == "" {
		return VirtInstanceRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.callDirect(ctx, "virt.instance.query", []any{
		[][]any{{"name", "=", name}},
	})
	if err != nil {
		return VirtInstanceRecord{}, err
	}
	var items []VirtInstanceRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return VirtInstanceRecord{}, fmt.Errorf("decode virt.instance.query: %w", err)
	}
	if len(items) == 0 {
		return VirtInstanceRecord{}, provider.ErrNotFound
	}
	if len(items) > 1 {
		return VirtInstanceRecord{}, fmt.Errorf("multiple virt instances returned for %q: %w", name, provider.ErrManagedDrift)
	}
	if items[0].Name != name || strings.TrimSpace(items[0].ID) == "" {
		return VirtInstanceRecord{}, provider.ErrManagedDrift
	}
	return items[0], nil
}

// ListVirtInstances queries all virt.instance.query entries.
func (s *Store) ListVirtInstances(ctx context.Context) ([]VirtInstanceRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return nil, err
	}
	raw, err := s.callDirect(ctx, "virt.instance.query", nil)
	if err != nil {
		return nil, err
	}
	var items []VirtInstanceRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("decode virt.instance.query list: %w", err)
	}
	return items, nil
}

// CreateVirtInstance invokes virt.instance.create for a CONTAINER and verifies identity.
func (s *Store) CreateVirtInstance(ctx context.Context, req VirtInstanceCreateRequest) (VirtInstanceRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VirtInstanceRecord{}, err
	}
	if req.InstanceType != "CONTAINER" {
		return VirtInstanceRecord{}, fmt.Errorf("virt instance_type must be CONTAINER: %w", provider.ErrUnsupported)
	}
	// A create request cannot attest ownership of its own host paths. Reject
	// unbound devices at create time; attach verified seeds after create via AttachVerifiedVirtSeed.
	if len(req.Devices) != 0 {
		return VirtInstanceRecord{}, fmt.Errorf("unbound container devices: %w", provider.ErrUnsupported)
	}
	raw, err := s.caller.CallAndWait(ctx, "virt.instance.create", []any{req})
	if err != nil {
		return VirtInstanceRecord{}, fmt.Errorf("virt.instance.create %q: %w", req.Name, err)
	}
	var created VirtInstanceRecord
	if err := json.Unmarshal(raw, &created); err != nil {
		return VirtInstanceRecord{}, fmt.Errorf("decode virt.instance.create: %w", err)
	}
	if created.Name != req.Name || strings.TrimSpace(created.ID) == "" {
		return VirtInstanceRecord{}, provider.ErrManagedDrift
	}
	return created, nil
}

// UpdateVirtInstance invokes virt.instance.update for the exact instance ID (e.g. to scrub environment).
func (s *Store) UpdateVirtInstance(ctx context.Context, id string, req VirtInstanceUpdateRequest) (VirtInstanceRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return VirtInstanceRecord{}, err
	}
	if strings.TrimSpace(id) == "" {
		return VirtInstanceRecord{}, provider.ErrManagedDrift
	}
	if req.Environment == nil {
		req.Environment = map[string]string{}
	}
	raw, err := s.callDirect(ctx, "virt.instance.update", []any{id, req})
	if err != nil {
		return VirtInstanceRecord{}, fmt.Errorf("virt.instance.update %q: %w", id, err)
	}
	var updated VirtInstanceRecord
	if err := json.Unmarshal(raw, &updated); err != nil {
		return VirtInstanceRecord{}, fmt.Errorf("decode virt.instance.update: %w", err)
	}
	if updated.ID != id {
		return VirtInstanceRecord{}, provider.ErrManagedDrift
	}
	return updated, nil
}

// StartVirtInstance invokes virt.instance.start for the exact instance ID.
func (s *Store) StartVirtInstance(ctx context.Context, id string) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return provider.ErrManagedDrift
	}
	_, err := s.caller.CallAndWait(ctx, "virt.instance.start", []any{id})
	return err
}

// StopVirtInstance invokes virt.instance.stop for the exact instance ID.
// TrueNAS 25.10.7 requires a positive timeout when force is false; if graceful
// shutdown does not complete within timeout, it falls back to force=true.
func (s *Store) StopVirtInstance(ctx context.Context, id string, force bool) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return provider.ErrManagedDrift
	}
	opts := map[string]any{"force": force}
	if !force {
		opts["timeout"] = 30
	}
	_, err := s.caller.CallAndWait(ctx, "virt.instance.stop", []any{id, opts})
	if err != nil && !force {
		_, err = s.caller.CallAndWait(ctx, "virt.instance.stop", []any{id, map[string]any{"force": true}})
	}
	return err
}

// DeleteVirtInstance invokes virt.instance.delete for the exact instance ID.
func (s *Store) DeleteVirtInstance(ctx context.Context, id string) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return provider.ErrManagedDrift
	}
	_, err := s.caller.CallAndWait(ctx, "virt.instance.delete", []any{id})
	return err
}

// ListVirtDevices queries virt.instance.device_list for the exact instance ID.
func (s *Store) ListVirtDevices(ctx context.Context, id string) ([]VirtDeviceSpec, error) {
	if err := s.requireContainerCaller(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(id) == "" {
		return nil, provider.ErrManagedDrift
	}
	raw, err := s.callDirect(ctx, "virt.instance.device_list", []any{id})
	if err != nil {
		return nil, fmt.Errorf("virt.instance.device_list %q: %w", id, err)
	}
	var devs []VirtDeviceSpec
	if err := json.Unmarshal(raw, &devs); err != nil {
		return nil, fmt.Errorf("decode virt.instance.device_list: %w", err)
	}
	return devs, nil
}

// AddVirtDevice attaches a device to a stopped virt.instance via virt.instance.device_add.
func (s *Store) AddVirtDevice(ctx context.Context, id string, dev VirtDeviceSpec) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(dev.DevType) == "" {
		return provider.ErrManagedDrift
	}
	_, err := s.callDirect(ctx, "virt.instance.device_add", []any{id, dev})
	return err
}

// DeleteVirtDevice detaches a named device from a stopped virt.instance via virt.instance.device_delete.
func (s *Store) DeleteVirtDevice(ctx context.Context, id, deviceName string) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(deviceName) == "" {
		return provider.ErrManagedDrift
	}
	_, err := s.callDirect(ctx, "virt.instance.device_delete", []any{id, deviceName})
	return err
}
