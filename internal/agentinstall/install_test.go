package agentinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agent"
	"github.com/MoonWX/oss-transfer/internal/cluster"
	"github.com/MoonWX/oss-transfer/internal/master"
	"github.com/MoonWX/oss-transfer/internal/state"
)

type fixture struct {
	server   *httptest.Server
	registry *cluster.Registry
}

func newMaster(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	db, err := state.Open(filepath.Join(dir, "master.db"))
	requireOK(t, err)
	s, _, err := master.New(db, master.Options{DataDirectory: dir, LocalCLIEnabled: true})
	requireOK(t, err)
	f := fixture{httptest.NewServer(s), cluster.New(db, nil)}
	t.Cleanup(func() { f.server.Close(); s.Close(); db.Close() })
	return f
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f fixture) installer(t *testing.T, dir string) Installer {
	t.Helper()
	invite, err := f.registry.InviteForMaster("", "node", f.server.URL)
	requireOK(t, err)
	return Installer{Directory: dir, Options: agent.Options{MasterURL: f.server.URL, JoinToken: invite.Token}}
}

func saved(t *testing.T, dir string) agent.Identity {
	t.Helper()
	var id agent.Identity
	requireOK(t, state.InspectAgentIdentity(filepath.Join(dir, "agent.db"), &id, false))
	return id
}

func originalAgent(t *testing.T) (fixture, string, agent.Identity) {
	t.Helper()
	old, dir := newMaster(t), t.TempDir()
	requireOK(t, old.installer(t, dir).enroll(t.Context(), dir))
	return old, dir, saved(t, dir)
}

func fileInfo(t *testing.T, path string) os.FileInfo {
	t.Helper()
	// On Windows os.Stat may defer looking up the file ID until
	// SameFile, when a different Agent already owns the original path.
	// Capture it on the handle and close before renaming the file.
	f, err := os.Open(path)
	requireOK(t, err)
	info, err := f.Stat()
	requireOK(t, f.Close())
	requireOK(t, err)
	return info
}

func TestNewMasterIsolatedStateAndRollback(t *testing.T) {
	_, dir, old := originalAgent(t)
	newCluster := newMaster(t)
	i := newCluster.installer(t, dir)
	for _, name := range []string{"spool", "comparisons"} {
		requireOK(t, os.Mkdir(filepath.Join(dir, name), 0700))
	}
	for _, name := range []string{"cli-cluster.json", "cli-local-auth.json", "unrelated", "spool/partial"} {
		requireOK(t, os.WriteFile(filepath.Join(dir, name), []byte("retained"), 0600))
	}
	oldFiles := map[string]os.FileInfo{}
	for _, name := range managed {
		if name == awaitingMaster {
			continue
		}
		oldFiles[name] = fileInfo(t, filepath.Join(dir, name))
	}
	for _, online := range []bool{true, false} {
		plan, err := i.Plan(t.Context(), online)
		requireOK(t, err)
		if plan.Action != "switch" || plan.Origin != old.MasterURL {
			t.Fatal("incorrect plan")
		}
		requireOK(t, newCluster.registry.CheckInvitation(i.Options.JoinToken))
	}
	path, err := i.Switch(t.Context())
	requireOK(t, err)
	for name, file := range oldFiles {
		if !os.SameFile(file, fileInfo(t, filepath.Join(path, name))) {
			t.Fatalf("%s was copied or replaced", name)
		}
	}
	if saved(t, path) != old {
		t.Fatal("original enrollment changed")
	}
	newID := saved(t, dir)
	fileInfo(t, filepath.Join(dir, awaitingMaster))
	if ConfirmConnection(dir, old.InstanceID) == nil {
		t.Fatal("old Agent confirmed the new connection")
	}
	requireOK(t, ConfirmConnection(dir, newID.InstanceID))
	requireOK(t, ConfirmConnection(dir, newID.InstanceID))
	if _, err := os.Lstat(filepath.Join(dir, awaitingMaster)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("connected state not acknowledged")
	}
	if newID.InstanceID == old.InstanceID || newID.Credential == old.Credential || newID.MasterURL != newCluster.server.URL {
		t.Fatal("fresh Agent did not get an isolated identity")
	}
	for _, file := range []string{"cli-cluster.json", "cli-local-auth.json", "comparisons", "spool"} {
		if _, err := os.Stat(filepath.Join(dir, file)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old %s leaked", file)
		}
	}
	fileInfo(t, filepath.Join(dir, "unrelated"))
	requireOK(t, os.WriteFile(filepath.Join(dir, "cli-cluster.json"), []byte("new"), 0600))
	requireOK(t, i.Rollback())
	if saved(t, dir) != old {
		t.Fatal("did not restore original enrollment")
	}
	requireOK(t, i.Rollback())
	path, err = i.Switch(t.Context())
	requireOK(t, err)
	if saved(t, dir) != newID || saved(t, path) != old {
		t.Fatal("retry changed identity")
	}
	members, err := newCluster.registry.Members()
	requireOK(t, err)
	if len(members) != 1 {
		t.Fatal("retry duplicated member")
	}
	if _, err := i.Switch(t.Context()); err == nil {
		t.Fatal("repeated switch overwrote the archive")
	}
}

