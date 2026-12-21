package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	garmErrors "github.com/cloudbase/garm-provider-common/errors"
	commonExecution "github.com/cloudbase/garm-provider-common/execution/common"
	executionv010 "github.com/cloudbase/garm-provider-common/execution/v0.1.0"
	executionv011 "github.com/cloudbase/garm-provider-common/execution/v0.1.1"
	garmParams "github.com/cloudbase/garm-provider-common/params"

	"github.com/SemperSupra/garm-provider-truenas/internal/containerbackend"
	"github.com/SemperSupra/garm-provider-truenas/internal/mockstore"
	"github.com/SemperSupra/garm-provider-truenas/internal/provider"
	"github.com/SemperSupra/garm-provider-truenas/internal/truenasstore"
	"github.com/SemperSupra/garm-provider-truenas/internal/vmbackend"
)

var (
	_ executionv010.ExternalProvider = (*externalProvider)(nil)
	_ executionv011.ExternalProvider = (*externalProvider)(nil)
)

var Version = "v0.0.0-dev"

const (
	trueNASBackendApps      = "apps"
	trueNASBackendContainer = "container"
	trueNASBackendVM        = "vm"
)

type trueNASConfig struct {
	Host                string `json:"host"`
	Username            string `json:"username"`
	APIKeyEnv           string `json:"api_key_env"`
	Backend             string `json:"backend,omitempty"`
	VMSeedParent        string `json:"vm_seed_parent,omitempty"`
	Port                int    `json:"port,omitempty"`
	InsecureSkipVerify  bool   `json:"insecure_skip_verify,omitempty"`
	CallbackHostGateway bool   `json:"callback_host_gateway,omitempty"`
}

type config struct {
	Mode      string         `json:"mode"`
	StateFile string         `json:"state_file,omitempty"`
	TrueNAS   *trueNASConfig `json:"truenas,omitempty"`
}

type instanceManager interface {
	Create(context.Context, provider.Bootstrap) (provider.Instance, error)
	Get(context.Context, string) (provider.Instance, error)
	List(context.Context, string) ([]provider.Instance, error)
	Delete(context.Context, string) error
	Start(context.Context, string) error
	Stop(context.Context, string) error
	RemoveAll(context.Context) error
}

var (
	_ instanceManager = (*provider.Manager)(nil)
	_ instanceManager = (*containerbackend.Manager)(nil)
	_ instanceManager = (*vmbackend.Manager)(nil)
)

type externalProvider struct {
	cfg            config
	configPath     string
	controllerID   string
	managerFactory func(context.Context) (instanceManager, func() error, error)
}

func (p *externalProvider) backendName() string {
	if p.cfg.TrueNAS != nil {
		return normalizeTrueNASBackend(p.cfg.TrueNAS.Backend)
	}
	return trueNASBackendApps
}

