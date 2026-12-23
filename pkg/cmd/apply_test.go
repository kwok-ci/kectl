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
	"reflect"
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client/clienttest"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// run runs one of the commands that take files.
func run(t *testing.T, store clienttest.Store, fn applyFunc, namespace string, inputs ...string) error {
	t.Helper()
	flags := &applyFlagpole{Output: "none", Prefix: "/registry", Namespace: namespace, Validate: true}
	for _, input := range inputs {
		path := filepath.Join(t.TempDir(), "input.yaml")
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		flags.Filenames = append(flags.Filenames, path)
	}
	return applyCommand(t.Context(), clienttest.NewClient(store), flags, fn)
}

func load(t *testing.T, store clienttest.Store, key string) *unstructured.Unstructured {
	t.Helper()
	value := []byte(store[key])
	mediaType, err := encoding.DetectMediaType(value)
	if err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	_, data, err := encoding.Convert(scheme.Codecs, mediaType, encoding.JSONMediaType, value)
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON(data); err != nil {
		t.Fatal(err)
	}
	return obj
}

func TestApply(t *testing.T) {
	for _, tt := range []struct {
		name  string
		key   string
		first string
		other string
		next  string
		field string
		want  map[string]any
	}{
		{
			name:  "built-in",
			key:   "/registry/configmaps/default/a",
			first: `{apiVersion: v1, kind: ConfigMap, metadata: {name: a, creationTimestamp: null}, data: {keep: "1", change: "1", remove: "1"}}`,
			other: `{"data":{"other":"1"}}`,
			next:  `{apiVersion: v1, kind: ConfigMap, metadata: {name: a, creationTimestamp: null}, data: {keep: "1", change: "2"}}`,
			field: "data",
			want:  map[string]any{"keep": "1", "change": "2", "other": "1"},
		},
		{
			name:  "custom",
			key:   "/registry/example.com/bars/default/a",
			first: `{apiVersion: example.com/v1, kind: Bar, metadata: {name: a}, spec: {keep: 1, change: 1, remove: 1}}`,
			other: `{"spec":{"other":1}}`,
			next:  `{apiVersion: example.com/v1, kind: Bar, metadata: {name: a}, spec: {keep: 1, change: 2}}`,
			field: "spec",
			want:  map[string]any{"keep": int64(1), "change": int64(2), "other": int64(1)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := clienttest.Store{
				"/registry/apiextensions.k8s.io/customresourcedefinitions/bars.example.com": strings.NewReplacer("foo", "bar", "Foo", "Bar", `"type":"object"`, `"type":"object","x-kubernetes-preserve-unknown-fields":true`).Replace(foos),
			}
			if err := run(t, store, applyObject, "", tt.first); err != nil {
				t.Fatal(err)
			}
			created := load(t, store, tt.key)
			if creation := created.GetCreationTimestamp(); created.GetUID() == "" || creation.IsZero() {
				t.Errorf("no creation metadata: %v", created)
			}

			// Somebody else sets another field.
			flags := &patchFlagpole{Output: "none", Prefix: "/registry", Type: "merge", Patch: tt.other}
			if err := patchCommand(t.Context(), clienttest.NewClient(store), flags, []string{created.GetKind(), "a"}); err != nil {
				t.Fatal(err)
			}

			if err := run(t, store, applyObject, "", tt.next); err != nil {
				t.Fatal(err)
			}
			got := load(t, store, tt.key)
			if !reflect.DeepEqual(got.Object[tt.field], tt.want) {
				t.Errorf("%s = %v, want %v", tt.field, got.Object[tt.field], tt.want)
			}
			if got.GetUID() != created.GetUID() || got.GetCreationTimestamp() != created.GetCreationTimestamp() {
				t.Errorf("the creation metadata changed from %v to %v", created, got)
			}

			before := store[tt.key]
			if err := run(t, store, applyObject, "", tt.next); err != nil {
				t.Fatal(err)
			}
			if store[tt.key] != before {
				t.Errorf("applying the same again changed %q to %q", before, store[tt.key])
			}
		})
	}
}

