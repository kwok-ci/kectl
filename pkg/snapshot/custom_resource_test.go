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

package snapshot

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kwok-ci/kectl/pkg/apis/action/v1alpha1"
	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestGVRFromKey(t *testing.T) {
	tests := []struct {
		key  string
		gvk  schema.GroupVersionKind
		want string
	}{
		// The plural can be anything, it does not have to derive from the kind.
		{"/registry/example.com/geese/x/a", schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Goose"}, "geese"},
		{"/registry/pods/x/a", schema.GroupVersionKind{Version: "v1", Kind: "Pod"}, "pods"},
		{"/registry/minions/a", schema.GroupVersionKind{Version: "v1", Kind: "Node"}, "nodes"},
		{"/registry/ingress/x/a", schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress"}, "ingresses"},
	}
	for _, tt := range tests {
		got := gvrFromKey("/registry", tt.key, tt.gvk)
		if want := tt.gvk.GroupVersion().WithResource(tt.want); got != want {
			t.Errorf("gvrFromKey(%q) = %v, want %v", tt.key, got, want)
		}
	}
}

func TestRecordCustomResourceUpdate(t *testing.T) {
	saver, err := NewSaver(SaveConfig{Codecs: scheme.Codecs, Scheme: scheme.Scheme, Prefix: "/registry"})
	if err != nil {
		t.Fatal(err)
	}

	key := []byte("/registry/example.com/geese/x/a")
	created := `{"apiVersion":"example.com/v1","kind":"Goose","metadata":{"name":"a","namespace":"x"},"spec":{"removed":1,"list":[1,2],"kept":true}}`
	updated := `{"apiVersion":"example.com/v1","kind":"Goose","metadata":{"name":"a","namespace":"x"},"spec":{"added":"v","list":[3],"kept":true}}`

	rp, err := saver.buildResourcePatch(&client.KeyValue{Key: key, Value: []byte(created)})
	if err != nil {
		t.Fatal(err)
	}
	if rp.Method != v1alpha1.PatchMethodCreate {
		t.Fatalf("method = %v, want %v", rp.Method, v1alpha1.PatchMethodCreate)
	}

	rp, err = saver.buildResourcePatch(&client.KeyValue{Key: key, Value: []byte(updated)})
	if err != nil {
		t.Fatal(err)
	}
	if rp.Method != v1alpha1.PatchMethodPatch {
		t.Fatalf("method = %v, want %v", rp.Method, v1alpha1.PatchMethodPatch)
	}
	if got := rp.GetTargetGroupVersionResource().Resource; got != "geese" {
		t.Errorf("resource = %q, want geese", got)
	}

	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON([]byte(created)); err != nil {
		t.Fatal(err)
	}
	data, err := applyPatch(obj, rp.Template)
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(updated), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replayed object = %s, want %s", data, updated)
	}
}