func newExternalProvider(configPath, controllerID string) (*externalProvider, error) {
	if strings.TrimSpace(controllerID) == "" {
		return nil, fmt.Errorf("controller ID is required: %w", garmErrors.ErrBadRequest)
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("load provider config: %w", err)
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &externalProvider{cfg: cfg, configPath: configPath, controllerID: controllerID}, nil
}

func (p *externalProvider) manager(ctx context.Context) (instanceManager, func() error, error) {
	if p.managerFactory != nil {
		return p.managerFactory(ctx)
	}
	var backend provider.Client
	var tnStore *truenasstore.Store
	var closeBackend func() error

	switch p.cfg.Mode {
	case "mock":
		backend = mockstore.New(p.cfg.StateFile)
	case "truenas":
		apiKeyEnv := strings.TrimSpace(p.cfg.TrueNAS.APIKeyEnv)
		if apiKeyEnv == "" {
			apiKeyEnv = "TRUENAS_API_KEY"
		}
		apiKey := os.Getenv(apiKeyEnv)
		if strings.TrimSpace(apiKey) == "" {
			return nil, nil, fmt.Errorf("TrueNAS API key environment variable %q is empty", apiKeyEnv)
		}
		store, closer, err := truenasstore.Connect(ctx, truenasstore.Config{
			Host:                p.cfg.TrueNAS.Host,
			Username:            p.cfg.TrueNAS.Username,
			APIKey:              apiKey,
			Port:                p.cfg.TrueNAS.Port,
			InsecureSkipVerify:  false,
			CallbackHostGateway: p.cfg.TrueNAS.CallbackHostGateway,
		})
		if err != nil {
			return nil, nil, err
		}
		backend = store
		tnStore = store
		closeBackend = closer
	default:
		return nil, nil, fmt.Errorf("provider mode %q is not supported", p.cfg.Mode)
	}

	manager, err := p.newBackendManager(ctx, backend, tnStore)
	if err != nil {
		if closeBackend != nil {
			_ = closeBackend()
		}
		return nil, nil, err
	}
	return manager, closeBackend, nil
}

func (p *externalProvider) newBackendManager(ctx context.Context, backend provider.Client, tnStore *truenasstore.Store) (instanceManager, error) {
	switch p.backendName() {
	case trueNASBackendApps:
		return provider.NewManager(backend, p.controllerID)
	case trueNASBackendContainer:
		if tnStore == nil {
			return nil, fmt.Errorf("truenas store is required for container backend: %w", provider.ErrUnsupported)
		}
		sysVer, err := tnStore.ContainerSystemVersion(ctx)
		if err != nil {
			return nil, err
		}
		return containerbackend.New(&truenasContainerClient{store: tnStore}, p.controllerID, sysVer)
	case trueNASBackendVM:
		if tnStore == nil {
			return nil, fmt.Errorf("truenas store is required for vm backend: %w", provider.ErrUnsupported)
		}
		sysVer, err := tnStore.ContainerSystemVersion(ctx)
		if err != nil {
			return nil, err
		}
		var seedParent string
		if p.cfg.TrueNAS != nil {
			seedParent = p.cfg.TrueNAS.VMSeedParent
		}
		return vmbackend.New(&truenasVMClient{store: tnStore, seedParent: seedParent}, p.controllerID, sysVer)
	default:
		return nil, fmt.Errorf("truenas backend %q is not supported: %w", p.backendName(), provider.ErrUnsupported)
	}
}

func (p *externalProvider) CreateInstance(ctx context.Context, bootstrap garmParams.BootstrapInstance) (garmParams.ProviderInstance, error) {
	if err := validateBootstrapContractForBackend(p.backendName(), bootstrap); err != nil {
		return garmParams.ProviderInstance{}, badRequest(err)
	}
	manager, closeBackend, err := p.manager(ctx)
	if err != nil {
		return garmParams.ProviderInstance{}, normalizeProviderError(err)
	}
	if closeBackend != nil {
		defer func() { _ = closeBackend() }()
	}

	instance, err := manager.Create(ctx, provider.Bootstrap{
		Name:        bootstrap.Name,
		OSType:      string(bootstrap.OSType),
		Arch:        string(bootstrap.OSArch),
		Flavor:      bootstrap.Flavor,
		PoolID:      bootstrap.PoolID,
		CallbackURL: bootstrap.CallbackURL,
		MetadataURL: bootstrap.MetadataURL,
		Token:       bootstrap.InstanceToken,
	})
	if err != nil {
		return garmParams.ProviderInstance{}, normalizeProviderError(err)
	}
	return toGARMInstance(instance), nil
}

func (p *externalProvider) DeleteInstance(ctx context.Context, instance string) error {
	manager, closeBackend, err := p.manager(ctx)
	if err != nil {
		return normalizeProviderError(err)
	}
	if closeBackend != nil {
		defer func() { _ = closeBackend() }()
	}
	return normalizeProviderError(manager.Delete(ctx, instance))
}

func (p *externalProvider) GetInstance(ctx context.Context, instance string) (garmParams.ProviderInstance, error) {
	manager, closeBackend, err := p.manager(ctx)
	if err != nil {
		return garmParams.ProviderInstance{}, normalizeProviderError(err)
	}
	if closeBackend != nil {
		defer func() { _ = closeBackend() }()
	}
	got, err := manager.Get(ctx, instance)
	if err != nil {
		return garmParams.ProviderInstance{}, normalizeProviderError(err)
	}
	return toGARMInstance(got), nil
}

func (p *externalProvider) ListInstances(ctx context.Context, poolID string) ([]garmParams.ProviderInstance, error) {
	manager, closeBackend, err := p.manager(ctx)
	if err != nil {
		return nil, normalizeProviderError(err)
	}
	if closeBackend != nil {
		defer func() { _ = closeBackend() }()
	}
	instances, err := manager.List(ctx, poolID)
	if err != nil {
		return nil, normalizeProviderError(err)
	}
	out := make([]garmParams.ProviderInstance, 0, len(instances))
	for _, instance := range instances {
		out = append(out, toGARMInstance(instance))
	}
	return out, nil
}

func (p *externalProvider) RemoveAllInstances(ctx context.Context) error {
	manager, closeBackend, err := p.manager(ctx)
	if err != nil {
		return normalizeProviderError(err)
	}
	if closeBackend != nil {
		defer func() { _ = closeBackend() }()
	}
	return normalizeProviderError(manager.RemoveAll(ctx))
}

func (p *externalProvider) Stop(ctx context.Context, instance string, force bool) error {
	_ = force
	manager, closeBackend, err := p.manager(ctx)
	if err != nil {
		return normalizeProviderError(err)
	}
	if closeBackend != nil {
		defer func() { _ = closeBackend() }()
	}
	return normalizeProviderError(manager.Stop(ctx, instance))
}

func (p *externalProvider) Start(ctx context.Context, instance string) error {
	manager, closeBackend, err := p.manager(ctx)
	if err != nil {
		return normalizeProviderError(err)
	}
	if closeBackend != nil {
		defer func() { _ = closeBackend() }()
	}
	return normalizeProviderError(manager.Start(ctx, instance))
}

func (p *externalProvider) GetVersion(context.Context) string {
	return Version
}

func (p *externalProvider) GetSupportedInterfaceVersions(context.Context) []string {
	return []string{commonExecution.Version010, commonExecution.Version011}
}

func (p *externalProvider) ValidatePoolInfo(_ context.Context, image, flavor, providerConfig, extraspecs string) error {
	if strings.TrimSpace(providerConfig) == "" {
		return badRequest(errors.New("provider config path is required"))
	}
	cfg, err := loadConfig(providerConfig)
	if err != nil {
		return badRequest(fmt.Errorf("load provider config: %w", err))
	}
	if err := validateConfig(cfg); err != nil {
		return err
	}

	if strings.TrimSpace(image) != "" && image != provider.RunnerImage {
		return badRequest(fmt.Errorf("image %q is not the fixed TrueNAS runner image", image))
	}
	if strings.TrimSpace(flavor) != "" && flavor != provider.FlavorLinuxGeneral {
		return badRequest(fmt.Errorf("flavor %q is not supported", flavor))
	}
	if err := validateEmptyExtraSpecs([]byte(extraspecs)); err != nil {
		return badRequest(err)
	}
	return nil
}

func (p *externalProvider) GetConfigJSONSchema(context.Context) (string, error) {
	return providerConfigSchema, nil
}

func (p *externalProvider) GetExtraSpecsJSONSchema(context.Context) (string, error) {
	return extraSpecsSchema, nil
}

func validateBootstrapContract(bootstrap garmParams.BootstrapInstance) error {
	return validateBootstrapContractForBackend(trueNASBackendApps, bootstrap)
}

func validateBootstrapContractForBackend(backend string, bootstrap garmParams.BootstrapInstance) error {
	if bootstrap.OSType != garmParams.Linux {
		return fmt.Errorf("os_type %q is unsupported", bootstrap.OSType)
	}
	if bootstrap.OSArch != garmParams.Amd64 {
		return fmt.Errorf("arch %q is unsupported", bootstrap.OSArch)
	}
	switch backend {
	case trueNASBackendApps:
		if bootstrap.Flavor != provider.FlavorLinuxGeneral {
			return fmt.Errorf("flavor %q is unsupported", bootstrap.Flavor)
		}
		if bootstrap.Image != provider.RunnerImage {
			return fmt.Errorf("image %q is not the fixed TrueNAS runner image", bootstrap.Image)
		}
	case trueNASBackendContainer:
		if bootstrap.Flavor != containerbackend.FlavorLinuxGeneral {
			return fmt.Errorf("flavor %q is unsupported for container backend", bootstrap.Flavor)
		}
		if bootstrap.Image != containerbackend.ImageFamily {
			return fmt.Errorf("image %q is not the fixed TrueNAS container image family", bootstrap.Image)
		}
	case trueNASBackendVM:
		if bootstrap.Flavor != vmbackend.FlavorLinuxGeneral {
			return fmt.Errorf("flavor %q is unsupported for vm backend", bootstrap.Flavor)
		}
		if bootstrap.Image != vmbackend.TemplateFamily {
			return fmt.Errorf("image %q is not the fixed TrueNAS vm template family", bootstrap.Image)
		}
	default:
		return fmt.Errorf("backend %q is unsupported", backend)
	}
	if err := validateRunnerToolContract(bootstrap); err != nil {
		return err
	}
	if !bootstrap.JitConfigEnabled {
		return errors.New("JIT runner configuration is required for the ephemeral TrueNAS profile")
	}
	if strings.TrimSpace(bootstrap.Name) == "" || strings.TrimSpace(bootstrap.PoolID) == "" {
		return errors.New("runner name and pool ID are required")
	}
	for field, value := range map[string]string{
		"repo_url":       bootstrap.RepoURL,
		"callback-url":   bootstrap.CallbackURL,
		"metadata-url":   bootstrap.MetadataURL,
		"instance-token": bootstrap.InstanceToken,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s is required", field)
		}
	}
	for field, value := range map[string]string{
		"repo_url":     bootstrap.RepoURL,
		"callback-url": bootstrap.CallbackURL,
		"metadata-url": bootstrap.MetadataURL,
	} {
		if err := requireHTTPS(field, value); err != nil {
			return err
		}
	}
	if len(bootstrap.SSHKeys) != 0 {
		return errors.New("SSH key injection is not supported by the fixed container profile")
	}
	if len(bootstrap.CACertBundle) != 0 {
		return errors.New("custom CA bundles are not yet supported by the fixed container profile")
	}
	if bootstrap.ProxyConfig.HasProxy() {
		return errors.New("runner proxy configuration is not yet supported by the fixed container profile")
	}
	if bootstrap.UserDataOptions.DisableUpdatesOnBoot || bootstrap.UserDataOptions.EnableBootDebug || len(bootstrap.UserDataOptions.ExtraPackages) != 0 {
		return errors.New("VM/cloud-init user-data options are not supported by the container profile")
	}
	if err := validateCreateExtraSpecs(bootstrap.ExtraSpecs); err != nil {
		return err
	}
	return nil
}

