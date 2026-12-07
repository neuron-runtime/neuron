// Command upstream returns deterministic project-local request configuration.
// The filesystem and HTTP built-ins perform the actual I/O.
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

type requestEnvelope struct {
	Params map[string]any `json:"params"`
}

func projectConfig() map[string]any {
	headers := make(map[string]string, 2)
	headers["User-Agent"] = "neuron-release-pipeline/1.0"
	headers["Accept"] = "application/vnd.github+json"

	descriptor := make(map[string]any, 3)
	descriptor["path"] = "fixtures/release.json"
	descriptor["operation"] = "read"
	descriptor["format"] = "text"

	upstream := make(map[string]any, 5)
	upstream["url"] = "https://api.github.com/repos/neuron-runtime/neuron"
	upstream["method"] = "GET"
	upstream["headers"] = headers
	upstream["format"] = "json"
	upstream["timeout"] = "15s"

	result := make(map[string]any, 2)
	result["descriptor"] = descriptor
	result["upstream"] = upstream
	return result
}

func main() {
	var request requestEnvelope
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil {
		response := map[string]any{"error": fmt.Sprintf("decode request: %v", err)}
		if encodeErr := json.NewEncoder(os.Stdout).Encode(response); encodeErr != nil {
			fmt.Fprintln(os.Stderr, encodeErr)
			os.Exit(1)
		}
		return
	}

	response := map[string]any{"result": projectConfig()}
	if err := json.NewEncoder(os.Stdout).Encode(response); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
