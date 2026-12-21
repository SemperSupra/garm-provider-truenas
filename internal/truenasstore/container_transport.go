package truenasstore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
)

// ContainerImage describes a resolved TrueNAS 26.0.0-BETA.3 container registry image.
type ContainerImage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ContainerRecord is the normalized TrueNAS 26.0.0-BETA.3 container.query payload.
type ContainerRecord struct {
	ID                 int               `json:"id"`
	Name               string            `json:"name"`
	Description        string            `json:"description"`
	State              string            `json:"status"`
	Dataset            string            `json:"dataset"`
	Image              ContainerImage    `json:"image"`
	Autostart          bool              `json:"autostart"`
	IDMapType          string            `json:"idmap_type"`
	CapabilitiesPolicy string            `json:"capabilities_policy"`
	Init               string            `json:"init"`
	InitEnv            map[string]string `json:"initenv"`
}

// ContainerCreateRequest models the supported container.create arguments.
type ContainerCreateRequest struct {
	Name               string            `json:"name"`
	Description        string            `json:"description,omitempty"`
	Image              ContainerImage    `json:"image"`
	Autostart          bool              `json:"autostart"`
	IDMapType          string            `json:"idmap_type"`
	CapabilitiesPolicy string            `json:"capabilities_policy"`
	Init               string            `json:"init"`
	InitEnv            map[string]string `json:"initenv,omitempty"`
}

// ContainerUpdateRequest models the supported container.update arguments.
type ContainerUpdateRequest struct {
	Init    string            `json:"init"`
	InitEnv map[string]string `json:"initenv"`
}

// ContainerFileStat mirrors the subset of filesystem.stat used by container bootstrap.
type ContainerFileStat struct {
	Size int64 `json:"size"`
	Mode int   `json:"mode"`
}

func (s *Store) requireContainerCaller() error {
	if s == nil || s.caller == nil {
		return errors.New("TrueNAS job caller is required")
	}
	return nil
}

// ContainerSystemVersion queries system.version from the connected TrueNAS middleware.
func (s *Store) ContainerSystemVersion(ctx context.Context) (string, error) {
	if err := s.requireContainerCaller(); err != nil {
		return "", err
	}
	raw, err := s.caller.CallAndWait(ctx, "system.version", nil)
	if err != nil {
		return "", err
	}
	var version string
	if err := json.Unmarshal(raw, &version); err != nil {
		return "", fmt.Errorf("decode system.version: %w", err)
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return "", errors.New("empty system.version response")
	}
	return version, nil
}

// ResolveContainerImage queries container.image.query_registry for an exact image family.
func (s *Store) ResolveContainerImage(ctx context.Context, family string) (ContainerImage, error) {
	if err := s.requireContainerCaller(); err != nil {
		return ContainerImage{}, err
	}
	if strings.TrimSpace(family) == "" {
		return ContainerImage{}, provider.ErrUnsupported
	}
	raw, err := s.caller.CallAndWait(ctx, "container.image.query_registry", []any{
		[][]any{{"name", "=", family}},
	})
	if err != nil {
		return ContainerImage{}, fmt.Errorf("query container registry image %q: %w", family, err)
	}
	var items []ContainerImage
	if err := json.Unmarshal(raw, &items); err != nil {
		return ContainerImage{}, fmt.Errorf("decode container registry response: %w", err)
	}
	for _, item := range items {
		if item.Name == family && strings.TrimSpace(item.Version) != "" {
			return item, nil
		}
	}
	return ContainerImage{}, fmt.Errorf("container image %q not found in registry: %w", family, provider.ErrNotFound)
}

// GetContainerByName queries container.query by exact name and fails closed on ambiguity.
func (s *Store) GetContainerByName(ctx context.Context, name string) (ContainerRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return ContainerRecord{}, err
	}
	if strings.TrimSpace(name) == "" {
		return ContainerRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.caller.CallAndWait(ctx, "container.query", []any{
		[][]any{{"name", "=", name}},
	})
	if err != nil {
		return ContainerRecord{}, err
	}
	var items []ContainerRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return ContainerRecord{}, fmt.Errorf("decode container.query by name: %w", err)
	}
	if len(items) == 0 {
		return ContainerRecord{}, provider.ErrNotFound
	}
	if len(items) > 1 {
		return ContainerRecord{}, fmt.Errorf("multiple containers returned for %q: %w", name, provider.ErrManagedDrift)
	}
	if items[0].Name != name || items[0].ID <= 0 {
		return ContainerRecord{}, provider.ErrManagedDrift
	}
	return items[0], nil
}

