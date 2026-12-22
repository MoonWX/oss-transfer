package objectfilter

import (
	"encoding/json"
	"testing"
)

// Match source-relative paths after the same JSON round trip used by the console.
func TestRegexUnicodeObjectPaths(t *testing.T) {
	const prefix = "原始数据/批次一/"
	rules := []Rule{
		{Include, Regex, "^中文目录/报告（定稿） #1\\+2\\[原件\\]\\.pdf$"},
		{Include, Regex, "^相册/[\\p{Han}]+📷\\.jpg$"},
		{Exclude, Regex, "草稿"},
		{Include, Regex, "^資料/テスト %23&=\\?\\.csv$"},
		{Include, Regex, "^café/文件\\.txt$"},
	}
	wire, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []Rule
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	matcher, err := Compile(decoded)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"中文目录/报告（定稿） #1+2[原件].pdf": true,
		"中文目录/报告（定稿） #1+2[原件]Xpdf": false,
		"相册/北京📷.jpg":               true,
		"相册/東京📷.jpg":               true,
		"相册/北京草稿📷.jpg":             false,
		"相册/ABC📷.jpg":              false,
		"資料/テスト %23&=?.csv":        true,
		"café/文件.txt":              true,
		"cafe\u0301/文件.txt":        false,
		"其他/相册/北京📷.jpg":            false,
	} {
		if got := matcher.Match(prefix+path, prefix); got != want {
			t.Errorf("%q matched = %v, want %v", path, got, want)
		}
	}
}
