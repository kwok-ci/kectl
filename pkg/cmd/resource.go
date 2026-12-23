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
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/wellknown"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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

// parseArgs returns the resource and name of the forms TYPE, TYPE NAME and TYPE/NAME.
func parseArgs(args []string) (resource, name string, hasName bool, err error) {
	if !strings.Contains(args[0], "/") {
		if len(args) == 1 {
			return args[0], "", false, nil
		}
		return args[0], args[1], true, nil
	}
	if len(args) != 1 {
		return "", "", false, fmt.Errorf("a name can not be given in addition to %q", args[0])
	}
	resource, name, err = splitTypeName(args[0])
	return resource, name, true, err
}

// splitTypeName splits the form TYPE/NAME.
func splitTypeName(arg string) (resource, name string, err error) {
	resource, name, _ = strings.Cut(arg, "/")
	if resource == "" || name == "" || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("arguments in resource/name form must have a single resource and name, not %q", arg)
	}
	return resource, name, nil
}

// target is a single object that is asked for on the command line.
type target struct {
	schema.GroupResource
	name      string
	namespace string
}

// resolveTargets returns the objects that are identified by files or by arguments, with the same forms as kubectl:
// TYPE NAME..., TYPE1,TYPE2 NAME... and TYPE/NAME...
func resolveTargets(ctx context.Context, customResources *customresource.Cache, filenames, args []string, namespace string) ([]target, error) {
	if len(filenames) == 0 {
		return resolveArgs(ctx, customResources, args, namespace)
	}
	if len(args) != 0 {
		return nil, errors.New("when files or stdin are provided as resource input, you may not specify resource arguments as well")
	}

	var targets []target
	err := visitFiles(ctx, customResources, filenames, namespace, func(obj *unstructured.Unstructured, gr schema.GroupResource) error {
		targets = append(targets, target{GroupResource: gr, name: obj.GetName(), namespace: obj.GetNamespace()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, errors.New("no objects found in the files")
	}
	return targets, nil
}

func resolveArgs(ctx context.Context, customResources *customresource.Cache, args []string, namespace string) ([]target, error) {
	if len(args) == 0 {
		return nil, errors.New("you must provide one or more resources by argument or filename")
	}

	// The type and name of each object.
	var pairs [][2]string
	if strings.Contains(strings.Join(args, ""), "/") {
		for _, arg := range args {
			if !strings.Contains(arg, "/") {
				return nil, errors.New("there is no need to specify a resource type as a separate argument when passing arguments in resource/name form")
			}
			resource, name, err := splitTypeName(arg)
			if err != nil {
				return nil, err
			}
			pairs = append(pairs, [2]string{resource, name})
		}
	} else {
		if len(args) == 1 {
			return nil, errors.New("resource(s) were provided, but no name was specified")
		}
		for _, resource := range strings.Split(args[0], ",") {
			for _, name := range args[1:] {
				if name == "" {
					return nil, errors.New("resource name must not be empty")
				}
				pairs = append(pairs, [2]string{resource, name})
			}
		}
	}

	targets := make([]target, 0, len(pairs))
	for _, pair := range pairs {
		gr, ns, err := resolveResource(ctx, customResources, pair[0], namespace, false)
		if err != nil {
			return nil, err
		}
		targets = append(targets, target{GroupResource: gr, name: pair[1], namespace: ns})
	}
	return targets, nil
}

// visitFiles visits the objects of the files, - is stdin. Their namespace is set if they do not specify one.
func visitFiles(ctx context.Context, customResources *customresource.Cache, filenames []string, namespace string, visit func(obj *unstructured.Unstructured, gr schema.GroupResource) error) error {
	readers := make([]io.Reader, 0, 2*len(filenames))
	for _, name := range filenames {
		if name == "-" {
			readers = append(readers, os.Stdin)
		} else {
			f, err := os.Open(name)
			if err != nil {
				return err
			}
			defer func() {
				_ = f.Close()
			}()
			readers = append(readers, f)
		}
		readers = append(readers, strings.NewReader("\n---\n"))
	}

	return visitResources(ctx, customResources, io.MultiReader(readers...), func(obj *unstructured.Unstructured, custom *customresource.Resource) error {
		kind, name := obj.GetKind(), obj.GetName()
		if name == "" {
			return fmt.Errorf("%s: resource name must not be empty", kind)
		}
		gr := setTarget(obj, custom, namespace)
		if ns := obj.GetNamespace(); namespace != "" && ns != "" && ns != namespace {
			return fmt.Errorf("%s %q: the namespace %q does not match the namespace %q that is asked for", kind, name, ns, namespace)
		}
		return visit(obj, gr)
	})
}
