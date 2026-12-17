package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

// Registration runs once on an administrator's machine. The receiver
// process itself never receives administrative access to Master.
func registerReceiver(args []string) error {
	flags := flag.NewFlagSet("receiver register", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	configFile := flags.String("config", "", "Group definition")
	base := flags.String("master", "", "Master origin")
	out := flags.String("out", "", "New private output directory")
	const usage = "usage: OSS_TRANSFER_ADMIN_TOKEN=... oss-transfer-queue receiver register -master URL -config GROUP.json -out NEW_DIRECTORY"
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Println(usage)
			return nil
		}
		return errors.New(usage)
	}
	*base = strings.TrimSuffix(*base, "/")
	if *configFile == "" || *out == "" || !q.ValidOrigin(*base) || flags.NArg() != 0 {
		return errors.New(usage)
	}
	token, e := secret("OSS_TRANSFER_ADMIN_TOKEN")
	if e != nil || strings.ContainsAny(token, " \t") {
		return errors.New("set OSS_TRANSFER_ADMIN_TOKEN for this command only")
	}
	var input struct {
		q.ReceiverGroup
		ConnectionName string `json:"connectionName"`
	}
	raw, err := readLimited(*configFile)
	if err != nil || !strict(raw, &input) || input.ID != "" || input.Queue.ReceiverID != "" ||
		(input.ConnectionName == "") == (input.Queue.ConnectionID == "") ||
		len(input.Replicas) == 0 || len(input.Replicas) > q.MaxReplicas {
		return errors.New("check the group file and specify exactly one queue connection by name or ID")
	}
	for _, name := range input.Replicas {
		if !q.ValidReplicaName(name) {
			return errors.New("invalid replica name")
		}
	}
	// No redirects, no user-supplied paths, and no remote error text in logs.
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	call := func(method, path string, payload []byte, dest any) error {
		req, e := http.NewRequestWithContext(context.Background(), method, *base+"/api/master/"+path, bytes.NewReader(payload))
		if e != nil {
			return errSettings
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(req)
		if e != nil {
			return errors.New("cannot reach Master")
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("Master returned HTTP %d for %s", resp.StatusCode, path)
		}
		raw, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if e != nil || len(raw) >= 1<<20 || !strict(raw, dest) {
			return errors.New("invalid registration response")
		}
		return nil
	}
	if input.ConnectionName != "" {
		var list struct {
			Success   bool        `json:"success"`
			Available bool        `json:"available"`
			Data      []q.Profile `json:"data"`
		}
		if err := call("GET", "queue-connections", nil, &list); err != nil {
			return err
		}
		for _, c := range list.Data {
			if c.Name == input.ConnectionName {
				input.Queue.ConnectionID = c.ID
				break
			}
		}
		if !list.Success || !q.ValidID(input.Queue.ConnectionID) {
			return errors.New("save a matching queue connection on Master first")
		}
	}
	if err := os.Mkdir(*out, 0700); err != nil {
		return errors.New("choose a new private directory for credentials")
	}
	// Reserve the filenames before registration. Existing files are never replaced.
	files := make([]*os.File, 0, len(input.Replicas)+1)
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	names := []string{"group.json"}
	for _, replica := range input.Replicas {
		names = append(names, "replica-"+replica+".env")
	}
	for _, name := range names {
		file, e := os.OpenFile(filepath.Join(*out, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return errors.New("cannot create private credential files")
		}
		files = append(files, file)
	}
	var result struct {
		Success bool              `json:"success"`
		Group   q.ReceiverGroup   `json:"data"`
		Tokens  map[string]string `json:"replicaTokens"`
	}
	data, _ := json.Marshal(input.ReceiverGroup)
	if err := call("POST", "receivers", data, &result); err != nil {
		return fmt.Errorf("%w; check the group on Master before retrying", err)
	}
	expected := input.ReceiverGroup
	expected.ID = result.Group.ID
	expected.PublicURL = strings.TrimSuffix(expected.PublicURL, "/")
	expected.Queue.Mode = q.Receiver
	expected.Queue.ReceiverID = expected.ID
	if !result.Success || !q.ValidID(expected.ID) || len(result.Tokens) != len(expected.Replicas) || !slices.Equal(result.Group.Replicas, expected.Replicas) {
		return errors.New("cannot confirm receiver registration")
	}
	actual, _ := json.Marshal(result.Group)
	check, _ := json.Marshal(expected)
	if !bytes.Equal(actual, check) {
		return errors.New("receiver registration mismatch")
	}
	values := []string{string(actual) + "\n"}
	for _, name := range expected.Replicas {
		value := result.Tokens[name]
		if !tokenPattern.MatchString(value) {
			return errors.New("invalid replica credential")
		}
		values = append(values, "OT_RECEIVER_TOKEN="+value+"\n")
	}
	for i, f := range files {
		if _, e := f.WriteString(values[i]); e != nil || f.Sync() != nil {
			return errors.New("group registered but writing credentials failed; check Master before retrying")
		}
	}
	fmt.Println("Registered receiver group", expected.ID)
	return nil
}
