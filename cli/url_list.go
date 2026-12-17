package main

import (
	"io"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"
)

func readURLList(path string) ([]interface{}, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return nil, err
	}
	if len(data) > 65536 {
		return nil, cliErrorf("URL 清单不能超过 64 KiB")
	}
	seen := map[string]bool{}
	var items []interface{}
	for i, line := range strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		raw, key, _ := strings.Cut(line, "\t")
		u, err := url.ParseRequestURI(raw)
		if err != nil || !utf8.ValidString(line) || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") || (u.Scheme != "http" && u.Scheme != "https") || key == "" || strings.ContainsAny(key, "\t\x00\r") || seen[key] {
			return nil, cliErrorf("URL 清单第 %d 行格式错误或 Key 重复", i+1)
		}
		seen[key] = true
		items = append(items, map[string]interface{}{"url": raw, "key": key})
	}
	if len(items) < 1 || len(items) > 128 {
		return nil, cliErrorf("URL 清单需要 1 至 128 行，每行填写 URL 和 Key")
	}
	return items, nil
}
