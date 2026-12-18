package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=テスト太郎", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=テスト太郎", "GIT_COMMITTER_EMAIL=test@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, root, rel, c string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListFiles(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, ".gitignore", "ignored/\n")
	write(t, root, "a.txt", "a")
	write(t, root, "sub/名前 空白.txt", "b")
	write(t, root, "ignored/x.txt", "x")
	write(t, root, "gone.txt", "g")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "c")
	write(t, root, "new.txt", "n")
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := ListFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", "a.txt", "new.txt", "sub/名前 空白.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
}

func TestListFilesNotGit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "a")
	write(t, root, ".git/HEAD", "x") // 壊れた .git は歩かない
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	got, err := ListFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"a.txt"}) {
		t.Fatalf("%q", got)
	}
}

func TestShow(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "sub/.mamori.yaml", "version: 1\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "c")
	sub := filepath.Join(root, "sub")

	b, found, err := Show(sub, "HEAD", ".mamori.yaml")
	if err != nil || !found || string(b) != "version: 1\n" {
		t.Fatalf("%q %v %v", b, found, err)
	}
	// 基点にファイルが無い（誤りではない）
	if _, found, err := Show(sub, "HEAD", "none.txt"); err != nil || found {
		t.Fatalf("%v %v", found, err)
	}
	// 基点が無い・引数に見える値は誤り
	for _, ref := range []string{"no-such", "--help", "HEAD;touch x", "HEAD:sub"} {
		if _, _, err := Show(sub, ref, ".mamori.yaml"); err == nil || !strings.Contains(err.Error(), "基点") {
			t.Errorf("%q: %v", ref, err)
		}
	}
}