func requireHTTPS(field, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s is invalid: %w", field, err)
	}
	if parsed.Scheme != "https" || parsed.Host == "" {
		return fmt.Errorf("%s must use an absolute https URL", field)
	}
	return nil
}

func validateEmptyExtraSpecs(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("extra specs must be a JSON object: %w", err)
	}
	if len(obj) != 0 {
		return errors.New("extra specs are not supported by the fixed MVP profile")
	}
	return nil
}

func validateCreateExtraSpecs(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("extra specs must be a JSON object: %w", err)
	}
	if len(obj) == 0 {
		return nil
	}
	if len(obj) != 1 {
		return errors.New("create extra specs may only contain GARM runner_install_template compatibility metadata")
	}
	rawTemplate, ok := obj["runner_install_template"]
	if !ok {
		return errors.New("create extra specs may only contain GARM runner_install_template compatibility metadata")
	}
	var template string
	if err := json.Unmarshal(rawTemplate, &template); err != nil {
		return errors.New("GARM runner_install_template compatibility metadata must be a string")
	}
	if strings.TrimSpace(template) == "" {
		return errors.New("GARM runner_install_template compatibility metadata must not be empty")
	}
	return nil
}

func loadConfig(path string) (config, error) {
	var cfg config
	f, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func validateConfig(cfg config) error {
	switch cfg.Mode {
	case "mock":
		if strings.TrimSpace(cfg.StateFile) == "" {
			return badRequest(errors.New("mock state_file is required"))
		}
		if cfg.TrueNAS != nil {
			return badRequest(errors.New("mock mode cannot include truenas configuration"))
		}
	case "truenas":
		if strings.TrimSpace(cfg.StateFile) != "" {
			return badRequest(errors.New("truenas mode cannot include mock state_file"))
		}
		if cfg.TrueNAS == nil {
			return badRequest(errors.New("truenas configuration is required for truenas mode"))
		}
		if strings.TrimSpace(cfg.TrueNAS.Host) == "" || strings.TrimSpace(cfg.TrueNAS.Username) == "" {
			return badRequest(errors.New("truenas host and username are required"))
		}
		if cfg.TrueNAS.Port < 0 || cfg.TrueNAS.Port > 65535 {
			return badRequest(fmt.Errorf("truenas port %d is invalid", cfg.TrueNAS.Port))
		}
		if cfg.TrueNAS.InsecureSkipVerify {
			return badRequest(errors.New("insecure TLS verification is not permitted for the provider live transport"))
		}
		backend := normalizeTrueNASBackend(cfg.TrueNAS.Backend)
		switch backend {
		case trueNASBackendApps:
			// Apps is the currently implemented and qualified backend. An omitted
			// backend preserves the pre-matrix configuration contract.
		case trueNASBackendContainer, trueNASBackendVM:
			return badRequest(fmt.Errorf("truenas backend %q is recognized but not yet implemented/qualified", backend))
		default:
			return badRequest(fmt.Errorf("truenas backend %q is not supported", backend))
		}
	default:
		return badRequest(fmt.Errorf("provider mode %q is not supported", cfg.Mode))
	}
	return nil
}

func normalizeTrueNASBackend(backend string) string {
	backend = strings.ToLower(strings.TrimSpace(backend))
	if backend == "" {
		return trueNASBackendApps
	}
	return backend
}

func normalizeProviderError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, provider.ErrNotFound):
		return fmt.Errorf("%w: %v", garmErrors.ErrNotFound, err)
	case errors.Is(err, provider.ErrForeign):
		return fmt.Errorf("%w: %v", garmErrors.ErrUnauthorized, err)
	case errors.Is(err, provider.ErrUnsupported), errors.Is(err, provider.ErrUnsafeOperation):
		return fmt.Errorf("%w: %v", garmErrors.ErrBadRequest, err)
	case errors.Is(err, provider.ErrActive):
		return fmt.Errorf("%w: %v", garmErrors.ErrUnprocessable, err)
	default:
		return err
	}
}

