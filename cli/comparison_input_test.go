package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComparisonNewFlags(t *testing.T) {
	url := filepath.Join(t.TempDir(), "urls.tsv")
	if err := os.WriteFile(url, []byte("https://example.com/path\ta.jpg\n"), 0600); err != nil {
		t.Fatal(err)
	}
	row, err := comparisonInput([]string{"--url-list", url, "--node", "oss-node", "--dest-local", "/data", "--checkers", "8", "--one-way", "--include", "*.jpg", "--include", "*.png", "--exclude-regex", "temp/", "--download"})
	if err != nil || row["node"] != "oss-node" || row["mode"] != "content" || row["checkers"] != 8 || row["oneWay"] != true || len(row["filters"].([]interface{})) != 3 {
		t.Fatal(row, err)
	}
	a := row["sourceEndpoint"].(map[string]interface{})
	b := row["destinationEndpoint"].(map[string]interface{})
	if a["type"] != "URL" || len(a["urls"].([]interface{})) != 1 || b["type"] != "LOCAL" || b["localPath"] != "/data" {
		t.Fatal(a, b)
	}
	row, err = comparisonInput([]string{"--source-local", `C:\root`, "--dest-bucket", "a/b", "--node", "n", "--dest-prefix", "files/"})
	if err != nil || row["mode"] != "size-only" || row["destBucket"] != "a/b" || row["destPrefix"] != "files/" {
		t.Fatal(row, err)
	}
	page := comparisonTestPage(map[string]interface{}{"source": map[string]interface{}{"kind": "LOCAL", "root": "/data/"}, "sourcePrefix": "2026/"})
	if comparisonLocation(page, "source", "sourcePrefix") != "/data/2026/" {
		t.Fatal(page)
	}
	row, err = comparisonInput([]string{"--task-id", "12", "--node", "n", "--size-only", "--checkers", "64", "--one-way"})
	if err != nil || row["taskId"] != 12 || len(row) != 5 || row["mode"] != "size-only" || row["oneWay"] != true {
		t.Fatal(row, err)
	}
	row, err = comparisonInput([]string{"--source-bucket", "a/b", "--dest-bucket", "a/c", "--date-after", "2026-10-01", "--date-before", "2026-11-01"})
	if err != nil || row["dateAfter"] != "2026-10-01" || row["dateBefore"] != "2026-11-01" {
		t.Fatal(row, err)
	}
}

func TestComparisonRejectConflicts(t *testing.T) {
	for _, args := range []string{
		"--task-id 4 --date-after 2026-05-01", "--source-bucket a/b --dest-bucket a/c --date-before=",
		"--source-local /a --dest-local /b", "--source-local /a --dest-local rel --node n", "--url-list a --source-bucket a/b --dest-bucket a/c",
		"--source-bucket a/b --dest-bucket a/b --dest-local /d --node n", "--task-id 4 --include a", "--task-id 4 --checkers 0",
		"--task-id 4 --checkers 65", "--task-id 4 --checkers 3 --checkers 5", "--task-id 3 --download --size-only", "--task-id 5 --mode metadata --size-only",
		"--source-local /a --dest-local /b --node n --mode metadata", "--source-bucket a/b --dest-bucket a/c --exclude=",
	} {
		if _, err := comparisonInput(strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}
