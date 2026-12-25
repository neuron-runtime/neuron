package project

import "time"

// ResolvedProject is the result of resolving a xiron project.
//
// It contains no unresolved entry references.
//
// It is still independent from Xiron Engine core.Assembly.
//
// The next layer can transform this into:
//
// ResolvedProject
//
//	↓
//
// AssemblyParser
//
//	↓
//
// core.Assembly
type ResolvedProject struct {
	FormatVersion string `json:"formatVersion"`

	ResolvedAt time.Time `json:"resolvedAt"`

	Assembly ResolvedAssembly `json:"assemblies"`

	// ExecutorRequirements is an indexed view of the executors
	// required by all capabilities in this project.
	ExecutorRequirements []ExecutorRequirement `json:"executorRequirements"`

	// SourceFiles records every source YAML file participating in
	// this resolved project.
	//
	// Paths are relative to the project root.
	SourceFiles []ResolvedSourceFile `json:"sourceFiles"`
}

// ResolvedAssembly is a Assembly with all referenced capabilities resolved.
type ResolvedAssembly struct {
	Definition AssemblyFile `json:"definition"`

	Capabilities []ResolvedCapability `json:"capabilities"`
	Bindings     []ResolvedBinding    `json:"bindings"`
}

// ResolvedBinding contains the original binding definition plus
// resolution metadata.
type ResolvedBinding struct {
	Ref        string      `json:"ref"`
	SourcePath string      `json:"sourcePath"`
	Definition BindingFile `json:"definition"`
}

// ResolvedCapability contains the original capability definition plus
// resolution metadata.
type ResolvedCapability struct {
	Ref string `json:"ref"`

	SourcePath string `json:"sourcePath"`

	Definition CapabilityFile `json:"definition"`
}

// ExecutorRequirement is an indexed executor dependency.
//
// This is useful later for:
//
//	executor install
//	executor resolve
//	executor registry
//	container preparation
//	remote executor discovery
type ExecutorRequirement struct {
	Type    string `json:"type"`
	Version string `json:"version,omitempty"`
	Source  string `json:"source,omitempty"`

	Capabilities []string `json:"capabilities"`
}

// ResolvedSourceFile identifies a source YAML file.
type ResolvedSourceFile struct {
	Path string `json:"path"`

	Kind string `json:"kind"`

	SHA256 string `json:"sha256"`
}

func collectExecutorRequirements(
	capabilities []ResolvedCapability,
) []ExecutorRequirement {

	type key struct {
		Type    string
		Version string
		Source  string
	}

	index := make(map[key]*ExecutorRequirement)

	for _, capability := range capabilities {

		executor := capability.Definition.Spec.Executor

		k := key{
			Type:    executor.Type,
			Version: executor.Version,
			Source:  executor.Source,
		}

		requirement, exists := index[k]

		if !exists {
			requirement = &ExecutorRequirement{
				Type:    executor.Type,
				Version: executor.Version,
				Source:  executor.Source,
			}

			index[k] = requirement
		}

		requirement.Capabilities = append(
			requirement.Capabilities,
			capability.Ref,
		)
	}

	result := make(
		[]ExecutorRequirement,
		0,
		len(index),
	)

	for _, requirement := range index {
		result = append(result, *requirement)
	}

	return result
}
