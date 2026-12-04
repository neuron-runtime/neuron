// Command blockingruntime is a stdio JSON capability runtime used by the
// acceptance suite. It blocks for the requested duration and leaves a marker
// file when execution has started, so a test can cancel an execution that is
// certainly in flight.
package main

import (
	"bufio"
	"encoding/json"
	"os"
	"time"
)

type request struct {
	Params map[string]any `json:"params"`
}

type response struct {
	Result map[string]any `json:"result,omitempty"`
	Error  string         `json:"error,omitempty"`
}

func main() {
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)

	for scanner.Scan() {
		if len(scanner.Bytes()) == 0 {
			continue
		}

		var req request
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			_ = encoder.Encode(response{Error: err.Error()})
			return
		}

		stage, _ := req.Params["stage"].(string)
		if stage == "" {
			stage = "started"
		}
		marker, _ := req.Params["marker"].(string)
		if marker != "" {
			file, err := os.OpenFile(marker, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				_ = encoder.Encode(response{Error: err.Error()})
				return
			}
			_, writeErr := file.WriteString(stage + "\n")
			closeErr := file.Close()
			if writeErr != nil {
				_ = encoder.Encode(response{Error: writeErr.Error()})
				return
			}
			if closeErr != nil {
				_ = encoder.Encode(response{Error: closeErr.Error()})
				return
			}
		}

		if waitFor, ok := req.Params["wait_for"].(string); ok && waitFor != "" {
			for {
				_, err := os.Stat(waitFor)
				if err == nil {
					break
				}
				if !os.IsNotExist(err) {
					_ = encoder.Encode(response{Error: err.Error()})
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}

		if ms, ok := req.Params["sleep_ms"].(float64); ok && ms > 0 {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}

		_ = encoder.Encode(response{Result: map[string]any{
			"done": true, "stage": stage, "marker": marker,
		}})
		return
	}
}
