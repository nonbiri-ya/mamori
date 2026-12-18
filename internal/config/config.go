// Package config は、リポジトリの .mamori.yaml を読み、確かめる。
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/nonbiri-ya/mamori/internal/glob"
)

// FileName は設定ファイルの名前。リポジトリの根に置く。
const FileName = ".mamori.yaml"

// DefaultPinsFile は固定したファイルの表の既定の置き場。
const DefaultPinsFile = ".mamori/pins.txt"

// SupportedVersion は読める設定の版。
const SupportedVersion = 1

// Config は .mamori.yaml の中身。
type Config struct {
	Version    int         `yaml:"version" json:"version"`
	Components []Component `yaml:"components" json:"components"`
	Owners     Owners      `yaml:"owners" json:"owners"`
	Deps       Deps        `yaml:"deps" json:"deps"`
	Pins       Pins        `yaml:"pins" json:"pins"`
	Guards     []Guard     `yaml:"guards" json:"guards"`
}

// Component は部品。持ち主の表（パス → 部品）と、設計の節へのリンクを持つ。
type Component struct {
	Name        string   `yaml:"name" json:"name"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
	Paths       []string `yaml:"paths" json:"paths"`
	Exclude     []string `yaml:"exclude,omitempty" json:"exclude,omitempty"`
	Design      []string `yaml:"design,omitempty" json:"design,omitempty"`
}

// Owners は持ち主の検査の対象外を決める。
type Owners struct {
	// Generated は生成物。持ち主が無くても落ちない。
	Generated []string `yaml:"generated,omitempty" json:"generated,omitempty"`
	// Exclude は検査の対象外（設定ファイル・README など）。
	Exclude []string `yaml:"exclude,omitempty" json:"exclude,omitempty"`
}

// Deps は依存の向きの決まり。
type Deps struct {
	Go *GoDeps `yaml:"go,omitempty" json:"go,omitempty"`
	TS *TSDeps `yaml:"ts,omitempty" json:"ts,omitempty"`
}

// GoDeps は Go のパッケージの決まり。from・deny は import パスの glob。
type GoDeps struct {
	// Dir は go.mod のあるディレクトリ（リポジトリの根からの相対）。
	Dir string `yaml:"dir,omitempty" json:"dir,omitempty"`
	// Tests が true なら、試験のファイルの import も見る。
	Tests bool `yaml:"tests,omitempty" json:"tests,omitempty"`
	// Exclude は読まないファイルの glob（リポジトリの根からの相対）。
	Exclude []string   `yaml:"exclude,omitempty" json:"exclude,omitempty"`
	Rules   []DepsRule `yaml:"rules" json:"rules"`
}

// TSDeps は TS の決まり。from はファイルの glob、deny は import の指定（書いたまま）か、相対の指定を解いたリポジトリの中のパスの glob。
type TSDeps struct {
	// Exclude は読まないファイルの glob（リポジトリの根からの相対）。
	Exclude []string   `yaml:"exclude,omitempty" json:"exclude,omitempty"`
	Rules   []DepsRule `yaml:"rules" json:"rules"`
}

// DepsRule は「from は deny を使ってはいけない。理由は reason」の 1 行。
type DepsRule struct {
	From   []string `yaml:"from" json:"from"`
	Deny   []string `yaml:"deny" json:"deny"`
	Reason string   `yaml:"reason" json:"reason"`
	// Transitive が true なら、間接の依存（Go の Deps）も見る。Go だけ。
	Transitive bool `yaml:"transitive,omitempty" json:"transitive,omitempty"`
}

// Pins は固定したファイルの表の置き場。
type Pins struct {
	File string `yaml:"file,omitempty" json:"file,omitempty"`
}

// Guard は守りの試験。
type Guard struct {
	Name string `yaml:"name" json:"name"`
	// Package は試験のパッケージの import パスの glob。必ず書く（ほかのパッケージの同じ名前の試験で通さない）。
	Package   string `yaml:"package" json:"package"`
	Reason    string `yaml:"reason" json:"reason"`
	Component string `yaml:"component,omitempty" json:"component,omitempty"`
}

// Error は設定の誤り（終了の番号 2）。
type Error struct{ Msgs []string }

func (e *Error) Error() string {
	return "設定の誤り: " + strings.Join(e.Msgs, "; ")
}

// IsConfigError は err が設定の誤りかを返す。
func IsConfigError(err error) bool {
	var ce *Error
	return errors.As(err, &ce)
}

// PinsPath は固定したファイルの表のパス（リポジトリの根からの相対）。
func (c *Config) PinsPath() string {
	if c.Pins.File == "" {
		return DefaultPinsFile
	}
	return c.Pins.File
}

// GoDir は go.mod のあるディレクトリ（リポジトリの根からの相対）。
func (c *Config) GoDir() string {
	if c.Deps.Go == nil || c.Deps.Go.Dir == "" {
		return "."
	}
	return c.Deps.Go.Dir
}

// Component は名前で部品を引く。
func (c *Config) Component(name string) *Component {
	for i := range c.Components {
		if c.Components[i].Name == name {
			return &c.Components[i]
		}
	}
	return nil
}

// Owns は部品がパスを持つかを返す。
func (comp *Component) Owns(p string) bool {
	return glob.MatchAny(comp.Paths, p) && !glob.MatchAny(comp.Exclude, p)
}

// Find は、dir から上へ .mamori.yaml を探し、見つけたディレクトリを返す。
func Find(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, FileName)); err == nil {
			return d, nil
		}
		if filepath.Dir(d) == d {
			return "", &Error{Msgs: []string{fmt.Sprintf("%s が %s から上に見つからない", FileName, abs)}}
		}
	}
}

// Load はファイルから読む。
func Load(file string) (*Config, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, &Error{Msgs: []string{err.Error()}}
	}
	return Parse(b)
}

// Parse は中身を読み、確かめる。知らない項目は誤りにする。
func Parse(b []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &Error{Msgs: []string{"設定が空"}}
		}
		return nil, &Error{Msgs: []string{err.Error()}}
	}
	// 2 つ目の文書（---）は読まないので、黙って捨てずに誤りにする
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, &Error{Msgs: []string{"設定は 1 つの文書だけにする（--- で区切った 2 つ目がある）"}}
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) validate() error {
	var msgs []string
	add := func(format string, a ...any) { msgs = append(msgs, fmt.Sprintf(format, a...)) }
	globs := func(where string, ps []string) {
		for _, p := range ps {
			if err := glob.Validate(p); err != nil {
				add("%s: %v", where, err)
			}
		}
	}
	relPath := func(where, p string) {
		if p == "" || path.IsAbs(p) || strings.Contains(p, `\`) || strings.HasPrefix(path.Clean(p), "..") {
			add("%s: %q はリポジトリの根からの相対パス（/ 区切り）で書く", where, p)
		}
	}

	if c.Version != SupportedVersion {
		add("version は %d（今は %d）", SupportedVersion, c.Version)
	}
	seen := map[string]bool{}
	for i, comp := range c.Components {
		where := fmt.Sprintf("components[%d]", i)
		if comp.Name == "" {
			add("%s: name が無い", where)
		} else if seen[comp.Name] {
			add("%s: 部品の名前 %q が重なっている", where, comp.Name)
		}
		seen[comp.Name] = true
		if len(comp.Paths) == 0 {
			add("%s(%s): paths が無い", where, comp.Name)
		}
		globs(where+".paths", comp.Paths)
		globs(where+".exclude", comp.Exclude)
	}
	globs("owners.generated", c.Owners.Generated)
	globs("owners.exclude", c.Owners.Exclude)

	rules := func(where string, rs []DepsRule, goRules bool) {
		for i, r := range rs {
			w := fmt.Sprintf("%s.rules[%d]", where, i)
			if len(r.From) == 0 || len(r.Deny) == 0 {
				add("%s: from と deny を書く", w)
			}
			if strings.TrimSpace(r.Reason) == "" {
				add("%s: reason（理由）を書く", w)
			}
			if r.Transitive && !goRules {
				add("%s: transitive は Go の決まりだけ", w)
			}
			globs(w+".from", r.From)
			globs(w+".deny", r.Deny)
		}
	}
	if c.Deps.Go != nil {
		if c.Deps.Go.Dir != "" {
			relPath("deps.go.dir", c.Deps.Go.Dir)
		}
		globs("deps.go.exclude", c.Deps.Go.Exclude)
		rules("deps.go", c.Deps.Go.Rules, true)
	}
	if c.Deps.TS != nil {
		globs("deps.ts.exclude", c.Deps.TS.Exclude)
		rules("deps.ts", c.Deps.TS.Rules, false)
	}
	if c.Pins.File != "" {
		relPath("pins.file", c.Pins.File)
		if p := path.Clean(c.Pins.File); p == ".git" || strings.HasPrefix(p, ".git/") {
			add("pins.file: .git の下には置かない")
		}
	}

	gseen := map[string]bool{}
	for i, g := range c.Guards {
		where := fmt.Sprintf("guards[%d]", i)
		if g.Name == "" {
			add("%s: name が無い", where)
		}
		key := g.Package + "\x00" + g.Name
		if gseen[key] {
			add("%s: 守りの試験 %q が重なっている", where, g.Name)
		}
		gseen[key] = true
		if strings.TrimSpace(g.Reason) == "" {
			add("%s(%s): reason（理由）を書く", where, g.Name)
		}
		if g.Package == "" {
			add("%s(%s): package（試験のパッケージの import パス）を書く", where, g.Name)
		} else {
			globs(where+".package", []string{g.Package})
		}
		if g.Component != "" && !seen[g.Component] {
			add("%s(%s): 部品 %q が components に無い", where, g.Name, g.Component)
		}
	}
	if len(msgs) > 0 {
		return &Error{Msgs: msgs}
	}
	return nil
}
