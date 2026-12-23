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
	"github.com/kwok-ci/kectl/pkg/scheme"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
)

var patchMetaCache = map[schema.GroupVersionKind]strategicpatch.LookupPatchMeta{}

// PatchMetaFromStruct is a PatchMetaFromStruct implementation that uses strategicpatch.
// It returns nil for the kinds without a Go type, such as custom resources,
// which can only be patched with a JSON merge patch.
func PatchMetaFromStruct(gvk schema.GroupVersionKind) (strategicpatch.LookupPatchMeta, error) {
	if obj, ok := patchMetaCache[gvk]; ok {
		return obj, nil
	}

	obj, err := scheme.Scheme.New(gvk)
	if runtime.IsNotRegisteredError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pm, err := strategicpatch.NewPatchMetaFromStruct(obj)
	if err != nil {
		return nil, err
	}

	patchMetaCache[gvk] = pm

	return pm, nil
}
