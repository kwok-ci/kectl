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

package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplayFailures(t *testing.T) {
	const (
		good    = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a, namespace: x}\n---\n"
		unknown = "apiVersion: example.com/v1\nkind: Foo\nmetadata: {name: a, namespace: x}\n---\n"
		create  = "apiVersion: action.kwok.x-k8s.io/v1alpha1\nkind: ResourcePatch\nmethod: create\nresource: {version: v1, resource: configmaps}\ntarget: {name: b, namespace: x}\ntemplate: {apiVersion: v1, kind: ConfigMap, metadata: {name: b, namespace: x}}\n---\n"
		missing = "apiVersion: action.kwok.x-k8s.io/v1alpha1\nkind: ResourcePatch\nmethod: patch\nresource: {version: v1, resource: configmaps}\ntarget: {name: c, namespace: x}\ntemplate: {data: {k: v}}\n---\n"
	)
	for _, tt := range []struct {
		name     string
		data     string
		snapshot bool
		wantKeys int
		wantErr  string
	}{
		{name: "complete", data: good + create, wantKeys: 2},
		{name: "object fails", data: unknown + good + create, wantKeys: 2, wantErr: "1 objects or changes failed"},
		{name: "object of a snapshot fails", data: unknown + good + create, snapshot: true, wantKeys: 1, wantErr: "1 objects or changes failed"},
		{name: "failing changes are not part of a snapshot", data: good + missing, snapshot: true, wantKeys: 1},
		{name: "change fails", data: good + missing + create, wantKeys: 2, wantErr: "1 objects or changes failed"},
		{name: "both fail", data: unknown + good + missing, wantKeys: 1, wantErr: "2 objects or changes failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "recording.yaml")
			if err := os.WriteFile(path, []byte(tt.data), 0o600); err != nil {
				t.Fatal(err)
			}
			store := fakeStore{}
			err := replayCommand(t.Context(), newFakeClient(store), &replayFlagpole{Prefix: "/registry", Path: path, Snapshot: tt.snapshot})
			checkError(t, err, tt.wantErr)
			if len(store) != tt.wantKeys {
				t.Errorf("keys = %v, want %d", store.keys(), tt.wantKeys)
			}
		})
	}
}
