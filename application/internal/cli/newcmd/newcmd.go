package newcmd

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/neuron-runtime/neuron/application/internal/cli/command"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	"github.com/spf13/cobra"
)

//go:embed templates
var templateFS embed.FS

const (
	sdkModulePath       = "github.com/neuron-runtime/neuron/packages/executor-sdks/golang"
	sharedModulePath    = "github.com/neuron-runtime/neuron/shared"
	sharedTypesPackage  = sharedModulePath + "/types/capabilityruntime"
	generatedVersion    = "1.0.0"
	releaseWorkflowPath = ".github/workflows/release.yml"
)

// New returns the `neuron new` command.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   command.New,
		Short: "Create new Neuron projects and capability runtimes",
		Long:  "Create new Neuron projects or capability runtimes from templates.",
	}

	cmd.AddCommand(newCapabilityRuntimeCmd())

	return cmd
}

// newCapabilityRuntimeCmd creates the `neuron new capability-runtime` subcommand.
func newCapabilityRuntimeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "capability-runtime <name>",
		Short: "Generate a new capability runtime project",
		Long: "Generate a new capability runtime project from the official Go SDK template.\n\n" +
			"The generated runtime speaks the canonical gRPC protocol (neuron/capability-runtime-v1)\n" +
			"and uses temporary absolute module replaces into this Neuron source tree until the\n" +
			"SDK and shared contracts are published. A generated project is not portable until\n" +
			"those replaces are removed.\n\n" +
			"Example:\n" +
			"  neuron new capability-runtime my-org:my-runtime --lang go",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			lang, _ := cmd.Flags().GetString("lang")
			dir, _ := cmd.Flags().GetString("dir")
			description, _ := cmd.Flags().GetString("description")
			capabilityName, _ := cmd.Flags().GetString("capability")

			if lang != "go" {
				return fmt.Errorf("unsupported language: %s (only 'go' is supported)", lang)
			}

			if dir == "" {
				dir = "."
			}

			return generateCapabilityRuntime(cmd.Context(), name, dir, description, capabilityName)
		},
	}

	cmd.Flags().StringP("lang", "l", "go", "capability runtime language (go)")
	cmd.Flags().StringP("dir", "d", "", "target directory (default: current)")
	cmd.Flags().String("description", "", "capability runtime description")
	cmd.Flags().String("capability", "", "capability name (defaults to name)")

	return cmd
}

// generatedFile is a rendered template or copied SDK artifact with its path
// relative to the generated version directory.
type generatedFile struct {
	rel  string
	data []byte
	mode os.FileMode
}