func TestFreshCommandAfterStartupRollbackReusesNewNode(t *testing.T) {
	_, dir, old := originalAgent(t)
	f := newMaster(t)
	i := f.installer(t, dir)
	_, err := i.Switch(t.Context())
	requireOK(t, err)
	joined := saved(t, dir)
	requireOK(t, i.Rollback())
	if saved(t, dir) != old {
		t.Fatal("rollback failed")
	}
	i = f.installer(t, dir)
	_, err = i.Switch(t.Context())
	requireOK(t, err)
	if saved(t, dir) != joined {
		t.Fatal("fresh command duplicated node")
	}
	requireOK(t, i.Rollback())
	if saved(t, dir) != old {
		t.Fatal("second rollback failed")
	}
}

func TestSameMasterNewAddressAndRemovedNode(t *testing.T) {
	f, dir, id := originalAgent(t)
	alias := httptest.NewServer(f.server.Config.Handler)
	defer alias.Close()
	i := f.installer(t, dir)
	i.Options.MasterURL = alias.URL
	if _, err := i.Plan(t.Context(), false); err == nil {
		t.Fatal("accepted an alias not issued by the Master")
	}
	f.server = alias
	i = f.installer(t, dir)
	plan, err := i.Plan(t.Context(), false)
	requireOK(t, err)
	if plan.Action != "current" {
		t.Fatal("alias treated as new cluster")
	}
	requireOK(t, i.Reconnect(t.Context(), "current"))
	id.MasterURL = alias.URL
	if saved(t, dir) != id {
		t.Fatal("alias changed the enrollment")
	}
	requireOK(t, f.registry.CheckInvitation(i.Options.JoinToken))
	_, err = f.registry.Revoke(id.InstanceID)
	requireOK(t, err)
	if err := i.Reconnect(t.Context(), "current"); err == nil {
		t.Fatal("stale plan was accepted")
	}
	requireOK(t, i.Reconnect(t.Context(), "rejoin"))
	active := saved(t, dir)
	if active.InstanceID != id.InstanceID || active.EnrollmentID == id.EnrollmentID {
		t.Fatal("re-enrollment lost node or reused revoked enrollment")
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestLostJoinResponseReusesStagedIdentity(t *testing.T) {
	_, dir, old := originalAgent(t)
	f := newMaster(t)
	i := f.installer(t, dir)
	var lost atomic.Bool
	i.Options.HTTPTransport = transportFunc(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body.Close()
		if bytes.Contains(body, []byte(old.Credential)) || bytes.Contains(body, []byte(old.EnrollmentID)) || req.Header.Get("Authorization") != "" {
			return nil, errors.New("old credentials sent")
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err == nil && req.URL.Path == "/api/agents/join" && !lost.Swap(true) {
			resp.Body.Close()
			return nil, errors.New("lost response")
		}
		return resp, err
	})
	if _, err := i.Switch(t.Context()); err == nil || !lost.Load() {
		t.Fatalf("expected ambiguous registration, got %v", err)
	}
	if saved(t, dir) != old {
		t.Fatal("failed join touched old Agent")
	}
	staged, pending, err := i.stagedIdentity()
	requireOK(t, err)
	if !pending || staged.PendingToken == "" {
		t.Fatal("staged credential lost")
	}
	_, err = i.Switch(t.Context())
	requireOK(t, err)
	if saved(t, dir).InstanceID != staged.InstanceID {
		t.Fatal("retry created a different member")
	}
}

func TestEnrollmentFailsBeforeMutation(t *testing.T) {
	f, dir, id := originalAgent(t)
	i := f.installer(t, dir)
	i.Options.JoinToken = "invalid"
	_, err := i.Plan(t.Context(), true)
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("bad invitation: %v", err)
	}
	invalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(cluster.EnrollmentPreview{Status: "active", Proof: "invalid"})
	}))
	defer invalid.Close()
	i.Options.MasterURL = invalid.URL
	if err := i.Reconnect(t.Context(), "current"); err == nil {
		t.Fatal("invalid proof accepted")
	}
	i = newMaster(t).installer(t, dir)
	requireOK(t, os.WriteFile(filepath.Join(dir, "master.db"), []byte("do not touch"), 0600))
	if _, err := i.Switch(t.Context()); err == nil {
		t.Fatal("shared Master directory accepted")
	}
	if saved(t, dir) != id {
		t.Fatal("original Agent changed")
	}
}

