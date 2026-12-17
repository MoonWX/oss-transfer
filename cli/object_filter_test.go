package main

import (
	"reflect"
	"testing"
)

func TestMultipleObjectFiltersPreservePatterns(t *testing.T) {
	client := creationTestClient(t, creationNodesExchange(), creationExchange{
		method: "POST", path: "/add-buckets", response: `{"success":true,"addedCount":1,"creationIds":["c1"]}`,
		inspect: func(rows []map[string]interface{}) {
			want := []interface{}{
				map[string]interface{}{"action": "INCLUDE", "type": "GLOB", "pattern": "**/*.jpg"},
				map[string]interface{}{"action": "INCLUDE", "type": "GLOB", "pattern": " foo ?"},
				map[string]interface{}{"action": "EXCLUDE", "type": "REGEX", "pattern": `(^|/)temp\d*/`},
				map[string]interface{}{"action": "EXCLUDE", "type": "PREFIX", "pattern": "tmp/"},
			}
			if !reflect.DeepEqual(want, rows[0]["filters"]) {
				t.Fatal(rows)
			}
		},
	})
	if _, err := runTaskCreate(client, []string{"oss-to-oss", "source/src", "target/dst", "--include", "**/*.jpg", "--exclude-regex", `(^|/)temp\d*/`, "--include= foo ?", "--exclude-prefix", "tmp/"}); err != nil {
		t.Fatal(err)
	}
}
