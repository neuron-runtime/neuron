package capabilityruntime

import (
	"fmt"
	"io"
	"strings"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
)

func printList(w io.Writer, installed []capabilityruntime.Installed) {
	for _, i := range installed {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", i.Type, i.Version, i.Registry, i.Digest)
	}
}

func printInspect(w io.Writer, i *capabilityruntime.Installed) {
	fmt.Fprintf(w, "Name:         %s\n", i.Type)
	fmt.Fprintf(w, "Version:      %s\n", i.Version)
	fmt.Fprintf(w, "Registry:     %s\n", orDash(i.Registry))
	fmt.Fprintf(w, "Digest:       %s\n", orDash(i.Digest))
	fmt.Fprintf(w, "Runtime:      %s\n", i.Runtime.Type)
	fmt.Fprintf(w, "Protocol:     %s\n", orDash(i.Runtime.Protocol))
	fmt.Fprintf(w, "Entrypoint:   %s\n", i.Runtime.Entrypoint)
	fmt.Fprintf(w, "Root:         %s\n", i.RootDir)
	fmt.Fprintf(w, "Platform:     %s\n", orDash(i.Platform))

	if len(i.Capabilities) > 0 {
		fmt.Fprintf(w, "Capabilities:\n  %s\n", strings.Join(i.Capabilities, "\n  "))
	}
	if len(i.Features) > 0 {
		fmt.Fprintf(w, "Features:\n  %s\n", strings.Join(i.Features, "\n  "))
	}
}

type packOutput struct {
	Type      string   `json:"type"`
	Version   string   `json:"version"`
	Archive   string   `json:"archive"`
	Digest    string   `json:"digest"`
	Platforms []string `json:"platforms"`
}

type verifyOutput struct {
	Type      string   `json:"type"`
	Version   string   `json:"version"`
	Path      string   `json:"path"`
	Digest    string   `json:"digest"`
	Platforms []string `json:"platforms"`
}

// printPack writes the final pack result to stdout. JSON stays machine-readable;
// text keeps the digest and archive path on separate, stable lines.
func printPack(w io.Writer, format string, result *capabilityruntime.PackResult) error {
	if result == nil {
		return fmt.Errorf("pack returned no result")
	}
	if format == "json" {
		return jsonOutput(w, packOutput{
			Type:      result.Type,
			Version:   result.Version,
			Archive:   result.ArchivePath,
			Digest:    result.Digest,
			Platforms: result.Platforms,
		})
	}
	_, err := fmt.Fprintf(w, "name: %s\nversion: %s\ndigest: %s\narchive: %s\nplatforms: %s\n",
		result.Type, result.Version, result.Digest, result.ArchivePath, strings.Join(result.Platforms, ","))
	return err
}

// printVerify writes the final verification result to stdout. A directory
// input reports the tree digest; an archive reports the archive-byte digest.
func printVerify(w io.Writer, format string, result *capabilityruntime.VerifyResult) error {
	if result == nil {
		return fmt.Errorf("verify returned no result")
	}
	if format == "json" {
		return jsonOutput(w, verifyOutput{
			Type:      result.Type,
			Version:   result.Version,
			Path:      result.Path,
			Digest:    result.Digest,
			Platforms: result.Platforms,
		})
	}
	_, err := fmt.Fprintf(w, "name: %s\nversion: %s\ndigest: %s\npath: %s\nplatforms: %s\n",
		result.Type, result.Version, result.Digest, result.Path, strings.Join(result.Platforms, ","))
	return err
}

func orDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}
