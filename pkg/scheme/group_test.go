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

package scheme

import (
	"testing"
)

func TestIsCustomGroup(t *testing.T) {
	for group, want := range map[string]bool{
		"":                          false,
		"apps":                      false,
		"networking.k8s.io":         false,
		"rbac.authorization.k8s.io": false,
		"apiextensions.k8s.io":      false,
		"apiregistration.k8s.io":    false,
		"example.com":               true,
		"kwok.x-k8s.io":             true,
		"gateway.networking.k8s.io": true,
		"snapshot.storage.k8s.io":   true,
	} {
		if got := IsCustomGroup(group); got != want {
			t.Errorf("IsCustomGroup(%q) = %v, want %v", group, got, want)
		}
	}
}
