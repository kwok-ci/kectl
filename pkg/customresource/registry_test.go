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

package customresource

import (
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client/clienttest"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const definitions = "/registry/apiextensions.k8s.io/customresourcedefinitions/"

func TestFind(t *testing.T) {
	registry := NewRegistry(clienttest.NewClient(clienttest.Store{
		definitions + "mice.example.com":   `{"spec":{"group":"example.com","scope":"Namespaced","names":{"plural":"mice","singular":"mouse","kind":"Mouse","shortNames":["mo"]}}}`,
		definitions + "zoos.example.com":   `{"spec":{"group":"example.com","scope":"Cluster","names":{"plural":"zoos","singular":"zoo","kind":"Zoo","shortNames":["mice"]}}}`,
		definitions + "zoos.other.example": `{"spec":{"group":"other.example","scope":"Cluster","names":{"plural":"zoos","singular":"zoo","kind":"Zoo"}}}`,
	}), "/registry")

	for _, tt := range []struct {
		arg     string
		want    string
		wantErr string
	}{
		{arg: "mice", want: "mice.example.com"},
		{arg: "mouse", want: "mice.example.com"},
		{arg: "Mouse", want: "mice.example.com"},
		{arg: "mo", want: "mice.example.com"},
		{arg: "mo.example.com", want: "mice.example.com"},
		{arg: "mo.other.example"},
		{arg: "cats"},
		{arg: "zoo.other.example", want: "zoos.other.example"},
		{arg: "zoo", wantErr: "zoos.example.com, zoos.other.example"},
	} {
		t.Run(tt.arg, func(t *testing.T) {
			res, err := registry.Find(t.Context(), schema.ParseGroupResource(tt.arg))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if res != nil {
				got = res.String()
			}
			if got != tt.want {
				t.Errorf("Find() = %q, want %q", got, tt.want)
			}
		})
	}
}
