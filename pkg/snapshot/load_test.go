/*
Copyright 2026 The Kubernetes Authors.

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

package snapshot

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
)

type countingClient struct {
	client.Client
	puts int
}

func (c *countingClient) Put(context.Context, string, []byte, ...client.OpOption) error {
	c.puts++
	return nil
}

func TestLoadReadError(t *testing.T) {
	const (
		object    = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a, namespace: x}\n---\n"
		patch     = "apiVersion: action.kwok.x-k8s.io/v1alpha1\nkind: ResourcePatch\nmethod: create\nresource: {version: v1, resource: configmaps}\ntarget: {name: a, namespace: x}\ntemplate: {apiVersion: v1, kind: ConfigMap, metadata: {name: a, namespace: x}}\n---\n"
		malformed = "a: b: c\n---\n"
	)
	load := func(l *Loader, d *yaml.Decoder) error { return l.Load(t.Context(), d) }
	replay := func(l *Loader, d *yaml.Decoder) error { return l.Replay(t.Context(), d) }

	for _, tt := range []struct {
		name     string
		run      func(*Loader, *yaml.Decoder) error
		data     string
		err      error
		puts     int
		failures int
	}{
		{name: "load skips a malformed document", run: load, data: object + malformed + object, puts: 2, failures: 1},
		{name: "load fails on a read error", run: load, data: object + "kind:", err: io.ErrUnexpectedEOF, puts: 1},
		{name: "replay skips a malformed document", run: replay, data: patch + malformed + patch, puts: 2, failures: 1},
		{name: "replay applies what was read before a read error", run: replay, data: patch + "kind:", err: io.ErrUnexpectedEOF, puts: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := &countingClient{}
			loader, err := NewLoader(LoadConfig{Client: c, Codecs: scheme.Codecs, Scheme: scheme.Scheme, Prefix: "/registry"})
			if err != nil {
				t.Fatal(err)
			}
			var r io.Reader = strings.NewReader(tt.data)
			if tt.err != nil {
				r = io.MultiReader(r, iotest.ErrReader(tt.err))
			}
			if err := tt.run(loader, yaml.NewDecoder(r)); !errors.Is(err, tt.err) {
				t.Errorf("err = %v, want %v", err, tt.err)
			}
			if c.puts != tt.puts {
				t.Errorf("puts = %d, want %d", c.puts, tt.puts)
			}
			if got := loader.Failures(); got != tt.failures {
				t.Errorf("failures = %d, want %d", got, tt.failures)
			}
		})
	}
}
