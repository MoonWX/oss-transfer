package objectevent

import "testing"

func TestFilerPathsAndMoves(t *testing.T) {
	const key = "dir/a +%2F"
	for _, tc := range []struct {
		raw      string
		expected Event
	}{
		{`{"key":"/buckets/src/dir/a +%2F","event_type":"update","message":{"new_entry":{"name":"a +%2F","is_directory":false}}}`, Event{Bucket: "src", Key: key}},
		{`{"key":"/buckets/src/dir/a +%2F","event_type":"delete","message":{"old_entry":{"name":"a +%2F"}}}`, Event{Bucket: "src", Key: key, Removed: true}},
		{`{"key":"/buckets/src/dir/a","event_type":"rename","message":{"old_entry":{"name":"a"},"new_entry":{"name":"b"}}}`, Event{Bucket: "src", Key: "dir/b"}},
		{`{"key":"/buckets/src/dir/a","event_type":"rename","message":{"old_entry":{"name":"a"},"new_entry":{"name":"b"},"new_parent_path":"/buckets/src/other"}}`, Event{Bucket: "src", Key: "other/b"}},
		{`{"key":"/buckets/src/dir/a","event_type":"rename","message":{"old_entry":{"name":"a"},"new_entry":{"name":"b"},"new_parent_path":"/buckets/src2/other"}}`, Event{Bucket: "src", Key: "dir/a", Removed: true}},
		{`{"key":"/buckets/src/dir","event_type":"create","message":{"new_entry":{"name":"dir","is_directory":true}}}`, Event{Bucket: "src", Key: "dir", SkipProbe: true}},
	} {
		got, err := Decode(SeaweedFS, []byte(tc.raw))
		if err != nil || len(got) != 1 || got[0] != tc.expected {
			t.Fatal(got, err)
		}
	}
	for _, bad := range []string{
		`{"key":"/private/src/key","event_type":"create","message":{"new_entry":{"name":"key"}}}`,
		`{"key":"/buckets/src/old","event_type":"create","message":{"new_entry":{"name":"new"}}}`,
		`{"key":"/buckets/src/old","event_type":"rename","message":{"old_entry":{"name":"old"},"new_entry":{"name":"other/path"}}}`,
		`{"key":"/buckets/src/key","event_type":"update","message":{"new_entry":{"name":"key","is_directory":"true"}}}`,
	} {
		if _, err := Decode(SeaweedFS, []byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
