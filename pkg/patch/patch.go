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

// Package patch applies patches to objects the way kube-apiserver does.
package patch

import (
	"fmt"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
)

// Apply returns the JSON of the object with the JSON of the patch applied.
// If the patch type is empty, it is a strategic merge patch for the kinds with a Go type in the scheme,
// and a JSON merge patch for the others, such as custom resources.
func Apply(scheme *runtime.Scheme, patchType types.PatchType, gvk schema.GroupVersionKind, original, patch []byte) ([]byte, error) {
	if patchType == "" {
		patchType = types.StrategicMergePatchType
		if !scheme.Recognizes(gvk) {
			patchType = types.MergePatchType
		}
	}

	switch patchType {
	case types.JSONPatchType:
		p, err := jsonpatch.DecodePatch(patch)
		if err != nil {
			return nil, fmt.Errorf("failed to decode JSON patch: %w", err)
		}
		data, err := p.Apply(original)
		if err != nil {
			return nil, fmt.Errorf("failed to apply JSON patch: %w", err)
		}
		return data, nil
	case types.MergePatchType:
		// Anything but an object would replace the original instead of being merged.
		if err := json.Unmarshal(patch, &map[string]any{}); err != nil {
			return nil, fmt.Errorf("failed to decode merge patch: %w", err)
		}
		data, err := jsonpatch.MergePatch(original, patch)
		if err != nil {
			return nil, fmt.Errorf("failed to apply merge patch: %w", err)
		}
		return data, nil
	case types.StrategicMergePatchType:
		return strategic(scheme, gvk, original, patch)
	default:
		return nil, fmt.Errorf("unsupported patch type %q", patchType)
	}
}

func strategic(scheme *runtime.Scheme, gvk schema.GroupVersionKind, original, patch []byte) ([]byte, error) {
	obj, err := scheme.New(gvk)
	if err != nil {
		if runtime.IsNotRegisteredError(err) {
			return nil, fmt.Errorf("strategic merge patch is not supported for %s, use a merge or JSON patch", gvk)
		}
		return nil, err
	}
	patchMeta, err := strategicpatch.NewPatchMetaFromStruct(obj)
	if err != nil {
		return nil, fmt.Errorf("failed to lookup patch meta: %w", err)
	}

	var originalMap, patchMap map[string]any
	if err := json.Unmarshal(original, &originalMap); err != nil {
		return nil, fmt.Errorf("failed to decode object: %w", err)
	}
	if err := json.Unmarshal(patch, &patchMap); err != nil {
		return nil, fmt.Errorf("failed to decode strategic merge patch: %w", err)
	}
	merged, err := strategicpatch.StrategicMergeMapPatchUsingLookupPatchMeta(originalMap, patchMap, patchMeta)
	if err != nil {
		return nil, fmt.Errorf("failed to apply strategic merge patch: %w", err)
	}
	return json.Marshal(merged)
}
