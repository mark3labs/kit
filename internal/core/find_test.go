package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"charm.land/fantasy"
)

// TestFindPatternWithDirectory runs each pattern through both backends of the
// find tool. The fd cases need fd on PATH and are skipped without it.
func TestFindPatternWithDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("find is a different program on Windows")
	}

	// The name of the search directory has glob and regex characters, and the
	// tool gets it through a symlink.
	realRoot := filepath.Join(t.TempDir(), "My [app] {a,b} (1)+^$ *")
	for _, name := range []string{
		"top.spec.ts",
		"src/y.spec.ts",
		"src/a/x.spec.ts",
		"src/a/b/z.spec.ts",
		"src/a/xspec.ts",
		"src/a/page1.ts",
		"src/a/page22.ts",
		"src/a/page+.ts",
		"src/ü/é.ts",
		"src/n.ts",
		"src/].ts",
		"src/file1.ts",
		"src/file*.ts",
		"lib/src/y.spec.ts",
		"mysrc/y.spec.ts",
	} {
		p := filepath.Join(realRoot, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Fatal(err)
	}

	allSpecs := []string{
		"lib/src/y.spec.ts", "mysrc/y.spec.ts", "src/a/b/z.spec.ts",
		"src/a/x.spec.ts", "src/y.spec.ts", "top.spec.ts",
	}
	patterns := []struct {
		pattern string
		want    []string
	}{
		{"*.spec.ts", allSpecs},
		{"**/*.spec.ts", allSpecs},
		{"src/**/*.spec.ts", []string{"src/a/b/z.spec.ts", "src/a/x.spec.ts", "src/y.spec.ts"}},
		{"src/*.spec.ts", []string{"src/y.spec.ts"}},
		{"src/*/*.spec.ts", []string{"src/a/x.spec.ts"}},
		{"**/src/*.spec.ts", []string{"lib/src/y.spec.ts", "src/y.spec.ts"}},
		{"src/a/page?.ts", []string{"src/a/page+.ts", "src/a/page1.ts"}},
		{"src/a/page[0-9].ts", []string{"src/a/page1.ts"}},
		{"src/a/page[!0-9].ts", []string{"src/a/page+.ts"}},
		{"src/a/page+.ts", []string{"src/a/page+.ts"}},
		{"src/ü/*.ts", []string{"src/ü/é.ts"}},
		{"src/a/*", []string{
			"src/a/page+.ts", "src/a/page1.ts", "src/a/page22.ts", "src/a/x.spec.ts", "src/a/xspec.ts",
		}},
		{"src/[!]].ts", []string{"src/n.ts"}},
		{`src/file\*.ts`, []string{"src/file*.ts"}},
		{"src/b/*.spec.ts", nil},
	}
	backends := []struct {
		name string
		run  func(ctx context.Context, pattern, searchPath string, limit int) (fantasy.ToolResponse, error)
	}{
		{"fd", findWithFd},
		{"find", findWithFind},
	}

	for _, backend := range backends {
		for _, root := range []struct{ name, path string }{{"dir", realRoot}, {"symlink", link + "/"}} {
			for _, tc := range patterns {
				t.Run(backend.name+"/"+root.name+"/"+strings.ReplaceAll(tc.pattern, "/", "_"), func(t *testing.T) {
					if _, err := exec.LookPath(backend.name); err != nil {
						t.Skipf("%s is not installed", backend.name)
					}
					resp, err := backend.run(context.Background(), tc.pattern, root.path, 1000)
					if err != nil {
						t.Fatal(err)
					}
					if got := foundFiles(resp.Content, root.path); !slices.Equal(got, tc.want) {
						t.Errorf("find %q:\n got %q\nwant %q", tc.pattern, got, tc.want)
					}
				})
			}
		}
	}
}

// TestFindWithFdIgnoresCaseOfSearchDirectory checks that a pattern with a
// directory keeps the case rule of fd: no uppercase letter, no case check.
func TestFindWithFdIgnoresCaseOfSearchDirectory(t *testing.T) {
	if _, err := exec.LookPath("fd"); err != nil {
		t.Skip("fd is not installed")
	}
	root := filepath.Join(t.TempDir(), "Upper")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "README.MD"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for pattern, want := range map[string][]string{
		"*.md":      {"docs/README.MD"},
		"docs/*.md": {"docs/README.MD"},
		"Docs/*.md": nil,
	} {
		resp, err := findWithFd(context.Background(), pattern, root, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if got := foundFiles(resp.Content, root); !slices.Equal(got, want) {
			t.Errorf("find %q: got %q, want %q", pattern, got, want)
		}
	}
}

// foundFiles returns the sorted paths in the output of the find tool, relative
// to root. It is nil when the tool found no files.
func foundFiles(content, root string) []string {
	if content == "No files found." {
		return nil
	}
	files := strings.Split(content, "\n")
	for i, f := range files {
		f = strings.TrimPrefix(f, strings.TrimSuffix(root, "/")+"/")
		files[i] = strings.TrimPrefix(f, "./")
	}
	slices.Sort(files)
	return files
}
