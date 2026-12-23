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
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/client/clienttest"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
)

func TestCustomResourceRoundTrip(t *testing.T) {
	const (
		crdKey = "/registry/apiextensions.k8s.io/customresourcedefinitions/mice.acme.io"
		crd    = `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"mice.acme.io"},"spec":{"group":"acme.io","scope":"Namespaced","names":{"plural":"mice","kind":"Mouse"}}}`
		aKey   = "/registry/acme.io/mice/x/a"
		bKey   = "/registry/acme.io/mice/x/b"
	)
	mouse := func(name, spec string) string {
		return `{"apiVersion":"acme.io/v1","kind":"Mouse","metadata":{"name":"` + name + `","namespace":"x"},"spec":` + spec + `}`
	}

	// The custom resources are sorted before their definition.
	source := clienttest.Store{
		crdKey: crd,
		aKey:   mouse("a", `{"size":1,"tags":["x","y"],"old":true}`),
		bKey:   mouse("b", `{}`),
	}
	saver, err := NewSaver(SaveConfig{Client: clienttest.NewClient(source), Codecs: scheme.Codecs, Scheme: scheme.Scheme, Prefix: "/registry"})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	if err := saver.Save(t.Context(), encoder); err != nil {
		t.Fatal(err)
	}

	updated := mouse("a", `{"size":2,"tags":["z"]}`)
	crdUpdated := crd[:len(crd)-1] + `,"status":{"storedVersions":["v1"]}}`
	for _, kv := range []*client.KeyValue{
		{Key: []byte(aKey), Value: []byte(updated)},
		{Key: []byte(bKey), PrevValue: []byte(source[bKey])},
		{Key: []byte("/registry/acme.io/mice/x/c"), Value: []byte(mouse("c", `{}`))},
		{Key: []byte(crdKey), Value: []byte(crdUpdated)},
	} {
		rp, err := saver.buildResourcePatch(kv)
		if err != nil {
			t.Fatal(err)
		}
		if err := encoder.Encode(rp); err != nil {
			t.Fatal(err)
		}
	}

	target := clienttest.Store{}
	loader, err := NewLoader(LoadConfig{Client: clienttest.NewClient(target), Codecs: scheme.Codecs, Scheme: scheme.Scheme, Prefix: "/registry"})
	if err != nil {
		t.Fatal(err)
	}
	decoder := yaml.NewDecoder(&buf)
	if err := loader.Load(t.Context(), decoder); err != nil {
		t.Fatal(err)
	}
	assertStore(t, target, source)

	if err := loader.Replay(t.Context(), decoder); err != nil {
		t.Fatal(err)
	}
	assertStore(t, target, clienttest.Store{
		crdKey:                       crdUpdated,
		aKey:                         updated,
		"/registry/acme.io/mice/x/c": mouse("c", `{}`),
	})
}

func assertStore(t *testing.T, got, want clienttest.Store) {
	t.Helper()
	if !reflect.DeepEqual(got.Keys(), want.Keys()) {
		t.Fatalf("keys = %q, want %q", got.Keys(), want.Keys())
	}
	for key := range want {
		var g, w any
		if err := json.Unmarshal([]byte(got[key]), &g); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(want[key]), &w); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s = %s, want %s", key, got[key], want[key])
		}
	}
}
