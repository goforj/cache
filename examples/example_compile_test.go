// Package examples verifies that the generated API examples remain buildable.
package examples

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestExamplesBuild verifies every generated example compiles with its documented build tags.
func TestExamplesBuild(t *testing.T) {
	t.Parallel()
	examplesDir := "."

	entries, err := os.ReadDir(examplesDir)
	if err != nil {
		t.Fatalf("cannot read examples directory: %v", err)
	}

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}

		// CAPTURE LOOP VARS
		name := e.Name()
		path := filepath.Join(examplesDir, name)

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if err := buildExampleWithoutTags(path); err != nil {
				t.Fatalf("example %q failed to build:\n%s", name, err)
			}
		})
	}
}

// abs resolves overlay paths because the Go tool requires absolute replacement targets.
func abs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		panic(err)
	}
	return a
}

// buildExampleWithoutTags compiles an example through an overlay after removing environment-specific constraints.
func buildExampleWithoutTags(exampleDir string) error {
	orig := filepath.Join(exampleDir, "main.go")

	src, err := os.ReadFile(orig)
	if err != nil {
		return fmt.Errorf("read main.go: %w", err)
	}

	clean := stripBuildTags(src)

	tmpDir, err := os.MkdirTemp("", "example-overlay-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	tmpFile := filepath.Join(tmpDir, "main.go")
	if err := os.WriteFile(tmpFile, clean, 0644); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte(exampleBuildGoMod()), 0644); err != nil {
		return err
	}

	overlay := map[string]any{
		"Replace": map[string]string{
			abs(orig): abs(tmpFile),
		},
	}

	overlayJSON, err := json.Marshal(overlay)
	if err != nil {
		return err
	}

	overlayPath := filepath.Join(tmpDir, "overlay.json")
	if err := os.WriteFile(overlayPath, overlayJSON, 0644); err != nil {
		return err
	}

	cmd := exec.Command(
		"go", "build",
		"-mod=mod",
		"-overlay", overlayPath,
		"-o", os.DevNull,
		".",
	)
	cmd.Dir = tmpDir
	cmd.Env = append(os.Environ(), "GOWORK=off")

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return errors.New(stderr.String())
	}

	return nil
}

// exampleBuildGoMod describes local replacements for every module imported by generated examples.
func exampleBuildGoMod() string {
	root := abs("..")
	sep := string(filepath.Separator)
	rootSlash := filepath.ToSlash(root)
	if runtime.GOOS == "windows" {
		// keep local replaces forward-slashed in go.mod for portability/parsing
		rootSlash = strings.ReplaceAll(root, sep, "/")
	}
	lines := []string{
		"module examplebuild",
		"",
		"go 1.27.0",
		"",
		"require (",
		"\tgoforj.dev/cache v0.0.0",
		"\tgoforj.dev/cache/cachecore v0.0.0",
		"\tgoforj.dev/cache/driver/rediscache v0.0.0",
		"\tgoforj.dev/cache/driver/memcachedcache v0.0.0",
		"\tgoforj.dev/cache/driver/natscache v0.0.0",
		"\tgoforj.dev/cache/driver/dynamocache v0.0.0",
		"\tgoforj.dev/cache/driver/sqlcore v0.0.0",
		"\tgoforj.dev/cache/driver/sqlitecache v0.0.0",
		"\tgoforj.dev/cache/driver/postgrescache v0.0.0",
		"\tgoforj.dev/cache/driver/mysqlcache v0.0.0",
		")",
		"",
		"replace goforj.dev/cache => " + rootSlash,
		"replace goforj.dev/cache/cachecore => " + rootSlash + "/cachecore",
		"replace goforj.dev/cache/driver/rediscache => " + rootSlash + "/driver/rediscache",
		"replace goforj.dev/cache/driver/memcachedcache => " + rootSlash + "/driver/memcachedcache",
		"replace goforj.dev/cache/driver/natscache => " + rootSlash + "/driver/natscache",
		"replace goforj.dev/cache/driver/dynamocache => " + rootSlash + "/driver/dynamocache",
		"replace goforj.dev/cache/driver/sqlcore => " + rootSlash + "/driver/sqlcore",
		"replace goforj.dev/cache/driver/sqlitecache => " + rootSlash + "/driver/sqlitecache",
		"replace goforj.dev/cache/driver/postgrescache => " + rootSlash + "/driver/postgrescache",
		"replace goforj.dev/cache/driver/mysqlcache => " + rootSlash + "/driver/mysqlcache",
		"",
	}
	return strings.Join(lines, "\n")
}

// stripBuildTags removes leading constraints so compile tests can cover every generated example.
func stripBuildTags(src []byte) []byte {
	lines := strings.Split(string(src), "\n")

	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])

		if strings.HasPrefix(line, "//go:build") ||
			strings.HasPrefix(line, "// +build") ||
			line == "" {
			i++
			continue
		}

		break
	}

	return []byte(strings.Join(lines[i:], "\n"))
}

// TestQuickStartOutput verifies both README examples run independently.
func TestQuickStartOutput(t *testing.T) {
	for _, directory := range []string{"quickstart", "quickstart_operations"} {
		t.Run(directory, func(t *testing.T) {
			runQuickStart(t, directory)
		})
	}
}

// runQuickStart checks the output documented next to each call in the example.
func runQuickStart(t *testing.T, directory string) {
	t.Helper()
	cmd := exec.Command("go", "run", "./"+directory)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	output, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("run quick start: %v\n%s", err, exit.Stderr)
		}
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(directory, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for line := range strings.Lines(string(source)) {
		if expected, ok := strings.CutPrefix(strings.TrimSpace(line), "// Output: "); ok {
			want.WriteString(expected)
			want.WriteByte('\n')
		}
	}
	if want.Len() == 0 {
		t.Fatal("quick start is missing its expected output")
	}
	if string(output) != want.String() {
		t.Fatalf("quick start output = %q, want %q", output, want.String())
	}
}
