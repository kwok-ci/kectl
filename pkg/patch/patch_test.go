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

package patch

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/scheme"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

func TestApply(t *testing.T) {
	pod := schema.GroupVersionKind{Version: "v1", Kind: "Pod"}
	custom := schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Foo"}
	const (
		original = `{"spec":{"n":9007199254740993,"containers":[{"name":"a","image":"x"},{"name":"b","image":"x"}]}}`
		change   = `{"spec":{"containers":[{"name":"b","image":"y"}]}}`
		merged   = `{"spec":{"n":9007199254740993,"containers":[{"name":"a","image":"x"},{"name":"b","image":"y"}]}}`
		replaced = `{"spec":{"n":9007199254740993,"containers":[{"name":"b","image":"y"}]}}`
	)
	for _, tt := range []struct {
		name      string
		patchType types.PatchType
		gvk       schema.GroupVersionKind
		patch     string
		want      string
		wantErr   string
	}{
		{name: "default of a built-in resource", gvk: pod, patch: change, want: merged},
		{name: "default of a custom resource", gvk: custom, patch: change, want: replaced},
		{name: "strategic", patchType: types.StrategicMergePatchType, gvk: pod, patch: change, want: merged},
		{name: "strategic of a custom resource", patchType: types.StrategicMergePatchType, gvk: custom, patch: change, wantErr: "not supported"},
		{name: "merge", patchType: types.MergePatchType, gvk: pod, patch: change, want: replaced},
		{name: "merge removes null", patchType: types.MergePatchType, gvk: custom, patch: `{"spec":{"containers":null}}`, want: `{"spec":{"n":9007199254740993}}`},
		{name: "merge with a list", patchType: types.MergePatchType, gvk: custom, patch: `[]`, wantErr: "decode merge patch"},
		{name: "json", patchType: types.JSONPatchType, gvk: pod, patch: `[{"op":"test","path":"/spec/containers/0/name","value":"a"},{"op":"remove","path":"/spec/containers/0"},{"op":"replace","path":"/spec/containers/0/image","value":"y"}]`, want: replaced},
		{name: "json with a failing test", patchType: types.JSONPatchType, gvk: pod, patch: `[{"op":"test","path":"/spec/n","value":1}]`, wantErr: "apply JSON patch"},
		{name: "unknown", patchType: "foo", gvk: pod, patch: `{}`, wantErr: "unsupported"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := Apply(scheme.Scheme, tt.patchType, tt.gvk, []byte(original), []byte(tt.patch))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, want := decode(t, data), decode(t, []byte(tt.want)); !reflect.DeepEqual(got, want) {
				t.Errorf("Apply() = %s, want %s", data, tt.want)
			}
		})
	}
}

func decode(t *testing.T, data []byte) (v any) {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(string(data)))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