// generateCapabilityRuntime validates the requested name, renders every output
// in memory, preflights conflicts, and commits the generated tree. Nothing is
// written to the target before validation and conflict checks have succeeded.
func generateCapabilityRuntime(ctx context.Context, name, dir, description, capabilityName string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("generate capability runtime: %w", err)
	}
	if err := validateGeneratedName(name); err != nil {
		return fmt.Errorf("invalid capability runtime name %q: %w", name, err)
	}

	split, err := capabilityrt.ParseType(name)
	if err != nil {
		return fmt.Errorf("invalid capability runtime name %q: %w", name, err)
	}
	if capabilityName == "" {
		capabilityName = name
	}
	if err := validateCapabilityName(capabilityName); err != nil {
		return fmt.Errorf("invalid capability name %q: %w", capabilityName, err)
	}
	if err := capabilityrt.ValidatePathSegment(generatedVersion); err != nil {
		return fmt.Errorf("invalid generated runtime version: %w", err)
	}

	binaryName := split.PathSegments[len(split.PathSegments)-1]
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve target directory: %w", err)
	}
	catalogRoot := filepath.Join(absDir, "neuron", "capabilityRuntimes")
	targetDir := filepath.Join(catalogRoot, split.ToLocalPath(), generatedVersion)
	if err := assertContained(catalogRoot, targetDir); err != nil {
		return fmt.Errorf("invalid capability runtime name %q: %w", name, err)
	}

	sdkRoot, sharedRoot, err := resolveModuleRoots()
	if err != nil {
		return err
	}
	goVersion, requireBlock, err := sdkModuleRequirements(sdkRoot)
	if err != nil {
		return err
	}
	goSum, err := os.ReadFile(filepath.Join(sdkRoot, "go.sum"))
	if err != nil {
		return fmt.Errorf("read SDK go.sum: %w", err)
	}

	platform := capabilityrt.HostPlatform()
	data := map[string]any{
		"APIVersion":      jsonString(capabilityrt.APIVersion),
		"Kind":            jsonString(capabilityrt.Kind),
		"Name":            name,
		"NameGo":          strconv.Quote(name),
		"NameJSON":        jsonString(name),
		"Owner":           split.Owner,
		"RuntimeName":     binaryName,
		"Module":          "github.com/" + split.Owner + "/" + strings.Join(split.PathSegments, "/"),
		"Version":         generatedVersion,
		"VersionJSON":     jsonString(generatedVersion),
		"Description":     description,
		"DescriptionJSON": jsonString(description),
		"CapabilityName":  capabilityName,
		"CapabilityGo":    strconv.Quote(capabilityName),
		"CapabilityJSON":  jsonString(capabilityName),
		"BinaryName":      binaryName,
		"BinaryJSON":      jsonString(binaryName),
		"Platform":        platform,
		"PlatformJSON":    jsonString(platform),
		"ProtocolV1":      capabilityrt.ProtocolV1,
		"ProtocolGo":      strconv.Quote(capabilityrt.ProtocolV1),
		"ProtocolJSON":    jsonString(capabilityrt.ProtocolV1),
		"SDKModule":       sdkModulePath,
		"SharedModule":    sharedModulePath,
		"SharedTypes":     sharedTypesPackage,
		"GoVersion":       goVersion,
		"RequireBlock":    requireBlock,
		"SDKRoot":         sdkRoot,
		"SharedRoot":      sharedRoot,
	}

	files, err := renderGeneratedFiles(data, binaryName, goSum)
	if err != nil {
		return err
	}
	if err := preflightConflicts(absDir, targetDir, files); err != nil {
		return err
	}
	if err := commitGeneratedFiles(ctx, absDir, targetDir, files); err != nil {
		return err
	}

	for _, f := range files {
		fmt.Printf("created %s\n", filepath.Join(targetDir, filepath.FromSlash(f.rel)))
	}
	fmt.Printf("\nGenerated %s capability runtime in %s\n", name, targetDir)
	fmt.Println("\nNext steps:")
	fmt.Printf("  cd %s\n", targetDir)
	fmt.Println("  go build -o " + binaryName + " .")
	fmt.Println("  neuron build   # build and install the capability runtime")

	return nil
}

// validateGeneratedName checks every ':' separated segment before any path is
// constructed. ParseType enforces store-path safety; this stricter rule also
// keeps segments usable as Go module path elements and generated identifiers.
func validateGeneratedName(name string) error {
	parts := strings.Split(name, ":")
	if len(parts) < 2 {
		return fmt.Errorf("must contain at least one ':' separator")
	}
	for _, part := range parts {
		if err := validateIdentifierSegment(part); err != nil {
			return err
		}
	}
	return nil
}

// validateCapabilityName applies the same character rules to a capability
// name, whose dots separate words and whose optional ':' separates logical
// qualifiers. Unlike a runtime name, a single segment is sufficient.
func validateCapabilityName(name string) error {
	for _, part := range strings.Split(name, ":") {
		if err := validateIdentifierSegment(part); err != nil {
			return err
		}
	}
	return nil
}

func validateIdentifierSegment(segment string) error {
	if segment == "" {
		return fmt.Errorf("segment is empty")
	}
	if segment == "." || segment == ".." {
		return fmt.Errorf("segment %q is reserved", segment)
	}
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		digit := c >= '0' && c <= '9'
		if !letter && !digit && c != '-' && c != '_' && c != '.' {
			return fmt.Errorf("segment %q contains unsupported character %q", segment, c)
		}
	}
	return nil
}

// assertContained rejects a target path that escapes the catalog root. The
// segment validation above makes this unreachable for valid names; keeping the
// check at the path-construction boundary prevents a future helper change from
// turning a name into an arbitrary write.
func assertContained(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return fmt.Errorf("target path cannot be compared with the catalog root: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("target path %q escapes %q", target, root)
	}
	return nil
}

