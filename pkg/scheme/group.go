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
	"strings"
)

// IsCustomGroup reports whether the group is served by custom resources
// instead of being built into Kubernetes.
//
// The suffix alone is not enough to tell them apart, as some custom resources
// use a group such as gateway.networking.k8s.io or snapshot.storage.k8s.io.
func IsCustomGroup(group string) bool {
	switch {
	case !strings.Contains(group, "."):
		return false
	case group == "apiextensions.k8s.io", group == "apiregistration.k8s.io":
		// Built-in, but their types are not part of the scheme.
		return false
	case strings.HasSuffix(group, ".k8s.io"):
		return !Scheme.IsGroupRegistered(group)
	default:
		return true
	}
}
