package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestURLListCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "urls.tsv")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"", "a\tb", "https://example.org/a?signature=x\tb", "https://example.org/a\tb\nhttps://example.org/c\tb"} {
		write(bad)
		if _, err := readURLList(path); err == nil {
			t.Fatal("accepted invalid list")
		}
	}
	write("\uFEFFhttps://example.org/a\tphotos/a b.jpg\r\n")
	client := creationTestClient(t, creationNodesExchange(), creationExchange{method: "POST", path: "/add-buckets", response: `{"success":true,"addedCount":1,"creationIds":["c1"]}`, inspect: func(rows []map[string]interface{}) {
		row := rows[0]
		if row["direction"] != "URL_TO_OSS" || row["sourceBucket"] != nil || row["destBucket"] != "dst" || row["conflictPolicy"] != "OVERWRITE_SIZE" {
			t.Fatal(row)
		}
		urls := row["sourceEndpoint"].(map[string]interface{})["urls"].([]interface{})
		if len(urls) != 1 || urls[0].(map[string]interface{})["key"] != "photos/a b.jpg" {
			t.Fatal(urls)
		}
	}})
	if _, err := runTaskCreate(client, []string{"url-to-oss", path, "target/dst", "--conflict", "size"}); err != nil {
		t.Fatal(err)
	}
}

func TestURLTaskUsesObjectActions(t *testing.T) {
	for direction, local := range map[string]bool{"URL_TO_OSS": false, "OSS_TO_OSS": false, "OSS_TO_LOCAL": true, "LOCAL_TO_OSS": true} {
		if localTask(map[string]any{"direction": direction}) != local {
			t.Errorf("wrong local task classification for %s", direction)
		}
	}
}
