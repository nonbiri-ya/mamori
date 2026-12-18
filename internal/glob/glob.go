// Package glob は、スラッシュ区切りのパスに当てる glob を扱う。
// path.Match の書き方（*・?・[...]）に、`**`（0 個以上の階層）を足したもの。
package glob

import (
	"fmt"
	"path"
	"strings"
)

// Validate は、パターンが書き方として正しいかを確かめる。
func Validate(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("空のパターン")
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "**" {
			continue
		}
		if strings.Contains(seg, "**") {
			return fmt.Errorf("%q: `**` は 1 つの階層として単独で書く", pattern)
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("%q: %v", pattern, err)
		}
	}
	return nil
}

// Match は、name がパターンに当たるかを返す。
// `a/**` は a 自身と a の下のすべてに当たる。パターンが誤っていれば当たらない扱いにする（設定の読み込みで Validate 済みの前提）。
func Match(pattern, name string) bool {
	return matchSegs(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

// MatchAny は、どれか 1 つのパターンに当たるかを返す。
func MatchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if Match(p, name) {
			return true
		}
	}
	return false
}

func matchSegs(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			rest := pat[1:]
			for i := 0; i <= len(name); i++ {
				if matchSegs(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		ok, err := path.Match(pat[0], name[0])
		if err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}
