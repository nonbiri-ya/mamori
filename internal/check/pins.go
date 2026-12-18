package check

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/config"
)

// Pin は固定したファイルの 1 行。
type Pin struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// pinsHeader は表の頭に書く説明。
const pinsHeader = "# mamori の固定したファイルの表（sha256  パス）。足すのは `mamori pin <path>`。書き換え・消しは mamori check で落ちる\n"

// ParsePins は表を読む（sha256sum の出力と同じ形。# で始まる行と空行は飛ばす）。
func ParsePins(b []byte) ([]Pin, error) {
	var pins []Pin
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sum, p, ok := strings.Cut(line, "  ")
		if !ok || len(sum) != sha256.Size*2 || p == "" {
			return nil, &config.Error{Msgs: []string{fmt.Sprintf("固定したファイルの表の %d 行目の形が違う（`<sha256>  <パス>`）", n)}}
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, &config.Error{Msgs: []string{fmt.Sprintf("固定したファイルの表の %d 行目の sha256 が 16 進でない", n)}}
		}
		if err := validPinPath(p); err != nil {
			return nil, &config.Error{Msgs: []string{fmt.Sprintf("固定したファイルの表の %d 行目: %v", n, err)}}
		}
		if seen[p] {
			return nil, &config.Error{Msgs: []string{fmt.Sprintf("固定したファイルの表の %d 行目: %s が重なっている", n, p)}}
		}
		seen[p] = true
		pins = append(pins, Pin{Path: p, SHA256: strings.ToLower(sum)})
	}
	return pins, sc.Err()
}