func TestInterruptedExchangeRestoresOriginalFiles(t *testing.T) {
	_, dir, id := originalAgent(t)
	i := newMaster(t).installer(t, dir)
	from, to := i.paths(false)
	for _, path := range []string{i.archive(), from, to} {
		requireOK(t, ensurePrivateDir(path))
	}
	requireOK(t, i.enroll(context.Background(), from))
	requireOK(t, i.saveReceipt(saved(t, from).InstanceID))
	requireOK(t, os.WriteFile(filepath.Join(dir, "cli-cluster.json"), []byte("old"), 0600))
	requireOK(t, os.Mkdir(filepath.Join(from, "comparisons"), 0700))
	oldMask, err := entries(dir)
	requireOK(t, err)
	newMask, err := entries(from)
	requireOK(t, err)
	original := fileInfo(t, filepath.Join(dir, "agent.db"))
	for _, reverse := range []bool{false, true} {
		for steps := 0; steps <= 6; steps++ {
			src, dst := i.paths(reverse)
			j := journal{Archive: filepath.Base(i.archive()), Incoming: filepath.Base(i.incoming()), Reverse: reverse, Old: oldMask, New: newMask}
			if reverse {
				requireOK(t, i.exchange(false))
				j.Old, j.New = j.New, j.Old
			}
			buf, err := json.Marshal(j)
			requireOK(t, err)
			requireOK(t, os.WriteFile(filepath.Join(dir, marker), buf, 0600))
			remaining := steps
			for _, operation := range []struct {
				mask     uint32
				from, to string
			}{{j.Old, dir, dst}, {j.New, src, dir}} {
				for pos, name := range managed {
					if operation.mask&(1<<pos) != 0 && remaining > 0 {
						requireOK(t, renameEntry(operation.from, operation.to, name))
						remaining--
					}
				}
			}
			if err := CheckSettled(dir); err == nil {
				t.Fatal("interrupted switch allowed startup")
			}
			lock, err := lockRegistration(i.archive())
			requireOK(t, err)
			if RecoverInterrupted(dir) == nil {
				t.Fatal("recovery interfered with a live switch")
			}
			requireOK(t, lock.Close())
			// Restart with no invitation or network access.
			requireOK(t, RecoverInterrupted(dir))
			requireOK(t, RecoverInterrupted(dir))
			if saved(t, dir) != id || !os.SameFile(original, fileInfo(t, filepath.Join(dir, "agent.db"))) {
				t.Fatalf("identity lost at step %d, rollback=%t", steps, reverse)
			}
			requireOK(t, CheckSettled(dir))
			requireOK(t, checkVacant(to))
			fileInfo(t, filepath.Join(dir, "cli-cluster.json"))
			fileInfo(t, filepath.Join(from, "comparisons"))
		}
	}
}