func badRequest(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", garmErrors.ErrBadRequest, err)
}

func toGARMInstance(instance provider.Instance) garmParams.ProviderInstance {
	return garmParams.ProviderInstance{
		ProviderID:    instance.ProviderID,
		Name:          instance.Name,
		OSType:        garmParams.Linux,
		OSName:        instance.OSName,
		OSVersion:     instance.OSVersion,
		OSArch:        garmParams.Amd64,
		Status:        toGARMStatus(instance.Status),
		ProviderFault: []byte(instance.ProviderFault),
	}
}

func toGARMStatus(status string) garmParams.InstanceStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running":
		return garmParams.InstanceRunning
	case "stopped":
		return garmParams.InstanceStopped
	case "crashed":
		return garmParams.InstanceError
	case "deploying":
		return garmParams.InstanceCreating
	default:
		return garmParams.InstanceStatusUnknown
	}
}

const providerConfigSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["mode"],
  "properties": {
    "mode": {"type": "string", "enum": ["mock", "truenas"]},
    "state_file": {"type": "string", "minLength": 1},
    "truenas": {
      "type": "object",
      "additionalProperties": false,
      "required": ["host", "username"],
      "properties": {
        "host": {"type": "string", "minLength": 1},
        "username": {"type": "string", "minLength": 1},
        "api_key_env": {"type": "string", "minLength": 1, "default": "TRUENAS_API_KEY"},
        "backend": {"type": "string", "enum": ["apps", "container", "vm"], "default": "apps"},
        "vm_seed_parent": {"type": "string", "minLength": 1},
        "port": {"type": "integer", "minimum": 0, "maximum": 65535},
        "insecure_skip_verify": {"const": false},
        "callback_host_gateway": {"type": "boolean", "default": false}
      }
    }
  },
  "allOf": [
    {
      "if": {"properties": {"mode": {"const": "mock"}}},
      "then": {"required": ["state_file"]}
    },
    {
      "if": {"properties": {"mode": {"const": "truenas"}}},
      "then": {"required": ["truenas"]}
    }
  ]
}`

const extraSpecsSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "description": "The fixed MVP execution profile does not accept provider-specific extra specs.",
  "maxProperties": 0,
  "additionalProperties": false
}`
