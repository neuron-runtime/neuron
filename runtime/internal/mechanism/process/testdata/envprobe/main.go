package main

import (
	"encoding/json"
	"os"
)

func main() {
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"result": map[string]string{
			"xiron_test_secret":     os.Getenv("XIRON_TEST_SECRET"),
			"aws_secret_access_key": os.Getenv("AWS_SECRET_ACCESS_KEY"),
			"path":                  os.Getenv("PATH"),
		},
	})
}
