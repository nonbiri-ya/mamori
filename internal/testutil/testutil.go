// Package testutil は試験だけが使う道具。
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TypeScriptDir は、試験に使う TypeScript のコンパイラ（node_modules/typescript のディレクトリ）を返す。
// 既定は、版を固定した internal/testutil/typescript（npm ci --prefix internal/testutil/typescript で入れる）。
// MAMORI_TEST_TYPESCRIPT で別の置き場を渡せる。無い・node が無いときは試験を落とす（TS の読みを試さずに通さない）。
func TypeScriptDir(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node が無い（TS の読みの試験に要る）")
	}
	dir := os.Getenv("MAMORI_TEST_TYPESCRIPT")
	if dir == "" {
		_, self, _, _ := runtime.Caller(0)
		dir = filepath.Join(filepath.Dir(self), "typescript", "node_modules", "typescript")
	}
	if _, err := os.Stat(filepath.Join(dir, "package.json")); err != nil {
		t.Fatalf("TypeScript が無い（npm ci --prefix internal/testutil/typescript で入れる）: %v", err)
	}
	return dir
}

// LinkTypeScript は、root/node_modules/typescript に試験用のコンパイラへのリンクを張る。
func LinkTypeScript(t *testing.T, root, tsDir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tsDir, filepath.Join(root, "node_modules", "typescript")); err != nil {
		t.Fatal(err)
	}
}
