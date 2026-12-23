//go:build linux

package agentservice

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/mountguard"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestMissingSharedMountBlocksPrepareProbeTransferAndComparison(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "unmounted")
	db, err := state.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t.Setenv(mountguard.Env, dir+"=jdufs")
	if err := mountguard.Configure(db); err != nil {
		t.Fatal(err)
	}
	defer func() {
		t.Setenv(mountguard.Env, "")
		if err := mountguard.Configure(db); err != nil {
			t.Error(err)
		}
	}()
	for _, exists := range []bool{false, true} {
		if exists {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(dir, "files")
		body, err := json.Marshal(PathRequest{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range []string{"local_path", "local_prepare"} {
			resp, err := (&Service{}).Execute(context.Background(), agenttransport.Command{Request: agenttransport.Request{Operation: op, Mutating: op == "local_prepare", Payload: body}})
			if err != nil || resp.Status == 200 || !strings.Contains(string(resp.Payload), mountguard.ErrUnavailable.Error()) {
				t.Fatalf("%s missed the mount check: %d %s %v", op, resp.Status, resp.Payload, err)
			}
		}
		if p := writeProbe(t, path); p.Writable || p.ErrorCode != WriteProbeFailed {
			t.Fatal("unsafe write probe", p)
		}
		if exists {
			if _, err := transferstore.NewLocal(dir); !errors.Is(err, mountguard.ErrUnavailable) {
				t.Fatal("local store", err)
			}
			if _, err := transferstore.OpenSharedProbeRoot(dir); !errors.Is(err, mountguard.ErrUnavailable) {
				t.Fatal("shared probe", err)
			}
			if err := os.Remove(dir); err != nil {
				t.Fatal("underlay modified", err)
			}
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("mount point created", err)
		}
	}
}
