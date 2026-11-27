package state

import (
	"path/filepath"
	"strings"
	"testing"
)

// SeekKeys visits only the keys it seeks to, one per group, without decoding
// any value, and refuses a seek that does not move forward.
func TestSeekKeysVisitsOneKeyPerSeek(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Update(func(tx *Tx) error {
		for _, key := range []string{"a/1", "a/2", "b/1", "c/1", "c/2"} {
			if err := tx.Put("groups", key, key); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var visited []string
	if err := s.View(func(tx *Tx) error {
		return tx.SeekKeys("groups", "", func(key string) (string, error) {
			visited = append(visited, key)
			group, _, _ := strings.Cut(key, "/")
			return group + "/~", nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(visited, " ") != "a/1 b/1 c/1" {
		t.Fatal(visited)
	}
	visited = nil
	if err := s.View(func(tx *Tx) error {
		return tx.SeekKeys("groups", "b/~", func(key string) (string, error) {
			visited = append(visited, key)
			return "", nil
		})
	}); err != nil || strings.Join(visited, " ") != "c/1" {
		t.Fatal(visited, err)
	}
	if err := s.View(func(tx *Tx) error {
		return tx.SeekKeys("groups", "", func(key string) (string, error) { return key, nil })
	}); err == nil {
		t.Fatal("a seek that does not move forward was accepted")
	}
	if err := s.View(func(tx *Tx) error {
		return tx.SeekKeys("missing", "", func(string) (string, error) { t.Fatal("visited a missing bucket"); return "", nil })
	}); err != nil {
		t.Fatal(err)
	}
}
