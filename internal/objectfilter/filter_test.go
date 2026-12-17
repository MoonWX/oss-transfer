package objectfilter

import (
	"strings"
	"testing"
)

func TestMatchObjectFilters(t *testing.T) {
	rules := []Rule{{Include, Glob, "**/*.jpg"}, {Exclude, Regex, `(^|/)tmp/`}, {Include, Regex, `(?i)\.png$`}, {Exclude, Prefix, "private/"}, {Include, Glob, `a/?/\*.txt`}, {Include, Prefix, "sub//"}, {Include, Glob, "foo/*.txt"}}
	for _, reverse := range []bool{false, true} {
		if reverse {
			for i, j := 0, len(rules)-1; i < j; i, j = i+1, j-1 {
				rules[i], rules[j] = rules[j], rules[i]
			}
		}
		m, err := Compile(rules)
		if err != nil {
			t.Fatal(err)
		}
		for k, want := range map[string]bool{"p/x.jpg": true, "p/a/b/x.jpg": true, "p/a/tmp/a.jpg": false, "p/tmp/a.PNG": false, "p/x.PNG": true, "p/sub//a": true, "p/sub/a": false, "p/other": false, "p/private/a.jpg": false, "p/other/private/a.jpg": true, "x.jpg": false, "p/a/茶/*.txt": true, "p/a/ab/*.txt": false, "p/foo/abc.txt": true, "p/foo/bar/abc.txt": false, "p/foo/[x].txt": true, "p/foo/\n.txt": true} {
			if got := m.Match(k, "p/"); got != want {
				t.Errorf("match(%q)=%t, want %t", k, got, want)
			}
		}
	}
	m, err := Compile([]Rule{{Exclude, Glob, "**/*.tmp"}})
	if err != nil || m.Match("a.tmp", "") || !m.Match("a", "") {
		t.Fatal(err)
	}
	empty, err := Compile(nil)
	if err != nil || !empty.Match("key", "") {
		t.Fatal(err)
	}
}

func TestRejectInvalidRules(t *testing.T) {
	for _, r := range []Rule{{Include, Glob, ""}, {Include, Glob, "x\x00"}, {Include, Glob, "x\\"}, {Exclude, Regex, "("}, {Include, Regex, `(a)\1`}, {"ALLOW", Glob, "*"}, {Include, "", "*"}, {Include, Glob, strings.Repeat("字", 342)}} {
		if _, err := Compile([]Rule{r}); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	if _, err := Compile(make([]Rule, MaxRules+1)); err == nil {
		t.Fatal("too many rules")
	}
}
