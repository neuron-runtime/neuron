// Command delayedready records that it has started but deliberately never
// publishes the capability-runtime ready file. It lets the process-provider
// tests prove that pool shutdown cancels an in-flight worker startup.
package main

import (
	"os"
	"time"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

func main() {
	ready := os.Getenv(capabilityrt.EnvReady)
	if ready != "" {
		if err := os.WriteFile(ready+".started", []byte("started"), 0o600); err != nil {
			os.Exit(2)
		}
	}
	for {
		time.Sleep(time.Hour)
	}
}
