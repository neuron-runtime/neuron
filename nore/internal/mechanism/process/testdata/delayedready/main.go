// Command delayedready records that it has started but deliberately never
// publishes the capability-runtime ready file. It lets the process-provider
// tests prove that pool shutdown cancels an in-flight worker startup.
package main

import (
	"os"
	"time"
)

func main() {
	if err := os.WriteFile("worker-started.marker", []byte("started"), 0o600); err != nil {
		os.Exit(2)
	}
	for {
		time.Sleep(time.Hour)
	}
}