// validPinPath は、表のパスがリポジトリの中の相対パス（/ 区切り・整った形）かを確かめる。
func validPinPath(p string) error {
	clean := path.Clean(p)
	if path.IsAbs(p) || strings.Contains(p, `\`) || clean != p || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("%q はリポジトリの根からの整った相対パスでない", p)
	}
	if clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return fmt.Errorf("%q は .git の下", p)
	}
	return nil
}

// FormatPins は表を書く形にする（パスの順）。
func FormatPins(pins []Pin) []byte {
	sorted := append([]Pin(nil), pins...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var b bytes.Buffer
	b.WriteString(pinsHeader)
	for _, p := range sorted {
		fmt.Fprintf(&b, "%s  %s\n", p.SHA256, p.Path)
	}
	return b.Bytes()
}

// LoadPins はリポジトリの表を読む。表が無ければ空。
func LoadPins(root string, cfg *config.Config) ([]Pin, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(cfg.PinsPath())))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParsePins(b)
}

// 固定したファイルを読めないわけ。
var (
	errPinMissing   = errors.New("固定したファイルが消えた")
	errPinCase      = errors.New("固定したファイルが消えた（名前の大文字小文字が違うファイルはある）")
	errPinNotFile   = errors.New("固定したファイルが普通のファイルでなくなった")
	errPinOutside   = errors.New("固定したファイルがリポジトリの外を指している")
	errPinsFileLink = errors.New("固定したファイルの表がリンクになっている（表はリポジトリの中の普通のファイルにする）")
)

// pinFileSHA256 は、リポジトリの中の固定したファイルの sha256 を流しながら求める（大きいファイルを丸ごと読まない）。
// 名前の大文字小文字が違うだけのファイル（大文字小文字を分けないファイルシステム）・リポジトリの外を指すリンクは読まない。
func pinFileSHA256(root, rel string) (string, error) {
	file := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errPinMissing
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errPinNotFile
	}
	if exact, err := exactCase(root, rel); err != nil {
		return "", err
	} else if !exact {
		return "", errPinCase
	}
	if inside, err := insideRoot(root, file); err != nil {
		return "", err
	} else if !inside {
		return "", errPinOutside
	}
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// exactCase は、rel の各階層が、大文字小文字まで同じ名前でディレクトリにあるかを返す。
func exactCase(root, rel string) (bool, error) {
	dir := root
	for _, seg := range strings.Split(rel, "/") {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false, err
		}
		found := false
		for _, e := range entries {
			if e.Name() == seg {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
		dir = filepath.Join(dir, seg)
	}
	return true, nil
}

// insideRoot は、リンクを解いた file がリポジトリの根の下にあるかを返す。
func insideRoot(root, file string) (bool, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false, err
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil {
		return false, nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// CheckPins は、表のファイルが全部あって、中身が表の sha256 と同じかを見る。読めないファイルも落とす。
func CheckPins(root string, cfg *config.Config) (*Result, error) {
	r := newResult(Pins)
	pins, err := LoadPins(root, cfg)
	if err != nil {
		return nil, err
	}
	for _, p := range pins {
		got, err := pinFileSHA256(root, p.Path)
		switch {
		case err != nil:
			msg := err.Error()
			if !errors.Is(err, errPinMissing) && !errors.Is(err, errPinCase) && !errors.Is(err, errPinNotFile) && !errors.Is(err, errPinOutside) {
				msg = "固定したファイルを読めない: " + msg
			}
			r.fail(Finding{Path: p.Path, Message: msg})
		case got != p.SHA256:
			r.fail(Finding{Path: p.Path, Subject: got, Message: fmt.Sprintf("固定したファイルが書き換わった（表 %s…、今 %s…）", p.SHA256[:12], got[:12])})
		}
	}
	r.Summary = fmt.Sprintf("%d ファイルを確かめた", len(pins))
	return r, nil
}

// mamori pin の 1 件の結果の状態。
const (
	PinAdded     = "added"
	PinUnchanged = "unchanged"
)

// PinResult は mamori pin の 1 件の結果。
type PinResult struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	// Status は PinAdded（足した）・PinUnchanged（同じ中身で表にある）。
	Status string `json:"status"`
}

// PinConflictError は、表にあるファイルの中身が表と違うので足せないこと（終了の番号 1）。
type PinConflictError struct{ Paths []string }

func (e *PinConflictError) Error() string {
	return "固定したファイルの中身が表と違うので足せない（書き換えは認めない）: " + strings.Join(e.Paths, ", ")
}

// AddPins は、パスを表に足す。ディレクトリを渡したときは、その下の git が追う（無視されていない）ファイルだけを足す。
// 設定ファイルと表そのものは足さない。表にあって中身が違うファイルは足さずに PinConflictError にする（書き換えを表の上書きで黙らせない）。
// args はリポジトリの根からの相対か、cwd からの相対・絶対のパス。repoFiles は gitx.ListFiles の結果。
func AddPins(root, cwd string, cfg *config.Config, args, repoFiles []string) ([]PinResult, error) {
	pinsFile := filepath.Join(root, filepath.FromSlash(cfg.PinsPath()))
	if info, err := os.Lstat(pinsFile); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return nil, errPinsFileLink
	}
	pins, err := LoadPins(root, cfg)
	if err != nil {
		return nil, err
	}
	byPath := map[string]string{}
	for _, p := range pins {
		byPath[p.Path] = p.SHA256
	}
	own := func(rel string) bool { return rel == config.FileName || rel == cfg.PinsPath() }
	var targets []string
	for _, a := range args {
		abs := a
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, a)
		}
		relOS, err := filepath.Rel(root, abs)
		if err != nil || relOS == ".." || strings.HasPrefix(relOS, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s はリポジトリの外", a)
		}
		rel := filepath.ToSlash(relOS)
		info, err := os.Lstat(abs)
		if err != nil {
			return nil, err
		}
		switch {
		case info.IsDir():
			n := 0
			for _, f := range repoFiles {
				if (rel == "." || strings.HasPrefix(f, rel+"/")) && !own(f) {
					targets = append(targets, f)
					n++
				}
			}
			if n == 0 {
				return nil, fmt.Errorf("%s の下に git が追うファイルが無い", a)
			}
		case !info.Mode().IsRegular():
			return nil, fmt.Errorf("%s は普通のファイルでない", a)
		case own(rel):
			return nil, fmt.Errorf("%s は mamori の設定・表なので固定しない", a)
		default:
			targets = append(targets, rel)
		}
	}
	var results []PinResult
	var conflicts []string
	for _, t := range targets {
		if err := validPinPath(t); err != nil {
			return nil, err
		}
		sum, err := pinFileSHA256(root, t)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		switch old, ok := byPath[t]; {
		case !ok:
			byPath[t] = sum
			pins = append(pins, Pin{Path: t, SHA256: sum})
			results = append(results, PinResult{Path: t, SHA256: sum, Status: PinAdded})
		case old == sum:
			results = append(results, PinResult{Path: t, SHA256: sum, Status: PinUnchanged})
		default:
			conflicts = append(conflicts, t)
		}
	}
	if len(conflicts) > 0 {
		return nil, &PinConflictError{Paths: conflicts}
	}
	if err := os.MkdirAll(filepath.Dir(pinsFile), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(pinsFile, FormatPins(pins), 0o644); err != nil {
		return nil, err
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Path < results[j].Path })
	return results, nil
}
