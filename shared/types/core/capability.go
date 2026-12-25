package core

// CapabilityConfigurations contains capability-specific configuration
// authored by a user. Values may include template strings such as:
// "Write to {{ params.customer.name }}".
//
// These values are user input to the capability. Built-in runtimes may merge
// them into the capability's params. They are deliberately distinct from
// RuntimeConfig, which instructs Xiron Engine instead of the capability.
type CapabilityConfigurations map[string]any

type Capability struct {
	Metadata Metadata
	Type     ExecutorType

	// CapabilityConfigurations is user-authored configuration data handed to
	// the capability as input.
	CapabilityConfigurations CapabilityConfigurations

	// RuntimeConfig instructs Xiron Engine how to execute this capability through
	// its declared Executor. It is never passed to the capability as
	// input. A nil value means the author declared nothing and Xiron Engine applies
	// its own defaults.
	RuntimeConfig *RuntimeConfig

	Params  []Port
	Results []Port
}

// Trigger is an executable Capability that starts an Assembly execution.
type Trigger struct {
	Capability
}
