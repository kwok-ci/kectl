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
	"slices"
	"strings"
	"testing"
)

func TestTypeName(t *testing.T) {
	const (
		object = "/registry/deployments/default/web"
		// The namespace has the name of the object.
		other = "/registry/deployments/web/x"
	)
	for _, tt := range []struct {
		name    string
		args    []string
		deleted string
		wantErr string
	}{
		{name: "type/name", args: []string{"deployments/web"}, deleted: object},
		{name: "short type/name", args: []string{"deploy/web"}, deleted: object},
		{name: "type name", args: []string{"deployments", "web"}, deleted: object},
		{name: "additional name", args: []string{"deployments/web", "x"}, wantErr: "in addition"},
		{name: "no name", args: []string{"deployments/"}, wantErr: "single resource and name"},
		{name: "no type", args: []string{"/web"}, wantErr: "single resource and name"},
		{name: "too many parts", args: []string{"deployments/web/x"}, wantErr: "single resource and name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := fakeStore{object: "{}", other: "{}"}
			want := slices.DeleteFunc(store.keys(), func(key string) bool { return key == tt.deleted })

			var got []string
			err := captureKeys(t, &got, func() error {
				return getCommand(t.Context(), newFakeClient(store), &getFlagpole{Output: "key", Prefix: "/registry"}, tt.args)
			})
			checkError(t, err, tt.wantErr)
			if tt.wantErr == "" && !slices.Equal(got, []string{tt.deleted}) {
				t.Errorf("get printed %v, want %v", got, tt.deleted)
			}
			err = delCommand(t.Context(), newFakeClient(store), &delFlagpole{Output: "none", Prefix: "/registry"}, tt.args)
			checkError(t, err, tt.wantErr)
			if got := store.keys(); !slices.Equal(got, want) {
				t.Errorf("keys = %v, want %v", got, want)
			}
		})
	}
}

// captureKeys collects the lines that fn prints.
func captureKeys(t *testing.T, keys *[]string, fn func() error) error {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stdout := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = stdout }()

	fnErr := fn()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	*keys = strings.Fields(string(data))
	return fnErr
}

func TestPutTypeName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "objects.yaml")
	const objects = `
{apiVersion: v1, kind: ConfigMap, metadata: {name: a}}
---
{apiVersion: v1, kind: ConfigMap, metadata: {name: b}}
`
	if err := os.WriteFile(path, []byte(objects), 0o600); err != nil {
		t.Fatal(err)
	}
	store := fakeStore{}
	if err := putCommand(t.Context(), newFakeClient(store), &putFlagpole{Output: "none", Prefix: "/registry", Path: path}, []string{"cm/b"}); err != nil {
		t.Fatal(err)
	}
	if got, want := store.keys(), []string{"/registry/configmaps/default/b"}; !slices.Equal(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
}
