// Package testutil は試験だけが使う道具。
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TypeScriptDir は、試験に使う TypeScript のコンパイラ（node_modules/typescript のディレクトリ）を返す。
// MAMORI_TEST_TYPESCRIPT に置き場を書く。無い・node が無いときは試験を飛ばす（ネットワークで取らない）。
func TypeScriptDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("MAMORI_TEST_TYPESCRIPT")
	if dir == "" {
		t.Skip("MAMORI_TEST_TYPESCRIPT（node_modules/typescript の置き場）が無い")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node が無い")
	}
	if _, err := os.Stat(filepath.Join(dir, "package.json")); err != nil {
		t.Fatalf("MAMORI_TEST_TYPESCRIPT が typescript のディレクトリでない: %v", err)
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
