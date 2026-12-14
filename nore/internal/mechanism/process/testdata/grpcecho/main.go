// Command grpcecho is a gRPC capability runtime used to exercise the process runtime's
// long-lived worker pool over Unix domain sockets. It is built only for
// tests (see nore/internal/runtime/process/runtime_test.go). It implements
// the CapabilityRuntimeCapability contract directly against the shared protobuf types.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	v1 "github.com/neuron-runtime/neuron/shared/protocol/capabilityruntime/v1"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	"google.golang.org/grpc"
)

var socket = flag.String("socket", "", "unix socket path")

// inheritedGenerationPin remains reachable for the entire worker lifetime.
var inheritedGenerationPin *os.File

func retainGenerationPinFromEnvironment() error {
	rawFD := os.Getenv("NEURON_GENERATION_PIN_FD")
	if rawFD == "" {
		return nil
	}
	fd, err := strconv.Atoi(rawFD)
	if err != nil || fd < 3 {
		return fmt.Errorf("invalid generation pin descriptor %q", rawFD)
	}
	inheritedGenerationPin = os.NewFile(uintptr(fd), "neuron-generation-pin")
	if inheritedGenerationPin == nil {
		return fmt.Errorf("generation pin descriptor %d is unavailable", fd)
	}
	if _, err := inheritedGenerationPin.Stat(); err != nil {
		return fmt.Errorf("inspect inherited generation pin: %w", err)
	}
	for key, identityKey := range map[string]string{
		"NEURON_GENERATION_PIN_TYPE":    capabilityrt.EnvType,
		"NEURON_GENERATION_PIN_VERSION": capabilityrt.EnvVersion,
		"NEURON_GENERATION_PIN_DIGEST":  capabilityrt.EnvDigest,
	} {
		got, want := os.Getenv(key), os.Getenv(identityKey)
		if got == "" || got != want {
			return fmt.Errorf("generation pin identity %s = %q, want %q", key, got, want)
		}
	}
	return nil
}

type server struct {
	v1.UnimplementedCapabilityRuntimeServiceServer
	typeName string
}

func (s *server) Initialize(ctx context.Context, req *v1.InitializeRequest) (*v1.InitializeResponse, error) {
	return &v1.InitializeResponse{
		ProtocolVersion: req.ProtocolVersion,
		Features:        []string{},
	}, nil
}

func (s *server) Execute(ctx context.Context, req *v1.ExecuteRequest) (*v1.ExecuteResponse, error) {
	// sleep_ms makes the capability block, so tests can exercise the paths that
	// only occur when an invocation is abandoned rather than answered. It
	// honours its own context, exactly as a real capability must.
	if raw, ok := req.Params["sleep_ms"]; ok {
		if ms, ok := raw.GetKind().(*v1.Value_NumberValue); ok {
			select {
			case <-time.After(time.Duration(ms.NumberValue) * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	out := make(map[string]*v1.Value, len(req.Params)+6)
	for k, v := range req.Params {
		out[k] = v
	}
	out["type"] = toValue(s.typeName)
	out["protocol"] = toValue("grpc-test")
	out["version"] = toValue("1.0.0")
	out["neuron_test_secret"] = toValue(os.Getenv("NEURON_TEST_SECRET"))
	out["aws_secret_access_key"] = toValue(os.Getenv("AWS_SECRET_ACCESS_KEY"))
	out["path"] = toValue(os.Getenv("PATH"))
	return &v1.ExecuteResponse{Result: out}, nil
}

func (s *server) Health(ctx context.Context, req *v1.HealthRequest) (*v1.HealthResponse, error) {
	return &v1.HealthResponse{Ready: true}, nil
}

func (s *server) Shutdown(ctx context.Context, req *v1.ShutdownRequest) (*v1.ShutdownResponse, error) {
	return &v1.ShutdownResponse{}, nil
}

func toValue(v string) *v1.Value {
	return &v1.Value{Kind: &v1.Value_StringValue{StringValue: v}}
}

func main() {
	flag.Parse()
	if err := retainGenerationPinFromEnvironment(); err != nil {
		log.Fatalf("retain generation pin: %v", err)
	}
	addr := *socket
	if addr == "" {
		addr = os.Getenv(capabilityrt.EnvSocket)
	}
	if err := os.Remove(addr); err != nil && !os.IsNotExist(err) {
		log.Fatalf("remove socket: %v", err)
	}
	ln, err := net.Listen("unix", addr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	if ready := os.Getenv(capabilityrt.EnvReady); ready != "" {
		if err := os.WriteFile(ready, []byte("ready"), 0o644); err != nil {
			log.Fatalf("write ready: %v", err)
		}
	}
	srv := grpc.NewServer()
	v1.RegisterCapabilityRuntimeServiceServer(srv, &server{typeName: os.Getenv("NEURON_CAPABILITY_RUNTIME_TYPE")})
	fmt.Fprintln(os.Stderr, "grpcecho serving on", addr)
	if err := srv.Serve(ln); err != nil {
		log.Fatal(err)
	}
}
