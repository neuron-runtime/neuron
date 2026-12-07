// Command upstream returns a fixed, public, read-only repository request
// configuration. The HTTP built-in performs the actual network request.
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func requestConfig() map[string]any {
	headers := make(map[string]string, 2)
	headers["User-Agent"] = "neuron-release-pipeline/1.0"
	headers["Accept"] = "application/vnd.github+json"

	config := make(map[string]any, 5)
	config["url"] = "https://api.github.com/repos/neuron-runtime/neuron"
	config["method"] = "GET"
	config["headers"] = headers
	config["format"] = "json"
	config["timeout"] = "15s"
	return config
}

func main() {
	response := map[string]any{"result": requestConfig()}
	if err := json.NewEncoder(os.Stdout).Encode(response); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
