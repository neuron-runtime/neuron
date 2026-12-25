package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/xiron-runtime/xiron/application/client"
)

func main() {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	c := client.NewRemote("http://127.0.0.1:8080")
	defer c.Close()

	if err := c.Health(ctx); err != nil {
		log.Fatal(err)
	}

	fmt.Println("Remote Xiron Engine is healthy")
}