// resolveModuleRoots locates the official SDK and shared contracts modules from
// the generator's own source location. Generated projects need absolute
// replaces because they live outside the repository module layout.
func resolveModuleRoots() (string, string, error) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		return "", "", fmt.Errorf("cannot locate the generator source to resolve SDK module roots")
	}
	dir := filepath.Dir(source)
	for {
		sdk := filepath.Join(dir, "packages", "executor-sdks", "golang")
		shared := filepath.Join(dir, "shared")
		if isFile(filepath.Join(sdk, "go.mod")) && isFile(filepath.Join(shared, "go.mod")) {
			sdkRoot, err := filepath.EvalSymlinks(sdk)
			if err != nil {
				return "", "", fmt.Errorf("resolve SDK module root: %w", err)
			}
			sharedRoot, err := filepath.EvalSymlinks(shared)
			if err != nil {
				return "", "", fmt.Errorf("resolve shared module root: %w", err)
			}
			return sdkRoot, sharedRoot, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", "", fmt.Errorf("cannot find %s and %s relative to the generator source; generated projects require the in-repository SDK", sdkModulePath, sharedModulePath)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// sdkModuleRequirements reads the SDK go.mod so generated projects use the
// SDK's Go version and complete dependency graph instead of a copy that can
// drift. The SDK's own replace is intentionally omitted: only the main module's
// replaces are honoured, and the generated project emits its own absolute ones.
func sdkModuleRequirements(sdkRoot string) (string, string, error) {
	data, err := os.ReadFile(filepath.Join(sdkRoot, "go.mod"))
	if err != nil {
		return "", "", fmt.Errorf("read SDK go.mod: %w", err)
	}
	goVersion := ""
	var requires []string
	inBlock := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "go "):
			fields := strings.Fields(trimmed)
			if len(fields) == 2 {
				goVersion = fields[1]
			}
		case trimmed == "require (":
			inBlock = true
		case inBlock && trimmed == ")":
			inBlock = false
		case inBlock && trimmed != "" && !strings.HasPrefix(trimmed, "//"):
			requires = append(requires, "\t"+trimmed)
		}
	}
	if goVersion == "" || len(requires) == 0 {
		return "", "", fmt.Errorf("SDK go.mod does not declare a Go version and requirements")
	}
	return goVersion, strings.Join(requires, "\n") + "\n", nil
}

// renderGeneratedFiles renders every embedded template. Templates are discovered
// from the embedded tree so a release workflow template added later is rendered
// and preflighted by the same code path as the Go files.
func renderGeneratedFiles(data map[string]any, binaryName string, goSum []byte) ([]generatedFile, error) {
	var files []generatedFile
	err := fs.WalkDir(templateFS, "templates", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tmpl") {
			return nil
		}
		raw, err := templateFS.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read template %s: %w", path, err)
		}
		tmpl, err := template.New(entry.Name()).Parse(string(raw))
		if err != nil {
			return fmt.Errorf("parse template %s: %w", path, err)
		}
		var buf strings.Builder
		if err := tmpl.Execute(&buf, data); err != nil {
			return fmt.Errorf("execute template %s: %w", path, err)
		}

		rel := strings.TrimPrefix(filepath.ToSlash(path), "templates/")
		rel = strings.TrimPrefix(rel, "go/")
		rel = strings.TrimSuffix(rel, ".tmpl")
		if rel == "main.go" {
			rel = binaryName + ".go"
		}
		files = append(files, generatedFile{rel: rel, data: []byte(buf.String()), mode: generatedFileMode(rel)})
		return nil
	})
	if err != nil {
		return nil, err
	}

	// The SDK's go.sum is authoritative for the temporary local modules; the
	// generated build must not mutate it, or the build cache never settles.
	files = append(files, generatedFile{rel: "go.sum", data: goSum, mode: 0o644})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, nil
}

func generatedFileMode(rel string) os.FileMode {
	if strings.HasSuffix(rel, ".sh") {
		return 0o755
	}
	return 0o644
}

// preflightConflicts checks the whole directory chain and every output path,
// including the reserved release workflow, before anything is created.
func preflightConflicts(absDir, targetDir string, files []generatedFile) error {
	var conflicts []string
	for _, dir := range directoryChain(absDir, targetDir) {
		info, err := os.Lstat(dir)
		switch {
		case err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0):
			conflicts = append(conflicts, fmt.Sprintf("%s exists but is not a directory", dir))
		case err != nil && !os.IsNotExist(err):
			conflicts = append(conflicts, fmt.Sprintf("%s cannot be inspected: %v", dir, err))
		}
	}

	rels := map[string]struct{}{releaseWorkflowPath: {}}
	for _, f := range files {
		rels[f.rel] = struct{}{}
	}
	for rel := range rels {
		path := filepath.Join(targetDir, filepath.FromSlash(rel))
		_, err := os.Lstat(path)
		switch {
		case err == nil:
			conflicts = append(conflicts, fmt.Sprintf("%s already exists", path))
		case !os.IsNotExist(err):
			conflicts = append(conflicts, fmt.Sprintf("%s cannot be inspected: %v", path, err))
		}
	}

	if len(conflicts) != 0 {
		sort.Strings(conflicts)
		return fmt.Errorf("generation refused because of existing paths: %s", strings.Join(conflicts, "; "))
	}
	return nil
}

