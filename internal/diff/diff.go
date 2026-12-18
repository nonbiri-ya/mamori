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

// 表の名前。
const (
	TablePins            = "pins"
	TableGuards          = "guards"
	TableDepsGo          = "deps.go"
	TableDepsTS          = "deps.ts"
	TableComponents      = "components"
	TableOwnersGenerated = "owners.generated"
	TableOwnersExclude   = "owners.exclude"
	// TableSettings は検査の範囲を変える設定（deps.go の有無・dir・tests・exclude、deps.ts の有無・exclude、pins.file）。
	TableSettings = "settings"
)

// tables は表を出す順と日本語の名前。
var tables = []struct{ name, title string }{
	{TablePins, "固定したファイル"},
	{TableGuards, "守りの試験"},
	{TableDepsGo, "依存の決まり（Go）"},
	{TableDepsTS, "依存の決まり（TS）"},
	{TableSettings, "検査の範囲の設定"},
	{TableComponents, "持ち主の表（部品）"},
	{TableOwnersGenerated, "持ち主の対象外（生成物）"},
	{TableOwnersExclude, "持ち主の対象外（除外）"},
}

// Change は表の 1 つの変化。
type Change struct {
	// Table は Table… の定数。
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
	// Missing は、その側に設定が無い（mamori を入れる変更の基点）。
	Missing bool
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
	cmp(TablePins, pinsMap(base.Pins), pinsMap(head.Pins))
	cmp(TableGuards, guardsMap(base.Config), guardsMap(head.Config))
	cmp(TableDepsGo, depsMap(base.Config, true), depsMap(head.Config, true))
	cmp(TableDepsTS, depsMap(base.Config, false), depsMap(head.Config, false))
	cmp(TableSettings, settingsMap(base.Config), settingsMap(head.Config))
	cmp(TableComponents, componentsMap(base.Config), componentsMap(head.Config))
	cmp(TableOwnersGenerated, setMap(base.Config.Owners.Generated), setMap(head.Config.Owners.Generated))
	cmp(TableOwnersExclude, setMap(base.Config.Owners.Exclude), setMap(head.Config.Owners.Exclude))
	order := map[string]int{Removed: 0, Changed: 1, Added: 2}
	tableOrder := map[string]int{}
	for i, t := range tables {
		tableOrder[t.name] = i
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Table != b.Table {
			return tableOrder[a.Table] < tableOrder[b.Table]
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

// settingsAbsent は、deps.go・deps.ts の節が無いときの、その下の設定の値。
const settingsAbsent = "（節が無い）"

// settingsMap は検査の範囲を変える設定を、いつも同じキーで並べる（有無の変化も「変えた」で出す）。
func settingsMap(c *config.Config) map[string]string {
	m := map[string]string{
		"deps.go":         "なし",
		"deps.go.dir":     settingsAbsent,
		"deps.go.tests":   settingsAbsent,
		"deps.go.exclude": settingsAbsent,
		"deps.ts":         "なし",
		"deps.ts.exclude": settingsAbsent,
		"pins.file":       c.PinsPath(),
	}
	list := func(ss []string) string {
		if len(ss) == 0 {
			return "なし"
		}
		return strings.Join(ss, ",")
	}
	if c.Deps.Go != nil {
		m["deps.go"] = "あり"
		m["deps.go.dir"] = c.GoDir()
		m["deps.go.tests"] = fmt.Sprint(c.Deps.Go.Tests)
		m["deps.go.exclude"] = list(c.Deps.Go.Exclude)
	}
	if c.Deps.TS != nil {
		m["deps.ts"] = "あり"
		m["deps.ts.exclude"] = list(c.Deps.TS.Exclude)
	}
	return m
}

// settingLoosens は、設定の変化が検査を緩めうるかを返す。節を足す・試験のファイルを見始めるのは緩めない。
// dir・exclude・pins.file は、どう変えても見る範囲が変わるので緩めうるとする。
func settingLoosens(c Change) bool {
	switch {
	case c.Before == settingsAbsent:
		return false
	case c.Key == "deps.go" || c.Key == "deps.ts":
		return c.After == "なし"
	case c.Key == "deps.go.tests":
		return c.After == "false" || c.After == settingsAbsent
	default:
		return true
	}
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

var kindTitle = map[string]string{Added: "足した", Removed: "消した", Changed: "変えた"}

// Loosening は守りを緩めうる変更（消した・変えた・持ち主の対象外を足した・検査の範囲を狭めた）の数を返す。
func Loosening(changes []Change) int {
	n := 0
	for _, c := range changes {
		switch {
		case c.Table == TableSettings:
			if settingLoosens(c) {
				n++
			}
		case c.Kind != Added || c.Table == TableOwnersGenerated || c.Table == TableOwnersExclude:
			n++
		}
	}
	return n
}

// Markdown は PR の文に貼る形にする。loosening は守りを緩めうる変更の数（基点に設定が無いときは 0 を渡す）。
func Markdown(base string, changes []Change, loosening int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### mamori の表の変更（基点 `%s`）\n\n", base)
	if len(changes) == 0 {
		b.WriteString("変更なし\n")
		return b.String()
	}
	if loosened := loosening; loosened > 0 {
		fmt.Fprintf(&b, "**守りを緩めうる変更が %d 件ある（消した・変えた・対象外を足した・検査の範囲を狭めた）。理由を PR の文に書く**\n\n", loosened)
	}
	b.WriteString("| 表 | 変化 | 対象 | 前 | 後 |\n|---|---|---|---|---|\n")
	for _, c := range changes {
		fmt.Fprintf(&b, "| %s | %s | `%s` | %s | %s |\n", tableTitle(c.Table), kindTitle[c.Kind], cell(c.Key), cell(short(c.Table, c.Before)), cell(short(c.Table, c.After)))
	}
	return b.String()
}

func tableTitle(name string) string {
	for _, t := range tables {
		if t.name == name {
			return t.title
		}
	}
	return name
}

func short(table, v string) string {
	if table == TablePins && len(v) > 12 {
		return v[:12] + "…"
	}
	return v
}

func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ").Replace(s)
}
