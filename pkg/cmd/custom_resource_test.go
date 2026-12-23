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
	"testing"

	"github.com/kwok-ci/kectl/pkg/client/clienttest"
)

const (
	miceKey = "/registry/apiextensions.k8s.io/customresourcedefinitions/mice.acme.io"
	mice    = `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"mice.acme.io"},"spec":{"group":"acme.io","scope":"Namespaced","names":{"plural":"mice","singular":"mouse","kind":"Mouse","shortNames":["mo"]}}}`
	zoosKey = "/registry/apiextensions.k8s.io/customresourcedefinitions/zoos.acme.io"
	zoos    = `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"zoos.acme.io"},"spec":{"group":"acme.io","scope":"Cluster","names":{"plural":"zoos","singular":"zoo","kind":"Zoo"}}}`
	mouse   = `{"apiVersion":"acme.io/v1","kind":"Mouse","metadata":{"name":"a"}}`
	zoo     = `{"apiVersion":"acme.io/v1","kind":"Zoo","metadata":{"name":"a"}}`
)

func TestDeleteCustomResource(t *testing.T) {
	const (
		a, b = "/registry/acme.io/mice/default/a", "/registry/acme.io/mice/x/a"
		z    = "/registry/acme.io/zoos/a"
	)
	for _, tt := range []struct {
		name  string
		args  []string
		flags delFlagpole
		want  []string
	}{
		{name: "short name in the default namespace", args: []string{"mo", "a"}, want: []string{b, z}},
		{name: "namespace", args: []string{"mouse.acme.io", "a"}, flags: delFlagpole{Namespace: "x"}, want: []string{a, z}},
		{name: "all in the default namespace", args: []string{"mice.acme.io"}, want: []string{b, z}},
		{name: "all namespaces", args: []string{"mice"}, flags: delFlagpole{AllNamespace: true}, want: []string{z}},
		{name: "cluster-scoped ignores the namespace", args: []string{"zoo", "a"}, flags: delFlagpole{Namespace: "x"}, want: []string{a, b}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := clienttest.Store{miceKey: mice, zoosKey: zoos, a: mouse, b: mouse, z: zoo}
			tt.flags.Output, tt.flags.Prefix = "none", "/registry"
			if err := delCommand(t.Context(), clienttest.NewClient(store), &tt.flags, tt.args); err != nil {
				t.Fatal(err)
			}
			if got, want := store.Keys(), append(tt.want, miceKey, zoosKey); !slices.Equal(got, want) {
				t.Errorf("keys = %q, want %q", got, want)
			}
		})
	}
}

func TestPutCustomResource(t *testing.T) {
	for _, tt := range []struct {
		name  string
		store clienttest.Store
		input string
		args  []string
		flags putFlagpole
		want  []string
	}{
		{
			name:  "defined in the cluster",
			store: clienttest.Store{miceKey: mice, zoosKey: zoos},
			input: mouse + "\n---\n" + zoo,
			want:  []string{"/registry/acme.io/mice/default/a", "/registry/acme.io/zoos/a"},
		},
		{
			name:  "defined later in the input",
			store: clienttest.Store{zoosKey: zoos},
			input: mouse + "\n---\n" + mice,
			want:  []string{"/registry/acme.io/mice/default/a"},
		},
		{
			name:  "selected by short name",
			store: clienttest.Store{miceKey: mice, zoosKey: zoos},
			input: mouse + "\n---\n" + zoo,
			args:  []string{"mo"},
			flags: putFlagpole{Namespace: "x"},
			want:  []string{"/registry/acme.io/mice/x/a"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "objects.yaml")
			if err := os.WriteFile(path, []byte(tt.input), 0o600); err != nil {
				t.Fatal(err)
			}
			tt.flags.Output, tt.flags.Prefix, tt.flags.Path = "none", "/registry", path
			if err := putCommand(t.Context(), clienttest.NewClient(tt.store), &tt.flags, tt.args); err != nil {
				t.Fatal(err)
			}
			if got, want := tt.store.Keys(), append(tt.want, miceKey, zoosKey); !slices.Equal(got, want) {
				t.Errorf("keys = %q, want %q", got, want)
			}
		})
	}
}