// directoryChain returns the root, target, and every directory between them.
func directoryChain(root, target string) []string {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return []string{root, target}
	}
	chain := []string{root}
	current := root
	if rel != "." {
		for _, part := range strings.Split(rel, string(os.PathSeparator)) {
			current = filepath.Join(current, part)
			chain = append(chain, current)
		}
	}
	return chain
}

// commitGeneratedFiles stages the rendered tree beside the target and commits
// it with a single directory rename when the target is absent. When the target
// directory already exists, files are moved in one by one and rolled back if a
// move fails.
func commitGeneratedFiles(ctx context.Context, absDir, targetDir string, files []generatedFile) error {
	root := filepath.VolumeName(absDir) + string(os.PathSeparator)
	createdDirs, err := mkdirAllTracked(root, filepath.Dir(targetDir))
	if err != nil {
		rollbackDirs(createdDirs)
		return fmt.Errorf("create parent directories for %s: %w", targetDir, err)
	}

	stageDir, err := os.MkdirTemp(filepath.Dir(targetDir), ".new-capability-runtime-*")
	if err != nil {
		rollbackDirs(createdDirs)
		return fmt.Errorf("stage generated capability runtime: %w", err)
	}
	defer os.RemoveAll(stageDir)

	for _, f := range files {
		staged := filepath.Join(stageDir, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(staged), 0o755); err != nil {
			_ = os.RemoveAll(stageDir)
			rollbackDirs(createdDirs)
			return fmt.Errorf("stage %s: %w", f.rel, err)
		}
		if err := os.WriteFile(staged, f.data, f.mode); err != nil {
			_ = os.RemoveAll(stageDir)
			rollbackDirs(createdDirs)
			return fmt.Errorf("stage %s: %w", f.rel, err)
		}
	}
	if err := ctx.Err(); err != nil {
		_ = os.RemoveAll(stageDir)
		rollbackDirs(createdDirs)
		return fmt.Errorf("generate capability runtime: %w", err)
	}

	info, err := os.Lstat(targetDir)
	if os.IsNotExist(err) {
		if err := os.Rename(stageDir, targetDir); err != nil {
			_ = os.RemoveAll(stageDir)
			rollbackDirs(createdDirs)
			return fmt.Errorf("commit generated capability runtime: %w", err)
		}
		return nil
	}
	if err != nil {
		_ = os.RemoveAll(stageDir)
		rollbackDirs(createdDirs)
		return fmt.Errorf("inspect %s: %w", targetDir, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		_ = os.RemoveAll(stageDir)
		rollbackDirs(createdDirs)
		return fmt.Errorf("generation refused: %s exists but is not a directory", targetDir)
	}

	var moved []string
	var extraDirs []string
	rollback := func() {
		for i := len(moved) - 1; i >= 0; i-- {
			_ = os.Remove(moved[i])
		}
		_ = os.RemoveAll(stageDir)
		rollbackDirs(append(extraDirs, createdDirs...))
	}
	for _, f := range files {
		output := filepath.Join(targetDir, filepath.FromSlash(f.rel))
		dirs, err := mkdirAllTracked(targetDir, filepath.Dir(output))
		if err != nil {
			rollback()
			return fmt.Errorf("create directory for %s: %w", output, err)
		}
		extraDirs = append(extraDirs, dirs...)
		if err := os.Rename(filepath.Join(stageDir, filepath.FromSlash(f.rel)), output); err != nil {
			rollback()
			return fmt.Errorf("commit %s: %w", output, err)
		}
		moved = append(moved, output)
	}
	return nil
}

// mkdirAllTracked creates directories and records exactly what it created so a
// failed commit can restore the previous tree.
func mkdirAllTracked(root, target string) ([]string, error) {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return nil, err
	}
	var created []string
	if rel == "." || rel == "" {
		return created, nil
	}
	current := root
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		current = filepath.Join(current, part)
		_, err := os.Lstat(current)
		switch {
		case err == nil:
			continue
		case !os.IsNotExist(err):
			return created, err
		}
		if err := os.Mkdir(current, 0o755); err != nil {
			return created, err
		}
		created = append(created, current)
	}
	return created, nil
}

func rollbackDirs(dirs []string) {
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i])
	}
}

// jsonString quotes a value for embedding in the generated runtime.json.
func jsonString(value string) string {
	// Marshaling a string cannot fail.
	quoted, _ := json.Marshal(value)
	return string(quoted)
}