func TestCreateAndReplace(t *testing.T) {
	const second = `{"apiVersion":"example.com/v1","kind":"Foo","metadata":{"name":"a"},"size":2}`
	store := clienttest.Store{}

	checkError(t, run(t, store, replaceObject, "", foos, second), "not found")
	delete(store, foosKey)
	// The definition comes from another file, after the object.
	checkError(t, run(t, store, createObject, "", second, foos), "")
	checkSize(t, store, int64(2))
	uid := load(t, store, fooKey).GetUID()

	checkError(t, run(t, store, createObject, "", foo), "already exists")
	checkSize(t, store, int64(2))

	checkError(t, run(t, store, replaceObject, "", strings.Replace(second, "2", `"x"`, 1)), "is invalid")
	checkError(t, run(t, store, replaceObject, "other", foo), "does not match")
	checkError(t, run(t, store, replaceObject, "", foo), "")
	checkSize(t, store, int64(1))
	if got := load(t, store, fooKey).GetUID(); got != uid {
		t.Errorf("uid = %q, want %q", got, uid)
	}
}

func TestReplaceKeepsStatus(t *testing.T) {
	const pod = `{apiVersion: v1, kind: Pod, metadata: {name: a}, spec: {nodeName: %s}`
	store := clienttest.Store{}
	checkError(t, run(t, store, createObject, "", strings.Replace(pod, "%s", "node-1", 1)+`, status: {phase: Running}}`), "")
	checkError(t, run(t, store, replaceObject, "", strings.Replace(pod, "%s", "node-2", 1)+`}`), "")
	got := load(t, store, "/registry/pods/default/a")
	phase, _, _ := unstructured.NestedString(got.Object, "status", "phase")
	node, _, _ := unstructured.NestedString(got.Object, "spec", "nodeName")
	if phase != "Running" || node != "node-2" {
		t.Errorf("phase = %q, node = %q", phase, node)
	}
}

func TestLabelAndAnnotate(t *testing.T) {
	labeled := strings.Replace(foo, `"name":"a"`, `"name":"a","labels":{"x":"1"},"annotations":{"x":"1"}`, 1)
	for _, tt := range []struct {
		name      string
		args      []string
		overwrite bool
		want      map[string]string
		wantErr   string
	}{
		{name: "add", args: []string{"y=2"}, want: map[string]string{"x": "1", "y": "2"}},
		{name: "remove", args: []string{"x-"}},
		{name: "same value", args: []string{"x=1"}, want: map[string]string{"x": "1"}},
		{name: "existing", args: []string{"x=2"}, wantErr: "--overwrite"},
		{name: "overwrite", args: []string{"x=2"}, overwrite: true, want: map[string]string{"x": "2"}},
		{name: "set and remove", args: []string{"x=1", "x-"}, wantErr: "both"},
		{name: "no value", args: []string{"x"}, wantErr: "key=value"},
		{name: "invalid key", args: []string{"a b=1"}, wantErr: "invalid"},
	} {
		for _, m := range []metadataMap{labels, annotations} {
			t.Run(m.name+"/"+tt.name, func(t *testing.T) {
				store := clienttest.Store{foosKey: foos, fooKey: labeled}
				flags := &labelFlagpole{Output: "none", Prefix: "/registry", Overwrite: tt.overwrite, Validate: true}
				err := metadataCommand(t.Context(), clienttest.NewClient(store), flags, m, append([]string{"foo", "a"}, tt.args...))
				checkError(t, err, tt.wantErr)
				if tt.wantErr != "" {
					tt.want = map[string]string{"x": "1"}
				}
				if got := m.get(load(t, store, fooKey)); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("got %v, want %v", got, tt.want)
				}
			})
		}
	}

	if _, _, err := labels.parse([]string{"x=a b"}); err == nil {
		t.Error("a label with a space must be refused")
	}
	if _, _, err := annotations.parse([]string{"x=a b"}); err != nil {
		t.Error(err)
	}
}
