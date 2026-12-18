// Package contract は、1 つのファイルに届く決まり（部品・依存の決まり・守りの試験・設計の節・固定）を集める。
// 作業役への指示書に、触るファイルの決まりだけを抜いて渡す用。
package contract

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/check"
	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/glob"
)

// Rule はファイルに届く依存の決まり。
type Rule struct {
	Lang string   `json:"lang"`
	From []string `json:"from"`
	Deny []string `json:"deny"`
	// Direction は outgoing（このファイルが使ってはいけない）か incoming（このファイルを使ってはいけない所がある）。
	Direction  string `json:"direction"`
	Reason     string `json:"reason"`
	Transitive bool   `json:"transitive,omitempty"`
}

// 決まりの向き。
const (
	Outgoing = "outgoing"
	Incoming = "incoming"
)

// Contract はファイルの決まり。
type Contract struct {
	Path        string         `json:"path"`
	Components  []string       `json:"components"`
	Description string         `json:"description,omitempty"`
	Design      []string       `json:"design"`
	GoPackage   string         `json:"go_package,omitempty"`
	Rules       []Rule         `json:"rules"`
	Guards      []config.Guard `json:"guards"`
	Pinned      bool           `json:"pinned"`
	Exempt      bool           `json:"exempt"`
}

// For は file（リポジトリの根からの相対）の決まりを集める。
func For(root string, cfg *config.Config, file string) (*Contract, error) {
	c := &Contract{Path: file, Components: check.OwnersOf(cfg, file), Design: []string{}, Rules: []Rule{}, Guards: []config.Guard{}}
	c.Exempt = len(c.Components) == 0 && check.IsOwnerExempt(cfg, file)
	var descs []string
	for _, name := range c.Components {
		comp := cfg.Component(name)
		if comp.Description != "" {
			descs = append(descs, comp.Description)
		}
		c.Design = append(c.Design, comp.Design...)
	}
	c.Description = strings.Join(descs, " / ")

	if cfg.Deps.Go != nil && strings.HasSuffix(file, ".go") {
		pkg, err := check.GoImportPathOf(root, cfg, file)
		if err != nil {
			return nil, err
		}
		c.GoPackage = pkg
		if pkg != "" {
			for _, r := range cfg.Deps.Go.Rules {
				if glob.MatchAny(r.From, pkg) {
					c.Rules = append(c.Rules, Rule{Lang: "go", From: r.From, Deny: r.Deny, Direction: Outgoing, Reason: r.Reason, Transitive: r.Transitive})
				}
				if glob.MatchAny(r.Deny, pkg) {
					c.Rules = append(c.Rules, Rule{Lang: "go", From: r.From, Deny: r.Deny, Direction: Incoming, Reason: r.Reason, Transitive: r.Transitive})
				}
			}
		}
	}
	if cfg.Deps.TS != nil && check.IsTSFile(file) {
		noExt := strings.TrimSuffix(file, path.Ext(file))
		for _, r := range cfg.Deps.TS.Rules {
			if glob.MatchAny(r.From, file) {
				c.Rules = append(c.Rules, Rule{Lang: "ts", From: r.From, Deny: r.Deny, Direction: Outgoing, Reason: r.Reason})
			}
			if glob.MatchAny(r.Deny, noExt) || glob.MatchAny(r.Deny, file) {
				c.Rules = append(c.Rules, Rule{Lang: "ts", From: r.From, Deny: r.Deny, Direction: Incoming, Reason: r.Reason})
			}
		}
	}

	for _, g := range cfg.Guards {
		byComp := g.Component != "" && slices.Contains(c.Components, g.Component)
		byPkg := g.Package != "" && c.GoPackage != "" && glob.Match(g.Package, c.GoPackage)
		if byComp || byPkg {
			c.Guards = append(c.Guards, g)
		}
	}

	pins, err := check.LoadPins(root, cfg)
	if err != nil {
		return nil, err
	}
	for _, p := range pins {
		if p.Path == file {
			c.Pinned = true
		}
	}
	return c, nil
}

// Text は人向けの日本語にする（作業役の指示書に貼る形）。
func (c *Contract) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s の決まり\n\n", c.Path)
	switch {
	case len(c.Components) > 0:
		fmt.Fprintf(&b, "- 部品: %s", strings.Join(c.Components, "・"))
		if c.Description != "" {
			fmt.Fprintf(&b, "（%s）", c.Description)
		}
		b.WriteString("\n")
	case c.Exempt:
		b.WriteString("- 部品: なし（持ち主の検査の対象外）\n")
	default:
		b.WriteString("- 部品: なし（どの部品にも属さない。mamori check で落ちる）\n")
	}
	if c.GoPackage != "" {
		fmt.Fprintf(&b, "- Go のパッケージ: %s\n", c.GoPackage)
	}
	if c.Pinned {
		b.WriteString("- **固定したファイル。書き換え・消しは mamori check で落ちる**\n")
	}
	b.WriteString("\n### 依存の決まり\n\n")
	if len(c.Rules) == 0 {
		b.WriteString("なし\n")
	}
	for _, r := range c.Rules {
		trans := ""
		if r.Transitive {
			trans = "（間接も）"
		}
		if r.Direction == Outgoing {
			fmt.Fprintf(&b, "- 使ってはいけない%s: %s — %s\n", trans, strings.Join(r.Deny, "・"), r.Reason)
		} else {
			fmt.Fprintf(&b, "- これを使ってはいけない所%s: %s — %s\n", trans, strings.Join(r.From, "・"), r.Reason)
		}
	}
	b.WriteString("\n### 守りの試験（消す・skip する・名前を変えると mamori check で落ちる）\n\n")
	if len(c.Guards) == 0 {
		b.WriteString("なし\n")
	}
	for _, g := range c.Guards {
		fmt.Fprintf(&b, "- %s — %s\n", g.Name, g.Reason)
	}
	b.WriteString("\n### 関係する設計の節\n\n")
	if len(c.Design) == 0 {
		b.WriteString("なし\n")
	}
	for _, d := range c.Design {
		fmt.Fprintf(&b, "- %s\n", d)
	}
	return b.String()
}
