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
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestGVRFromGVK(t *testing.T) {
	tests := []struct {
		gvk  schema.GroupVersionKind
		want string
	}{
		{schema.GroupVersionKind{Version: "v1", Kind: "Pod"}, "pods"},
		{schema.GroupVersionKind{Version: "v1", Kind: "Endpoints"}, "endpoints"},
		{schema.GroupVersionKind{Version: "v1", Kind: "Event"}, "events"},
		{schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"}, "networkpolicies"},
		{schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress"}, "ingresses"},
		{schema.GroupVersionKind{Group: "storage.k8s.io", Version: "v1", Kind: "StorageClass"}, "storageclasses"},
		{schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Policy"}, "policies"},
	}
	for _, tt := range tests {
		t.Run(tt.gvk.Kind, func(t *testing.T) {
			got := gvrFromGVK(tt.gvk)
			want := tt.gvk.GroupVersion().WithResource(tt.want)
			if got != want {
				t.Errorf("gvrFromGVK() = %v, want %v", got, want)
			}
		})
	}
}
