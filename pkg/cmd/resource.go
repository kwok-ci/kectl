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

package cmd

import (
	"context"
	"fmt"

	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/wellknown"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// resolveResource returns the resource and namespace that are asked for on the command line.
func resolveResource(ctx context.Context, customResources *customresource.Cache, arg, namespace string, allNamespace bool) (schema.GroupResource, string, error) {
	gr := schema.ParseGroupResource(arg)
	if gr.Empty() {
		return gr, "", fmt.Errorf("invalid resource %q", arg)
	}

	correctGr, namespaced, found := wellknown.CorrectGroupResource(gr)
	if !found {
		res, err := customResources.Find(ctx, gr)
		if err != nil {
			return gr, "", err
		}
		if res == nil {
			// Whether an unknown resource is namespaced is unknown too, so rely on what is asked for.
			return gr, namespace, nil
		}
		correctGr, namespaced = res.GroupResource, res.Namespaced
	}

	switch {
	case !namespaced || allNamespace:
		namespace = ""
	case namespace == "":
		namespace = "default"
	}
	return correctGr, namespace, nil
}
