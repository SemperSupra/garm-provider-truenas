package main

import (
	"context"

	"github.com/SemperSupra/garm-provider-truenas/internal/containerbackend"
	"github.com/SemperSupra/garm-provider-truenas/internal/truenasstore"
)

// truenasContainerClient adapts truenasstore.Store's container-v1 RPC methods
// to containerbackend.Client without introducing an internal package cycle.
type truenasContainerClient struct {
	store *truenasstore.Store
}

var _ containerbackend.Client = (*truenasContainerClient)(nil)

func (c *truenasContainerClient) SystemVersion(ctx context.Context) (string, error) {
	return c.store.ContainerSystemVersion(ctx)
}

func (c *truenasContainerClient) ResolveImage(ctx context.Context, family string) (containerbackend.Image, error) {
	img, err := c.store.ResolveContainerImage(ctx, family)
	if err != nil {
		return containerbackend.Image{}, err
	}
	return containerbackend.Image{Name: img.Name, Version: img.Version}, nil
}

func (c *truenasContainerClient) GetByName(ctx context.Context, name string) (containerbackend.Container, error) {
	rec, err := c.store.GetContainerByName(ctx, name)
	if err != nil {
		return containerbackend.Container{}, err
	}
	return toBackendContainer(rec), nil
}

func (c *truenasContainerClient) Get(ctx context.Context, id int) (containerbackend.Container, error) {
	rec, err := c.store.GetContainer(ctx, id)
	if err != nil {
		return containerbackend.Container{}, err
	}
	return toBackendContainer(rec), nil
}

func (c *truenasContainerClient) List(ctx context.Context) ([]containerbackend.Container, error) {
	recs, err := c.store.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]containerbackend.Container, 0, len(recs))
	for _, rec := range recs {
		out = append(out, toBackendContainer(rec))
	}
	return out, nil
}

func (c *truenasContainerClient) Create(ctx context.Context, spec containerbackend.CreateSpec) (containerbackend.Container, error) {
	rec, err := c.store.CreateContainer(ctx, truenasstore.ContainerCreateRequest{
		Name:               spec.Name,
		Description:        spec.Description,
		Image:              truenasstore.ContainerImage{Name: spec.Image.Name, Version: spec.Image.Version},
		Autostart:          spec.Autostart,
		IDMapType:          spec.IDMapType,
		CapabilitiesPolicy: spec.CapabilitiesPolicy,
		Init:               spec.Init,
		InitEnv:            spec.InitEnv,
	})
	if err != nil {
		return containerbackend.Container{}, err
	}
	return toBackendContainer(rec), nil
}

func (c *truenasContainerClient) Update(ctx context.Context, id int, spec containerbackend.UpdateSpec) (containerbackend.Container, error) {
	rec, err := c.store.UpdateContainer(ctx, id, truenasstore.ContainerUpdateRequest{
		Init:    spec.Init,
		InitEnv: spec.InitEnv,
	})
	if err != nil {
		return containerbackend.Container{}, err
	}
	return toBackendContainer(rec), nil
}

func (c *truenasContainerClient) PutFile(ctx context.Context, targetPath string, content []byte, mode int) error {
	return c.store.PutContainerFile(ctx, targetPath, content, mode)
}

func (c *truenasContainerClient) StatFile(ctx context.Context, targetPath string) (containerbackend.FileStat, error) {
	st, err := c.store.StatContainerFile(ctx, targetPath)
	if err != nil {
		return containerbackend.FileStat{}, err
	}
	return containerbackend.FileStat{Size: st.Size, Mode: st.Mode}, nil
}

func (c *truenasContainerClient) Start(ctx context.Context, id int) error {
	return c.store.StartContainer(ctx, id)
}

func (c *truenasContainerClient) Stop(ctx context.Context, id int, force bool) error {
	return c.store.StopContainer(ctx, id, force)
}

func (c *truenasContainerClient) Delete(ctx context.Context, id int) error {
	return c.store.DeleteContainer(ctx, id)
}

func toBackendContainer(rec truenasstore.ContainerRecord) containerbackend.Container {
	return containerbackend.Container{
		ID:                 rec.ID,
		Name:               rec.Name,
		Description:        rec.Description,
		State:              rec.State,
		Dataset:            rec.Dataset,
		Image:              containerbackend.Image{Name: rec.Image.Name, Version: rec.Image.Version},
		Autostart:          rec.Autostart,
		IDMapType:          rec.IDMapType,
		CapabilitiesPolicy: rec.CapabilitiesPolicy,
		Init:               rec.Init,
		InitEnv:            rec.InitEnv,
	}
}
