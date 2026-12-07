// Command upstream returns a fixed, public, read-only repository request
// configuration. The HTTP built-in performs the actual network request.
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func requestConfig() map[string]any {
	return map[string]any{
		"url":    "https://api.github.com/repos/neuron-runtime/neuron",
		"method": "GET",
		"headers": map[string]string{
			"User-Agent": "neuron-release-pipeline/1.0",
			"Accept":     "application/vnd.github+json",
		},
		"format":  "json",
		"timeout": "15s",
	}
}

func main() {
	response := map[string]any{"result": requestConfig()}
	if err := json.NewEncoder(os.Stdout).Encode(response); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