// GetContainer queries container.query by exact numeric ID.
func (s *Store) GetContainer(ctx context.Context, id int) (ContainerRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return ContainerRecord{}, err
	}
	if id <= 0 {
		return ContainerRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.caller.CallAndWait(ctx, "container.query", []any{
		[][]any{{"id", "=", id}},
	})
	if err != nil {
		return ContainerRecord{}, err
	}
	var items []ContainerRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return ContainerRecord{}, fmt.Errorf("decode container.query by id: %w", err)
	}
	if len(items) == 0 {
		return ContainerRecord{}, provider.ErrNotFound
	}
	if len(items) > 1 {
		return ContainerRecord{}, fmt.Errorf("multiple containers returned for id %d: %w", id, provider.ErrManagedDrift)
	}
	if items[0].ID != id || strings.TrimSpace(items[0].Name) == "" {
		return ContainerRecord{}, provider.ErrManagedDrift
	}
	return items[0], nil
}

// ListContainers returns all containers reported by container.query.
func (s *Store) ListContainers(ctx context.Context) ([]ContainerRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return nil, err
	}
	raw, err := s.caller.CallAndWait(ctx, "container.query", nil)
	if err != nil {
		return nil, err
	}
	var items []ContainerRecord
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("decode container.query list: %w", err)
	}
	return items, nil
}

// CreateContainer invokes container.create and validates the returned identity.
func (s *Store) CreateContainer(ctx context.Context, req ContainerCreateRequest) (ContainerRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return ContainerRecord{}, err
	}
	raw, err := s.caller.CallAndWait(ctx, "container.create", []any{req})
	if err != nil {
		return ContainerRecord{}, fmt.Errorf("container.create %q: %w", req.Name, err)
	}
	var created ContainerRecord
	if err := json.Unmarshal(raw, &created); err != nil {
		return ContainerRecord{}, fmt.Errorf("decode container.create response: %w", err)
	}
	if created.ID <= 0 || created.Name != req.Name {
		return ContainerRecord{}, provider.ErrManagedDrift
	}
	return created, nil
}

// UpdateContainer invokes container.update for init/initenv scrubbing or updates.
func (s *Store) UpdateContainer(ctx context.Context, id int, req ContainerUpdateRequest) (ContainerRecord, error) {
	if err := s.requireContainerCaller(); err != nil {
		return ContainerRecord{}, err
	}
	if id <= 0 {
		return ContainerRecord{}, provider.ErrManagedDrift
	}
	raw, err := s.caller.CallAndWait(ctx, "container.update", []any{id, req})
	if err != nil {
		return ContainerRecord{}, fmt.Errorf("container.update %d: %w", id, err)
	}
	var updated ContainerRecord
	if err := json.Unmarshal(raw, &updated); err != nil {
		return ContainerRecord{}, fmt.Errorf("decode container.update response: %w", err)
	}
	if updated.ID != id {
		return ContainerRecord{}, provider.ErrManagedDrift
	}
	return updated, nil
}

// PutContainerFile stages a file via TrueNAS's /_upload filesystem.put input pipe
// when an HTTP uploader is wired, falling back to CallAndWait in mock unit tests.
func (s *Store) PutContainerFile(ctx context.Context, targetPath string, content []byte, mode int) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if !strings.HasPrefix(targetPath, "/") {
		return fmt.Errorf("container file path must be absolute: %w", provider.ErrUnsupported)
	}
	if s.uploader != nil {
		return s.uploader.UploadFile(ctx, targetPath, content, mode)
	}
	_, err := s.caller.CallAndWait(ctx, "filesystem.put", []any{
		targetPath,
		map[string]any{
			"content": base64.StdEncoding.EncodeToString(content),
			"mode":    mode,
		},
	})
	return err
}

// StatContainerFile reads file metadata via filesystem.stat.
func (s *Store) StatContainerFile(ctx context.Context, targetPath string) (ContainerFileStat, error) {
	if err := s.requireContainerCaller(); err != nil {
		return ContainerFileStat{}, err
	}
	raw, err := s.caller.CallAndWait(ctx, "filesystem.stat", []any{targetPath})
	if err != nil {
		return ContainerFileStat{}, err
	}
	var stat ContainerFileStat
	if err := json.Unmarshal(raw, &stat); err != nil {
		return ContainerFileStat{}, fmt.Errorf("decode filesystem.stat: %w", err)
	}
	return stat, nil
}

// StartContainer invokes container.start for the exact container ID.
func (s *Store) StartContainer(ctx context.Context, id int) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if id <= 0 {
		return provider.ErrManagedDrift
	}
	_, err := s.caller.CallAndWait(ctx, "container.start", []any{id})
	return err
}

// StopContainer invokes container.stop for the exact container ID.
func (s *Store) StopContainer(ctx context.Context, id int, force bool) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if id <= 0 {
		return provider.ErrManagedDrift
	}
	_, err := s.caller.CallAndWait(ctx, "container.stop", []any{id, map[string]any{"force": force}})
	return err
}

// DeleteContainer invokes container.delete for the exact container ID.
func (s *Store) DeleteContainer(ctx context.Context, id int) error {
	if err := s.requireContainerCaller(); err != nil {
		return err
	}
	if id <= 0 {
		return provider.ErrManagedDrift
	}
	_, err := s.caller.CallAndWait(ctx, "container.delete", []any{id})
	return err
}
