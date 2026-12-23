//go:build !windows

/*
Copyright 2024 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package cmd

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kwok-ci/kectl/pkg/client"
)

// interruptedClient interrupts the process while watching.
type interruptedClient struct {
	client.Client
}

func (c *interruptedClient) Get(_ context.Context, _ string, _ ...client.OpOption) (int64, error) {
	return 1, nil
}

func (c *interruptedClient) Watch(ctx context.Context, _ string, _ ...client.OpOption) error {
	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		return err
	}
	if err := p.Signal(os.Interrupt); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(10 * time.Second):
		return errors.New("the context was not canceled by the signal")
	}
}

func TestRecordInterrupted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recording.yaml.gz")
	err := recordCommand(t.Context(), &interruptedClient{}, &recordFlagpole{Prefix: "/registry", Path: path})
	if err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Errorf("the recording is truncated: %v", err)
	}
}

func TestRecordKeepsPreviousRecording(t *testing.T) {
	previous := strings.Repeat("the previous recording\n", 100)
	const (
		object = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","namespace":"x"}}`
	)
	for _, name := range []string{"recording.yaml", "recording.yaml.gz"} {
		for _, tt := range []struct {
			name   string
			client client.Client
			keep   bool
		}{
			{name: "etcd fails", client: &failingClient{}, keep: true},
			{name: "nothing to record", client: newFakeClient(fakeStore{})},
			{name: "one object", client: newFakeClient(fakeStore{"/registry/configmaps/x/a": object})},
		} {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), name)
				if err := os.WriteFile(path, []byte(previous), 0o600); err != nil {
					t.Fatal(err)
				}
				err := recordCommand(t.Context(), tt.client, &recordFlagpole{Prefix: "/registry", Path: path, Snapshot: true})
				if (err != nil) != tt.keep {
					t.Fatalf("err = %v, want error %v", err, tt.keep)
				}
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if tt.keep && string(got) != previous {
					t.Errorf("the previous recording was changed to %q", got)
				}
				if !tt.keep && bytes.Contains(got, []byte("previous")) {
					t.Errorf("the previous recording is still part of %q", got)
				}
			})
		}
	}
}

// failingClient is not able to reach etcd.
type failingClient struct {
	client.Client
}

func (c *failingClient) Get(context.Context, string, ...client.OpOption) (int64, error) {
	return 0, errors.New("unreachable")
}
