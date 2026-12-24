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

package validation

import (
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const definition = `
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: foos.example.com}
spec:
  group: example.com
  scope: Namespaced
  names: {plural: foos, kind: Foo}
  versions:
  - name: v1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
        required: [spec]
        properties:
          spec:
            type: object
            required: [mode]
            x-kubernetes-validations:
            - {rule: "self.min <= self.max", message: min must not exceed max}
            - {rule: "self.max == oldSelf.max", message: max is immutable}
            properties:
              mode: {type: string, enum: [a, b], default: a}
              min: {type: integer, default: 0}
              max: {type: integer, default: 10}
              tags: {type: array, x-kubernetes-list-type: set, items: {type: string}}
`

// oldDefinition has a schema for all versions, which is not structural.
const oldDefinition = `
apiVersion: apiextensions.k8s.io/v1beta1
kind: CustomResourceDefinition
metadata: {name: foos.example.com}
spec:
  group: example.com
  version: v1
  scope: Namespaced
  names: {plural: foos, kind: Foo}
  versions: [{name: v1, served: true, storage: true}]
  validation: {openAPIV3Schema: {properties: {spec: {properties: {min: {type: integer}}}}}}
`

func object(t *testing.T, version, meta, spec string) *unstructured.Unstructured {
	t.Helper()
	obj := &unstructured.Unstructured{}
	err := yaml.Unmarshal([]byte("{apiVersion: example.com/"+version+", kind: Foo, metadata: "+meta+", spec: "+spec+"}"), &obj.Object)
	if err != nil {
		t.Fatal(err)
	}
	data, err := obj.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := obj.UnmarshalJSON(data); err != nil {
		t.Fatal(err)
	}
	return obj
}

func TestValidate(t *testing.T) {
	const meta = "{name: a, namespace: x}"
	for _, tt := range []struct {
		name       string
		definition string
		version    string
		meta       string
		spec       string
		old        string
		wantErr    string
	}{
		{name: "valid", spec: "{mode: b, min: 1, max: 2, tags: [p, q]}"},
		{name: "defaults", spec: "{}"},
		{name: "wrong type", spec: "{min: x}", wantErr: "spec.min"},
		{name: "enum", spec: "{mode: c}", wantErr: "spec.mode"},
		{name: "duplicate in a set", spec: "{tags: [x, x]}", wantErr: "spec.tags[1]"},
		{name: "rule", spec: "{min: 11}", wantErr: "min must not exceed max"},
		{name: "immutable field can be changed", spec: "{max: 5}", old: "{max: 6}"},
		{name: "unknown field", spec: "{foo: 1}", wantErr: "spec.foo"},
		{name: "unknown field that was there before", spec: "{foo: 1}", old: "{foo: 2}"},
		{name: "undefined version", version: "v2", spec: "{}", wantErr: `version "v2"`},
		{name: "missing namespace", meta: "{name: a}", spec: "{}", wantErr: "metadata.namespace"},
		{name: "invalid name", meta: "{name: A_, namespace: x}", spec: "{}", wantErr: "metadata.name"},
		{name: "v1beta1", definition: oldDefinition, spec: "{min: 1, foo: 1}"},
		{name: "v1beta1 wrong type", definition: oldDefinition, spec: "{min: x}", wantErr: "spec.min"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.definition == "" {
				tt.definition = definition
			}
			if tt.version == "" {
				tt.version = "v1"
			}
			if tt.meta == "" {
				tt.meta = meta
			}
			data, err := yaml.YAMLToJSON([]byte(tt.definition))
			if err != nil {
				t.Fatal(err)
			}
			v, err := NewValidator(data)
			if err != nil {
				t.Fatal(err)
			}
			obj := object(t, tt.version, tt.meta, tt.spec)
			var old *unstructured.Unstructured
			if tt.old != "" {
				old = object(t, tt.version, tt.meta, tt.old)
			}

			before := obj.DeepCopy()
			err = v.Validate(t.Context(), obj, old)
			if tt.wantErr == "" && err != nil {
				t.Errorf("err = %v, want nil", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
			if !reflect.DeepEqual(obj, before) {
				t.Errorf("the object has been changed to %v", obj)
			}
		})
	}
}
