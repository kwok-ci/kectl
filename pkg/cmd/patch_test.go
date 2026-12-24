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
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/scheme"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	foosKey = "/registry/apiextensions.k8s.io/customresourcedefinitions/foos.example.com"
	foos    = `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"foos.example.com"},"spec":{"group":"example.com","scope":"Namespaced","names":{"plural":"foos","kind":"Foo"},"versions":[{"name":"v1","served":true,"storage":true,"schema":{"openAPIV3Schema":{"type":"object","properties":{"size":{"type":"integer"}}}}}]}}`
	fooKey  = "/registry/example.com/foos/default/a"
	foo     = `{"apiVersion":"example.com/v1","kind":"Foo","metadata":{"name":"a","namespace":"default"},"size":1}`
)

func TestPatchCustomResource(t *testing.T) {
	for _, tt := range []struct {
		name    string
		flags   patchFlagpole
		object  string
		want    any
		wantErr string
	}{
		{name: "merge", flags: patchFlagpole{Type: "merge", Patch: `{"size":2}`}, want: int64(2)},
		{name: "yaml", flags: patchFlagpole{Type: "merge", Patch: `size: 2`}, want: int64(2)},
		{name: "json", flags: patchFlagpole{Type: "json", Patch: `[{"op":"replace","path":"/size","value":2}]`}, want: int64(2)},
		{name: "case of the type", flags: patchFlagpole{Type: "Merge", Patch: `{"size":2}`}, want: int64(2)},
		{name: "strategic", flags: patchFlagpole{Type: "strategic", Patch: `{"size":2}`}, want: int64(1), wantErr: "not supported"},
		{name: "unknown type", flags: patchFlagpole{Type: "x", Patch: `{"size":2}`}, want: int64(1), wantErr: "--type must be one of"},
		{name: "dry run", flags: patchFlagpole{Type: "merge", DryRun: "client", Patch: `{"size":2}`}, want: int64(1)},
		{name: "server dry run", flags: patchFlagpole{Type: "merge", DryRun: "server", Patch: `{"size":2}`}, want: int64(1), wantErr: "not supported"},
		{name: "patch and file", flags: patchFlagpole{Type: "merge", Patch: `{"size":2}`, PatchFile: "x"}, want: int64(1), wantErr: "together"},
		{name: "invalid", flags: patchFlagpole{Type: "merge", Patch: `{"size":"x"}`}, want: int64(1), wantErr: "--validate=false"},
		{name: "invalid dry run", flags: patchFlagpole{Type: "merge", DryRun: "client", Patch: `{"size":"x"}`}, want: int64(1), wantErr: "--validate=false"},
		{name: "rename", flags: patchFlagpole{Type: "merge", Patch: `{"metadata":{"name":"b"}}`}, want: int64(1), wantErr: "can not be changed"},
		{name: "no patch", flags: patchFlagpole{Type: "merge"}, want: int64(1), wantErr: "must specify --patch"},
		{name: "missing", object: "b", flags: patchFlagpole{Type: "merge", Patch: `{"size":2}`}, want: int64(1), wantErr: "not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := fakeStore{foosKey: foos, fooKey: foo}
			tt.flags.Output, tt.flags.Prefix, tt.flags.Validate = "none", "/registry", true
			if tt.object == "" {
				tt.object = "a"
			}
			err := patchCommand(t.Context(), newFakeClient(store), &tt.flags, []string{"foo", tt.object})
			checkError(t, err, tt.wantErr)
			checkSize(t, store, tt.want)
		})
	}

	t.Run("invalid without validation", func(t *testing.T) {
		store := fakeStore{foosKey: foos, fooKey: foo}
		flags := &patchFlagpole{Output: "none", Prefix: "/registry", Type: "merge", Patch: `{"size":"x"}`}
		checkError(t, patchCommand(t.Context(), newFakeClient(store), flags, []string{"foo", "a"}), "")
		checkSize(t, store, "x")
	})
}

