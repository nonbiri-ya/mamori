// Package diff は、基点と今の間で、mamori の表（固定したファイル・守りの試験・依存の決まり・持ち主の表）が
// どう変わったかを出す。表を黙って緩めさせないため、PR の文に貼る。
package diff

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/check"
	"github.com/nonbiri-ya/mamori/internal/config"
)

// Change は表の 1 つの変化。
type Change struct {
	// Table は pins・guards・deps.go・deps.ts・components・owners.generated・owners.exclude。
	Table string `json:"table"`
	// Kind は added・removed・changed。
	Kind   string `json:"kind"`
	Key    string `json:"key"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// 変化の種類。
const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

// Side は片側（基点か今）の表。
type Side struct {
	Config *config.Config
	Pins   []check.Pin
}

// Compare は 2 つの表の変化を返す。順は表・種類・キー。
func Compare(base, head Side) []Change {
	var out []Change
	cmp := func(table string, b, h map[string]string) {
		for k, hv := range h {
			bv, ok := b[k]
			switch {
			case !ok:
				out = append(out, Change{Table: table, Kind: Added, Key: k, After: hv})
			case bv != hv:
				out = append(out, Change{Table: table, Kind: Changed, Key: k, Before: bv, After: hv})
			}
		}
		for k, bv := range b {
			if _, ok := h[k]; !ok {
				out = append(out, Change{Table: table, Kind: Removed, Key: k, Before: bv})
			}
		}
	}
	cmp("pins", pinsMap(base.Pins), pinsMap(head.Pins))
	cmp("guards", guardsMap(base.Config), guardsMap(head.Config))
	cmp("deps.go", depsMap(base.Config, true), depsMap(head.Config, true))
	cmp("deps.ts", depsMap(base.Config, false), depsMap(head.Config, false))
	cmp("components", componentsMap(base.Config), componentsMap(head.Config))
	cmp("owners.generated", setMap(base.Config.Owners.Generated), setMap(head.Config.Owners.Generated))
	cmp("owners.exclude", setMap(base.Config.Owners.Exclude), setMap(head.Config.Owners.Exclude))
	order := map[string]int{Removed: 0, Changed: 1, Added: 2}
	tables := map[string]int{"pins": 0, "guards": 1, "deps.go": 2, "deps.ts": 3, "components": 4, "owners.generated": 5, "owners.exclude": 6}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Table != b.Table {
			return tables[a.Table] < tables[b.Table]
		}
		if a.Kind != b.Kind {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Key < b.Key
	})
	return out
}

func pinsMap(pins []check.Pin) map[string]string {
	m := map[string]string{}
	for _, p := range pins {
		m[p.Path] = p.SHA256
	}
	return m
}

func guardsMap(c *config.Config) map[string]string {
	m := map[string]string{}
	for _, g := range c.Guards {
		key := g.Name
		if g.Package != "" {
			key = g.Package + " " + g.Name
		}
		m[key] = fmt.Sprintf("理由: %s / 部品: %s", g.Reason, orNone(g.Component))
	}
	return m
}

func depsMap(c *config.Config, goRules bool) map[string]string {
	var rules []config.DepsRule
	if goRules && c.Deps.Go != nil {
		rules = c.Deps.Go.Rules
	}
	if !goRules && c.Deps.TS != nil {
		rules = c.Deps.TS.Rules
	}
	m := map[string]string{}
	for _, r := range rules {
		key := fmt.Sprintf("%s → 使わない %s", strings.Join(r.From, ","), strings.Join(r.Deny, ","))
		v := "理由: " + r.Reason
		if r.Transitive {
			v += " / 間接も見る"
		}
		m[key] = v
	}
	return m
}

func componentsMap(c *config.Config) map[string]string {
	m := map[string]string{}
	for _, comp := range c.Components {
		v := "paths: " + strings.Join(comp.Paths, ",")
		if len(comp.Exclude) > 0 {
			v += " / exclude: " + strings.Join(comp.Exclude, ",")
		}
		if len(comp.Design) > 0 {
			v += " / design: " + strings.Join(comp.Design, ",")
		}
		m[comp.Name] = v
	}
	return m
}

func setMap(ss []string) map[string]string {
	m := map[string]string{}
	for _, s := range ss {
		m[s] = s
	}
	return m
}

func orNone(s string) string {
	if s == "" {
		return "なし"
	}
	return s
}

// tableTitle は表の日本語の名前。
var tableTitle = map[string]string{
	"pins":             "固定したファイル",
	"guards":           "守りの試験",
	"deps.go":          "依存の決まり（Go）",
	"deps.ts":          "依存の決まり（TS）",
	"components":       "持ち主の表（部品）",
	"owners.generated": "持ち主の対象外（生成物）",
	"owners.exclude":   "持ち主の対象外（除外）",
}

var kindTitle = map[string]string{Added: "足した", Removed: "消した", Changed: "変えた"}

// Markdown は PR の文に貼る形にする。
func Markdown(base string, changes []Change) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### mamori の表の変更（基点 `%s`）\n\n", base)
	if len(changes) == 0 {
		b.WriteString("変更なし\n")
		return b.String()
	}
	loosened := 0
	for _, c := range changes {
		if c.Kind != Added || c.Table == "owners.generated" || c.Table == "owners.exclude" {
			loosened++
		}
	}
	if loosened > 0 {
		fmt.Fprintf(&b, "**守りを緩めうる変更が %d 件ある（消した・変えた・対象外を足した）。理由を PR の文に書く**\n\n", loosened)
	}
	b.WriteString("| 表 | 変化 | 対象 | 前 | 後 |\n|---|---|---|---|---|\n")
	for _, c := range changes {
		fmt.Fprintf(&b, "| %s | %s | `%s` | %s | %s |\n", tableTitle[c.Table], kindTitle[c.Kind], cell(c.Key), cell(short(c.Table, c.Before)), cell(short(c.Table, c.After)))
	}
	return b.String()
}

func short(table, v string) string {
	if table == "pins" && len(v) > 12 {
		return v[:12] + "…"
	}
	return v
}

func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ").Replace(s)
}
