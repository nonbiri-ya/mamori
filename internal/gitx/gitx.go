// Package gitx は、検査に要る git の読み取りだけを持つ。
package gitx

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// ListFiles は、root の下の、git が追っているファイルと、無視されていない新しいファイルを返す（/ 区切りの相対パス）。
// git のリポジトリでなければ、.git を除いてディレクトリを歩く。
func ListFiles(root string) ([]string, error) {
	cmd := command(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--deduplicate")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if strings.Contains(stderr.String(), "not a git repository") {
			return walk(root)
		}
		return nil, fmt.Errorf("git ls-files: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f == "" {
			continue
		}
		// 消したがまだコミットしていないファイルは、git ls-files --cached に残る
		if _, err := fs.Stat(os.DirFS(root), f); err != nil {
			continue
		}
		files = append(files, f)
	}
	sort.Strings(files)
	return files, nil
}

func walk(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// Show は ref の時点のファイルの中身を返す。ファイルが無ければ found が false。
func Show(root, ref, relPath string) (content []byte, found bool, err error) {
	if out, err := run(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil || len(bytes.TrimSpace(out)) == 0 {
		return nil, false, fmt.Errorf("基点 %q が git に無い", ref)
	}
	prefix, err := run(root, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, false, err
	}
	full := strings.TrimSpace(string(prefix)) + relPath
	// 無いことと読めないことを分ける（cat-file -e はどちらも失敗になる）。ls-tree は、無ければ空で成功する
	listed, err := run(root, "ls-tree", "-z", "--full-tree", "--name-only", ref, "--", full)
	if err != nil {
		return nil, false, err
	}
	if len(bytes.TrimRight(listed, "\x00")) == 0 {
		return nil, false, nil
	}
	out, err := run(root, "show", ref+":"+full)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// command は git を流す形を作る。誤りの文を読むので、表示の言葉を英語に決める。
func command(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=C")
	return cmd
}

func run(dir string, args ...string) ([]byte, error) {
	cmd := command(dir, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