func TestRecoveryRejectsUntrustedPathsAndMasks(t *testing.T) {
	_, dir, old := originalAgent(t)
	i := newMaster(t).installer(t, dir)
	good := journal{Archive: filepath.Base(i.archive()), Incoming: filepath.Base(i.incoming()), Old: 1, New: 1}
	for _, change := range []func(*journal){
		func(j *journal) { j.Incoming = "../other" },
		func(j *journal) { j.Archive = filepath.Dir(dir) },
		func(j *journal) { j.Old = 0 },
		func(j *journal) { j.New |= 1 << 31 },
	} {
		j := good
		change(&j)
		buf, err := json.Marshal(j)
		requireOK(t, err)
		requireOK(t, os.WriteFile(filepath.Join(dir, marker), buf, 0600))
		if RecoverInterrupted(dir) == nil || saved(t, dir) != old {
			t.Fatal("invalid journal accepted or original changed")
		}
	}
}

func TestMasterRebuiltAtSameOriginRequiresSwitch(t *testing.T) {
	_, dir, old := originalAgent(t)
	f := newMaster(t)
	i := f.installer(t, dir)
	// Simulate a rebuilt Master behind the exact original address.
	i.Options.MasterURL = old.MasterURL
	i.Options.HTTPTransport = transportFunc(func(req *http.Request) (*http.Response, error) {
		r := req.Clone(req.Context())
		r.URL.Host = f.server.Listener.Addr().String()
		return http.DefaultTransport.RoundTrip(r)
	})
	plan, err := i.Plan(t.Context(), false)
	requireOK(t, err)
	if plan.Action != "switch" || plan.Origin != old.MasterURL {
		t.Fatal("the old origin alone is not a registration")
	}
	if err := i.Reconnect(t.Context(), "current"); err == nil {
		t.Fatal("reused old registration on a new cluster")
	}
	requireOK(t, f.registry.CheckInvitation(i.Options.JoinToken))
	_, err = i.Switch(t.Context())
	requireOK(t, err)
	if saved(t, dir).InstanceID == old.InstanceID {
		t.Fatal("old identity leaked across clusters")
	}
}

func TestPreflightWithoutLocalGrantAndOpenStore(t *testing.T) {
	_, dir, old := originalAgent(t)
	f := newMaster(t)
	i := f.installer(t, dir)
	db, err := state.Open(filepath.Join(dir, "agent.db"))
	requireOK(t, err)
	defer db.Close()
	plan, err := i.Plan(t.Context(), true)
	requireOK(t, err)
	if plan.Action != "inspect" {
		t.Fatalf("expected offline check, got %s", plan.Action)
	}
	if _, err = i.Switch(t.Context()); err == nil {
		t.Fatal("switched while the original store was locked")
	}
	requireOK(t, f.registry.CheckInvitation(i.Options.JoinToken))
	requireOK(t, db.Close())
	if saved(t, dir) != old {
		t.Fatal("inspecting an open store changed it")
	}
}

func TestFirstJoinRetryNeverTurnsIntoAnotherCluster(t *testing.T) {
	dir := t.TempDir()
	f := newMaster(t)
	i := f.installer(t, dir)
	db, err := state.Open(filepath.Join(dir, "agent.db"))
	requireOK(t, err)
	_, err = agent.New(db, i.Options)
	requireOK(t, err)
	requireOK(t, db.Close())
	var original agent.Identity
	requireOK(t, state.InspectAgentIdentity(filepath.Join(dir, "agent.db"), &original, true))
	plan, err := i.Plan(t.Context(), true)
	requireOK(t, err)
	if plan.Action != "pending" {
		t.Fatal("pending first join lost")
	}
	if _, err := f.installer(t, dir).Plan(t.Context(), false); err == nil {
		t.Fatal("overwrote pending invitation")
	}
	if _, err := newMaster(t).installer(t, dir).Switch(t.Context()); err == nil {
		t.Fatal("replaced pending registration")
	}
	requireOK(t, i.enroll(t.Context(), dir))
	if got := saved(t, dir); got.InstanceID != original.InstanceID || got.Credential != original.Credential {
		t.Fatal("first join retry replaced the identity")
	}
}