func TestPatchTargets(t *testing.T) {
	const (
		keyA = "/registry/example.com/foos/default/a"
		keyB = "/registry/example.com/foos/default/b"
		keyC = "/registry/example.com/foos/other/a"
		barA = "/registry/example.com/bars/a"
	)
	path := filepath.Join(t.TempDir(), "foo.yaml")
	if err := os.WriteFile(path, []byte("apiVersion: example.com/v1\nkind: Foo\nmetadata:\n  name: a\n---\napiVersion: example.com/v1\nkind: Bar\nmetadata:\n  name: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name      string
		args      []string
		filenames []string
		namespace string
		want      []string
		wantErr   string
	}{
		{name: "type and name", args: []string{"foo", "a"}, want: []string{keyA}},
		{name: "type and names", args: []string{"foo", "a", "b"}, want: []string{keyA, keyB}},
		{name: "types and name", args: []string{"foo,bar", "a"}, want: []string{keyA, barA}},
		{name: "type/name", args: []string{"foos.example.com/a"}, want: []string{keyA}},
		{name: "several type/name", args: []string{"foo/b", "bar/a"}, want: []string{keyB, barA}},
		{name: "namespace", args: []string{"foo/a"}, namespace: "other", want: []string{keyC}},
		{name: "file", filenames: []string{path}, want: []string{keyA, barA}},
		{name: "file with namespace", filenames: []string{path}, namespace: "other", want: []string{keyC, barA}},
		{name: "others are patched if one fails", args: []string{"foo", "missing", "a"}, want: []string{keyA}, wantErr: `foos.example.com "missing": resource not found`},
		{name: "nothing", wantErr: "you must provide"},
		{name: "no name", args: []string{"foo"}, wantErr: "no name was specified"},
		{name: "mixed forms", args: []string{"foo/a", "b"}, wantErr: "there is no need"},
		{name: "too many slashes", args: []string{"foo/a/b"}, wantErr: "single resource and name"},
		{name: "file and arguments", args: []string{"foo", "a"}, filenames: []string{path}, wantErr: "as well"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			object := func(kind, name, namespace string) string {
				obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "example.com/v1", "kind": kind}}
				obj.SetName(name)
				obj.SetNamespace(namespace)
				data, err := obj.MarshalJSON()
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			store := fakeStore{
				foosKey: foos,
				strings.Replace(foosKey, "foos", "bars", 1): strings.NewReplacer("foos", "bars", "Foo", "Bar", "Namespaced", "Cluster").Replace(foos),
				keyA: object("Foo", "a", "default"),
				keyB: object("Foo", "b", "default"),
				keyC: object("Foo", "a", "other"),
				barA: object("Bar", "a", ""),
			}
			flags := &patchFlagpole{Output: "none", Prefix: "/registry", Type: "merge", Patch: `{"size":2}`, Filenames: tt.filenames, Namespace: tt.namespace}
			checkError(t, patchCommand(t.Context(), newFakeClient(store), flags, tt.args), tt.wantErr)

			var got []string
			for _, key := range []string{keyA, keyB, keyC, barA} {
				if strings.Contains(store[key], `"size":2`) {
					got = append(got, key)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("patched = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPatchBuiltinResource(t *testing.T) {
	const key = "/registry/pods/default/a"
	_, value, err := encoding.Convert(scheme.Codecs, encoding.JSONMediaType, encoding.StorageBinaryMediaType,
		[]byte(`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a","namespace":"default"},"spec":{"containers":[{"name":"a","image":"x"},{"name":"b","image":"x"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	store := fakeStore{key: string(value)}
	flags := &patchFlagpole{Output: "none", Prefix: "/registry", Validate: true, Type: "strategic", Patch: `{"spec":{"containers":[{"name":"b","image":"y"}]}}`}
	if err := patchCommand(t.Context(), newFakeClient(store), flags, []string{"po", "a"}); err != nil {
		t.Fatal(err)
	}

	_, data, err := encoding.Convert(scheme.Codecs, encoding.StorageBinaryMediaType, encoding.JSONMediaType, []byte(store[key]))
	if err != nil {
		t.Fatal(err)
	}
	pod := corev1.Pod{}
	if err := json.Unmarshal(data, &pod); err != nil {
		t.Fatal(err)
	}
	if c := pod.Spec.Containers; len(c) != 2 || c[0].Image != "x" || c[1].Image != "y" {
		t.Errorf("containers = %v", c)
	}
}

// racingClient changes the object after it has been read.
type racingClient struct {
	client.Client
	races int
}

func (c *racingClient) Get(ctx context.Context, prefix string, opts ...client.OpOption) (int64, error) {
	rev, err := c.Client.Get(ctx, prefix, opts...)
	if err == nil && c.races > 0 {
		c.races--
		err = c.Put(ctx, prefix, []byte(strings.Replace(foo, `"size":1`, `"size":1,"other":true`, 1)),
			client.WithGR(schema.GroupResource{Group: "example.com", Resource: "foos"}),
			client.WithName("a", "default"),
		)
	}
	return rev, err
}

func TestPatchConflict(t *testing.T) {
	for _, tt := range []struct {
		name  string
		races int
		err   error
	}{
		{name: "retried", races: 3},
		{name: "given up", races: 100, err: client.ErrConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := fakeStore{fooKey: foo}
			c := &racingClient{Client: newFakeClient(store), races: tt.races}
			flags := &patchFlagpole{Output: "none", Prefix: "/registry", Namespace: "default", Type: "merge", Patch: `{"size":2}`}
			err := patchCommand(t.Context(), c, flags, []string{"foos.example.com", "a"})
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if !strings.Contains(store[fooKey], `"other":true`) {
				t.Errorf("the concurrent change is lost: %s", store[fooKey])
			}
			if tt.err == nil {
				checkSize(t, store, int64(2))
			}
		})
	}
}

func TestPutValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "object.json")
	if err := os.WriteFile(path, []byte(strings.Replace(foo, `"size":1`, `"size":"x"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	store := fakeStore{foosKey: foos, fooKey: foo}
	flags := &putFlagpole{Output: "none", Prefix: "/registry", Path: path, Validate: true}
	checkError(t, putCommand(t.Context(), newFakeClient(store), flags, nil), "size")
	checkSize(t, store, int64(1))

	flags.Validate = false
	checkError(t, putCommand(t.Context(), newFakeClient(store), flags, nil), "")
	checkSize(t, store, "x")
}

func TestPutChangedDefinition(t *testing.T) {
	// The definition is changed after an object has been validated against the old one.
	changed := strings.Replace(foos, `"type":"integer"`, `"type":"string"`, 1)
	path := filepath.Join(t.TempDir(), "objects.yaml")
	input := foo + "\n---\n" + changed + "\n---\n" + strings.Replace(foo, `"size":1`, `"size":"x"`, 1)
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	store := fakeStore{foosKey: foos}
	flags := &putFlagpole{Output: "none", Prefix: "/registry", Path: path, Validate: true}
	checkError(t, putCommand(t.Context(), newFakeClient(store), flags, nil), "")
	checkSize(t, store, "x")
}

func checkError(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" && err != nil {
		t.Fatal(err)
	}
	if want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}

func checkSize(t *testing.T, store fakeStore, want any) {
	t.Helper()
	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON([]byte(store[fooKey])); err != nil {
		t.Fatal(err)
	}
	if got := obj.Object["size"]; got != want {
		t.Errorf("size = %v, want %v", got, want)
	}
}
