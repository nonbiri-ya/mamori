package check

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
		if seen[p] {
			return nil, &config.Error{Msgs: []string{fmt.Sprintf("固定したファイルの表の %d 行目: %s が重なっている", n, p)}}
		}
		seen[p] = true
		pins = append(pins, Pin{Path: p, SHA256: strings.ToLower(sum)})
	}
	return pins, sc.Err()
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

func fileSHA256(file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// CheckPins は、表のファイルが全部あって、中身が表の sha256 と同じかを見る。
func CheckPins(root string, cfg *config.Config) (*Result, error) {
	r := newResult(Pins)
	pins, err := LoadPins(root, cfg)
	if err != nil {
		return nil, err
	}
	for _, p := range pins {
		got, err := fileSHA256(filepath.Join(root, filepath.FromSlash(p.Path)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			r.fail(Finding{Path: p.Path, Message: "固定したファイルが消えた"})
		case err != nil:
			return nil, err
		case got != p.SHA256:
			r.fail(Finding{Path: p.Path, Subject: got, Message: fmt.Sprintf("固定したファイルが書き換わった（表 %s…、今 %s…）", p.SHA256[:12], got[:12])})
		}
	}
	r.Summary = fmt.Sprintf("%d ファイルを確かめた", len(pins))
	return r, nil
}

// PinResult は mamori pin の 1 件の結果。
type PinResult struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	// Status は added（足した）・unchanged（同じ中身で表にある）。
	Status string `json:"status"`
}

// PinConflictError は、表にあるファイルの中身が表と違うので足せないこと（終了の番号 1）。
type PinConflictError struct{ Paths []string }

func (e *PinConflictError) Error() string {
	return "固定したファイルの中身が表と違うので足せない（書き換えは認めない）: " + strings.Join(e.Paths, ", ")
}

// AddPins は、パス（ディレクトリなら下のファイル全部）を表に足す。
// 表にあって中身が違うファイルは足さずに誤りにする（書き換えを表の上書きで黙らせない）。
// args はリポジトリの根からの相対か、cwd からの相対・絶対のパス。
func AddPins(root, cwd string, cfg *config.Config, args []string) ([]PinResult, error) {
	pins, err := LoadPins(root, cfg)
	if err != nil {
		return nil, err
	}
	byPath := map[string]string{}
	for _, p := range pins {
		byPath[p.Path] = p.SHA256
	}
	var targets []string
	for _, a := range args {
		abs := a
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, a)
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s はリポジトリの外", a)
		}
		err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("%s は普通のファイルでない", p)
			}
			r, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			targets = append(targets, filepath.ToSlash(r))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	var results []PinResult
	var conflicts []string
	for _, t := range targets {
		sum, err := fileSHA256(filepath.Join(root, filepath.FromSlash(t)))
		if err != nil {
			return nil, err
		}
		switch old, ok := byPath[t]; {
		case !ok:
			byPath[t] = sum
			pins = append(pins, Pin{Path: t, SHA256: sum})
			results = append(results, PinResult{Path: t, SHA256: sum, Status: "added"})
		case old == sum:
			results = append(results, PinResult{Path: t, SHA256: sum, Status: "unchanged"})
		default:
			conflicts = append(conflicts, t)
		}
	}
	if len(conflicts) > 0 {
		return nil, &PinConflictError{Paths: conflicts}
	}
	pinsFile := filepath.Join(root, filepath.FromSlash(cfg.PinsPath()))
	if err := os.MkdirAll(filepath.Dir(pinsFile), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(pinsFile, FormatPins(pins), 0o644); err != nil {
		return nil, err
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Path < results[j].Path })
	return results, nil
}

// pathUnder は、p が dir の下（dir 自身を含む）かを返す。
func pathUnder(p, dir string) bool {
	dir = path.Clean(dir)
	return dir == "." || p == dir || strings.HasPrefix(p, dir+"/")
}
