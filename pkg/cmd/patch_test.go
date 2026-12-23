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
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/client/clienttest"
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
		{name: "merge", flags: patchFlagpole{Patch: `{"size":2}`}, want: int64(2)},
		{name: "yaml", flags: patchFlagpole{Patch: `size: 2`}, want: int64(2)},
		{name: "json", flags: patchFlagpole{Type: "json", Patch: `[{"op":"replace","path":"/size","value":2}]`}, want: int64(2)},
		{name: "strategic", flags: patchFlagpole{Type: "strategic", Patch: `{"size":2}`}, want: int64(1), wantErr: "not supported"},
		{name: "invalid", flags: patchFlagpole{Patch: `{"size":"x"}`}, want: int64(1), wantErr: "--validate=false"},
		{name: "rename", flags: patchFlagpole{Patch: `{"metadata":{"name":"b"}}`}, want: int64(1), wantErr: "can not be changed"},
		{name: "empty", want: int64(1), wantErr: "must not be empty"},
		{name: "missing", object: "b", flags: patchFlagpole{Patch: `{"size":2}`}, want: int64(1), wantErr: "not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := clienttest.Store{foosKey: foos, fooKey: foo}
			tt.flags.Output, tt.flags.Prefix, tt.flags.Validate = "none", "/registry", true
			if tt.object == "" {
				tt.object = "a"
			}
			err := patchCommand(t.Context(), clienttest.NewClient(store), &tt.flags, []string{"foo", tt.object})
			checkError(t, err, tt.wantErr)
			checkSize(t, store, tt.want)
		})
	}

	t.Run("invalid without validation", func(t *testing.T) {
		store := clienttest.Store{foosKey: foos, fooKey: foo}
		flags := &patchFlagpole{Output: "none", Prefix: "/registry", Patch: `{"size":"x"}`}
		checkError(t, patchCommand(t.Context(), clienttest.NewClient(store), flags, []string{"foo", "a"}), "")
		checkSize(t, store, "x")
	})
}

func TestPatchBuiltinResource(t *testing.T) {
	const key = "/registry/pods/default/a"
	_, value, err := encoding.Convert(scheme.Codecs, encoding.JSONMediaType, encoding.StorageBinaryMediaType,
		[]byte(`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a","namespace":"default"},"spec":{"containers":[{"name":"a","image":"x"},{"name":"b","image":"x"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	store := clienttest.Store{key: string(value)}
	flags := &patchFlagpole{Output: "none", Prefix: "/registry", Validate: true, Patch: `{"spec":{"containers":[{"name":"b","image":"y"}]}}`}
	if err := patchCommand(t.Context(), clienttest.NewClient(store), flags, []string{"po", "a"}); err != nil {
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
			store := clienttest.Store{fooKey: foo}
			c := &racingClient{Client: clienttest.NewClient(store), races: tt.races}
			flags := &patchFlagpole{Output: "none", Prefix: "/registry", Namespace: "default", Patch: `{"size":2}`}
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
	store := clienttest.Store{foosKey: foos, fooKey: foo}
	flags := &putFlagpole{Output: "none", Prefix: "/registry", Path: path, Validate: true}
	checkError(t, putCommand(t.Context(), clienttest.NewClient(store), flags, nil), "size")
	checkSize(t, store, int64(1))

	flags.Validate = false
	checkError(t, putCommand(t.Context(), clienttest.NewClient(store), flags, nil), "")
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

func checkSize(t *testing.T, store clienttest.Store, want any) {
	t.Helper()
	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON([]byte(store[fooKey])); err != nil {
		t.Fatal(err)
	}
	if got := obj.Object["size"]; got != want {
		t.Errorf("size = %v, want %v", got, want)
	}
}
