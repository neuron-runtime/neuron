package config

import "fmt"

const XironConfigFileName = "xiron.config.yaml"

// XironConfigDefaultTemplate returns the starter project configuration for a
// new Xiron project named name.
//
// The template follows the modern xiron.config.* surface: the project
// configuration is the single source of truth for the authoring language, the
// Assembly entry file, and runtime defaults. The default entry point is a
// `kind: Assembly` file at <root>/assembly.yaml (see project.ResolveAssembly).
// Runtime internals (storage, executor store directory) are managed by Xiron
// and rejected from configuration files.
func XironConfigDefaultTemplate(name string) string {
	return fmt.Sprintf(`#
# Xiron project configuration. xiron.config.json | .yaml | .yml is the single
# source of truth for how this project (name: %s) is authored and runs.
#

lang: yaml
entry: assembly.yaml

runtime:
  execution:
    mode: wait
    timeout: 30m
  workers:
    min: 1
    max: 8

# External executors are resolved against the registries listed here. Without a
# registry block, only built-in executors (xiron:core:*) are available.
executors:
  registries:
    - name: local
      url: ./executors

inspector:
  enabled: true
  address: 127.0.0.1:7433
`, name)
}