func TestRejectForeignStagingAndPreserveUnknownFiles(t *testing.T) {
	_, dir, old := originalAgent(t)
	f := newMaster(t)
	i := f.installer(t, dir)
	if err := os.Symlink(t.TempDir(), i.incoming()); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := i.Switch(t.Context()); err == nil {
		t.Fatal("staged directory link accepted")
	}
	requireOK(t, os.Remove(i.incoming()))
	requireOK(t, os.Mkdir(i.incoming(), 0700))
	foreign := filepath.Join(i.incoming(), "agent.db")
	db, err := state.Open(foreign)
	requireOK(t, err)
	requireOK(t, db.ClaimRole("master"))
	requireOK(t, db.Update(func(tx *state.Tx) error {
		return tx.Put("agent-identity", "self", old)
	}))
	requireOK(t, db.Close())
	if _, err := i.Switch(t.Context()); err == nil {
		t.Fatal("staged Master accepted as an Agent")
	}
	requireOK(t, f.registry.CheckInvitation(i.Options.JoinToken))
	if saved(t, dir) != old {
		t.Fatal("changed the original Agent")
	}
}

func TestRollbackValidatesMigratedDatabaseAtOriginalPath(t *testing.T) {
	_, dir, old := originalAgent(t)
	path := filepath.Join(dir, "agent.db")
	db, err := state.Open(path)
	requireOK(t, err)
	requireOK(t, db.Update(func(tx *state.Tx) error {
		return tx.Put("migration", "state", map[string]any{"pending": false, "migrationId": "qa-import", "expectedDatabase": path})
	}))
	requireOK(t, db.Close())
	i := newMaster(t).installer(t, dir)
	_, err = i.Switch(t.Context())
	requireOK(t, err)
	requireOK(t, i.Rollback())
	if saved(t, dir) != old {
		t.Fatal("migrated Agent did not restore to its original path")
	}
}

func TestPreviewRejectsRedirectAndOldMaster(t *testing.T) {
	_, dir, old := originalAgent(t)
	i := newMaster(t).installer(t, dir)
	var requests atomic.Int32
	for _, code := range []int{http.StatusTemporaryRedirect, http.StatusNotFound, http.StatusMethodNotAllowed} {
		i.Options.HTTPTransport = transportFunc(func(req *http.Request) (*http.Response, error) {
			requests.Add(1)
			header := make(http.Header)
			header.Set("Location", old.MasterURL+"/api/agents/join")
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("secret failure body")), Header: header}, nil
		})
		_, err := i.Plan(t.Context(), true)
		if err == nil || strings.Contains(err.Error(), "secret failure body") || strings.Contains(err.Error(), i.Options.JoinToken) {
			t.Fatalf("unexpected preflight result for status %d", code)
		}
	}
	if requests.Load() != 3 || saved(t, dir) != old {
		t.Fatal("followed redirect or modified the existing Agent")
	}
}

func TestUnrecognizedMasterAtOriginalAddressFailsClosed(t *testing.T) {
	f, dir, old := originalAgent(t)
	i := f.installer(t, dir)
	i.Options.HTTPTransport = transportFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if _, err := i.Plan(t.Context(), false); !errors.Is(err, errUnsupported) {
		t.Fatal("an unverified new invitation reused the previous registration")
	}
	if saved(t, dir) != old {
		t.Fatal("changed original identity")
	}
}

func TestRestoredMasterTakesPrecedenceOverUnacceptedStaging(t *testing.T) {
	f, dir, old := originalAgent(t)
	stale := f.installer(t, dir)
	requireOK(t, ensurePrivateDir(stale.incoming()))
	db, err := state.Open(filepath.Join(stale.incoming(), "agent.db"))
	requireOK(t, err)
	_, err = agent.New(db, stale.Options)
	requireOK(t, err)
	requireOK(t, db.Close())
	i := f.installer(t, dir)
	plan, err := i.Plan(t.Context(), false)
	requireOK(t, err)
	if plan.Action != "current" || saved(t, dir) != old {
		t.Fatal("the original registration was ignored")
	}
	if _, err := i.Switch(t.Context()); err == nil {
		t.Fatal("switch accepted after restoration of original cluster")
	}
}
