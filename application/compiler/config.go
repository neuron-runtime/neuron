package compiler

import (
	"github.com/xiron-runtime/xiron/application/compiler/manifest"
	executorrt "github.com/xiron-runtime/xiron/shared/types/executor"
	providertypes "github.com/xiron-runtime/xiron/shared/types/provider"
)

// ResolvedProvidersKey is the JSON key under which the frozen provider set
// travels in the register payload. The struct tag and this constant are
// pinned together by a test so they cannot drift.
const ResolvedProvidersKey = "resolved_providers"

// ExecutionConfigurations is the consolidated project/runtime configuration
// payload sent to Xiron Engine alongside a registered assembly. Xiron Engine persists
// it opaquely today but will consume it for runtime assembly (executor
// discovery, storage, inspector, runtime defaults) in the future.
//
// The structure is intentionally decoupled from both the manifest source
// languages and Xiron Engine's internal model, so it can evolve independently.
//
// Assembly is the CLI's responsibility (register builds the payload from the
// effective configuration, not from the manifest), so the manifest stays a
// purely source-language-neutral description of a Assembly.
type ExecutionConfigurations struct {
	// ExecutorRegistries lists the registries that can supply executor
	// implementations for the assembly's capabilities.
	ExecutorRegistries []manifest.ExecutorRegistry `json:"executor_registries,omitempty"`

	// ExecutorRequirements is an indexed view of the executors each
	// capability requires, keyed by (type, version, source).
	ExecutorRequirements []manifest.ExecutorRequirement `json:"executor_requirements,omitempty"`

	// ResolvedExecutors is the frozen dependency set produced when a
	// Deployment is prepared. Authoring and registering a Assembly only records
	// requirements; this slice pins the exact resolved version, registry and
	// checksum so Xiron Engine can execute capabilities without resolving or
	// installing anything.
	ResolvedExecutors []executorrt.ResolvedExecutor `json:"resolved_executors,omitempty"`

	// ResolvedProviders is the frozen provider identity set selected from the
	// installed host store for the frozen executors' runtime kinds.
	// It pins the exact provider version and content digest so execution can
	// be hosted without resolving, downloading, or installing anything.
	ResolvedProviders []providertypes.ResolvedProvider `json:"resolved_providers,omitempty"`

	// Runtime describes runtime execution defaults.
	Runtime manifest.RuntimeConfig `json:"runtime,omitempty"`

	// Storage describes the durable storage provider.
	Storage manifest.StorageConfig `json:"storage,omitempty"`

	// Inspector describes the inspector endpoint.
	Inspector manifest.InspectorConfig `json:"inspector,omitempty"`
}

// ExecutorRequirements groups capabilities by their executor key so the caller can
// see which executors are needed and which capabilities use each. It indexes the
// manifest's capability executor specifications without importing runtime or
// config concerns.
func ExecutorRequirements(capabilities []manifest.Capability) []manifest.ExecutorRequirement {
	type key struct {
		Name     string
		Version  string
		Registry string
	}

	index := make(map[key]*manifest.ExecutorRequirement)

	for _, svc := range capabilities {
		exec := svc.Executor
		k := key{exec.Name, exec.Version, exec.Registry}

		req, ok := index[k]
		if !ok {
			req = &manifest.ExecutorRequirement{
				Name:     exec.Name,
				Version:  exec.Version,
				Registry: exec.Registry,
			}
			index[k] = req
		}
		req.Capabilities = append(req.Capabilities, svc.Name)
	}

	result := make([]manifest.ExecutorRequirement, 0, len(index))
	for _, req := range index {
		result = append(result, *req)
	}
	return result
}
