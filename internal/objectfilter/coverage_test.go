package objectfilter

import (
	"encoding/json"
	"testing"
)

func TestCoverageTracksSourceNamesAcrossPartitions(t *testing.T) {
	sum := func(names ...string) (c Coverage) {
		for _, k := range names {
			c.Add(k)
		}
		return
	}
	first := sum("路径/甲", "a+b", "a b", "a%20b")
	split := sum("a%20b", "路径/甲")
	split.Merge(sum("a b", "a+b"))
	if split != first || first.Count != 4 {
		t.Fatal(first, split)
	}
	for _, other := range []Coverage{
		sum("路径/甲", "a+b", "a b", "a+b"),
		sum("路径/甲", "a+b", "a b", "c"),
		sum("路径/甲", "a+b", "a b"),
	} {
		if other == first {
			t.Fatal(other)
		}
	}
	data, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var fromDisk Coverage
	if err := json.Unmarshal(data, &fromDisk); err != nil || fromDisk != first {
		t.Fatal(err, fromDisk)
	}
}
