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

package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unicode/utf8"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/kwok-ci/kectl/pkg/scheme"
	utilyaml "github.com/kwok-ci/kectl/pkg/utils/yaml"
	"github.com/kwok-ci/kectl/pkg/wellknown"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
)

type putFlagpole struct {
	Namespace    string
	Output       string
	Path         string
	Prefix       string
	AllNamespace bool
	Validate     bool
}

func newCtlPutCommand() *cobra.Command {
	flags := &putFlagpole{}

	cmd := &cobra.Command{
		Args:  cobra.RangeArgs(0, 2),
		Use:   "put [resource] [name]",
		Short: "Puts the resource of k8s in etcd",
		RunE: func(cmd *cobra.Command, args []string) error {
			etcdclient, err := clientFromCmd(cmd)
			if err != nil {
				return err
			}
			err = putCommand(cmd.Context(), etcdclient, flags, args)

			if err != nil {
				return fmt.Errorf("%v: %w", args, err)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&flags.Output, "output", "o", "key", "output format. One of: (json, yaml, key, none).")
	cmd.Flags().StringVarP(&flags.Namespace, "namespace", "n", "", "namespace of resource")
	cmd.Flags().StringVar(&flags.Prefix, "prefix", "/registry", "prefix to prepend to the resource")
	cmd.Flags().StringVar(&flags.Path, "path", "", "path of the file")
	cmd.Flags().BoolVarP(&flags.AllNamespace, "all-namespace", "A", false, "all namespace")
	cmd.Flags().BoolVar(&flags.Validate, "validate", true, "validate custom resources against their custom resource definition")

	return cmd
}

func putCommand(ctx context.Context, etcdclient client.Client, flags *putFlagpole, args []string) error {
	var reader io.Reader
	var err error
	switch flags.Path {
	case "-":
		reader = os.Stdin
	case "":
		return fmt.Errorf("path is required")
	default:
		reader, err = os.Open(flags.Path)
		if err != nil {
			return err
		}
	}

	var wantGr *schema.GroupResource
	var wantName string
	wantNamespace := flags.Namespace
	customResources := customresource.NewCache(etcdclient, flags.Prefix)
	if len(args) != 0 {
		var gr schema.GroupResource
		gr, wantNamespace, err = resolveResource(ctx, customResources, args[0], flags.Namespace, flags.AllNamespace)
		if err != nil {
			return err
		}
		wantGr = &gr
		if len(args) >= 2 {
			wantName = args[1]
		}
	}

	start := time.Now()

	var count int
	p, err := printer.NewPrinter(os.Stdout, flags.Output)
	if err != nil {
		return err
	}

	validator := newCustomResourceValidator()

	// put stores the object, custom is nil if it is not a known custom resource.
	put := func(obj *unstructured.Unstructured, custom *customresource.Resource) error {
		targetName := obj.GetName()
		if targetName == "" {
			// There will be some unnamed hidden resources, which we should also ignore.
			return nil
		}

		targetGr := setTarget(obj, custom, flags.Namespace)
		targetNamespace := obj.GetNamespace()

		if targetNamespace != "" && wantNamespace != "" && targetNamespace != wantNamespace {
			return nil
		}

		if wantGr != nil && *wantGr != targetGr {
			return nil
		}

		if wantName != "" && wantName != targetName {
			return nil
		}

		mediaType, err := client.MediaTypeFromGR(targetGr)
		if err != nil {
			return err
		}

		setCreationMetadata(obj, start)

		if flags.Validate {
			if err := validator.validate(ctx, custom, obj, nil); err != nil {
				return err
			}
		}

		data, err := encodeForStorage(obj, mediaType)
		if err != nil {
			return err
		}

		opOpts := []client.OpOption{
			client.WithName(targetName, targetNamespace),
			client.WithGR(targetGr),
		}

		if flags.Output == "key" {
			opOpts = append(opOpts,
				client.WithResponse(func(kv *client.KeyValue) error {
					count++
					return p.Print(kv)
				}),
				client.WithKeysOnly(),
			)
		} else {
			opOpts = append(opOpts,
				client.WithResponse(p.Print),
			)
		}

		err = etcdclient.Put(ctx, flags.Prefix, data,
			opOpts...,
		)
		if err != nil {
			return err
		}

		if customresource.IsDefinition(obj.GroupVersionKind().GroupKind()) {
			customResources.Invalidate()
		}
		return nil
	}

	err = visitResources(ctx, customResources, reader, put)
	if err != nil {
		return err
	}

	if flags.Output == "key" {
		fmt.Fprintf(os.Stderr, "put %d keys\n", count)
	}
	return nil
}

// setTarget returns the resource of the object, and sets its namespace if it does not specify one.
// custom is nil if it is not a known custom resource.
func setTarget(obj *unstructured.Unstructured, custom *customresource.Resource, namespace string) schema.GroupResource {
	var gr schema.GroupResource
	if custom != nil {
		gr = custom.GroupResource
	} else {
		// TODO: Use a safe way to convert GVK to GVR
		//       Verify that all built-in resources conform to this rule
		gvr, _ := meta.UnsafeGuessKindToResource(obj.GroupVersionKind())
		gr = gvr.GroupResource()
	}

	if obj.GetNamespace() == "" {
		if namespace = defaultNamespace(gr, custom, namespace); namespace != "" {
			obj.SetNamespace(namespace)
		}
	}
	return gr
}

// visitResources visits the objects of the reader, along with the custom resource they belong to.
// Custom resources without a known definition are visited last, as it may follow later in the input.
func visitResources(ctx context.Context, customResources *customresource.Cache, reader io.Reader, visit func(obj *unstructured.Unstructured, custom *customresource.Resource) error) error {
	var pending []*unstructured.Unstructured
	err := decodeToUnstructured(reader, func(obj *unstructured.Unstructured) error {
		gk := obj.GroupVersionKind().GroupKind()
		if !scheme.IsCustomGroup(gk.Group) {
			return visit(obj, nil)
		}
		custom, err := customResources.FindKind(ctx, gk)
		if err != nil {
			return err
		}
		if custom == nil {
			pending = append(pending, obj)
			return nil
		}
		return visit(obj, custom)
	})
	if err != nil {
		return err
	}
	for _, obj := range pending {
		custom, err := customResources.FindKind(ctx, obj.GroupVersionKind().GroupKind())
		if err != nil {
			return err
		}
		if err := visit(obj, custom); err != nil {
			return err
		}
	}
	return nil
}

// defaultNamespace returns the namespace of an object that does not specify one,
// which is empty for cluster-scoped resources.
func defaultNamespace(gr schema.GroupResource, custom *customresource.Resource, namespace string) string {
	_, namespaced, found := wellknown.CorrectGroupResource(gr)
	if custom != nil {
		namespaced, found = custom.Namespaced, true
	}
	switch {
	case !found:
		// Whether a resource without a definition is namespaced is unknown, so rely on what is asked for.
		return namespace
	case !namespaced:
		return ""
	case namespace == "":
		return "default"
	default:
		return namespace
	}
}

func decodeToUnstructured(reader io.Reader, visitFunc func(obj *unstructured.Unstructured) error) error {
	r := yaml.NewYAMLReader(bufio.NewReader(reader))
	for {
		doc, err := r.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		objs, err := decodeDocument(doc)
		if err != nil {
			return err
		}
		for _, obj := range objs {
			if !obj.IsList() {
				if err := visitFunc(obj); err != nil {
					return err
				}
				continue
			}
			err = obj.EachListItem(func(object runtime.Object) error {
				obj := object.(*unstructured.Unstructured)
				if len(obj.Object) == 0 {
					return nil
				}
				return visitFunc(obj)
			})
			if err != nil {
				return err
			}
		}
	}
}

// decodeDocument returns the objects of a YAML document. There is more than one if it consists of
// JSON objects that follow each other, as printed by get -o json. YAML would ignore all but the first.
func decodeDocument(doc []byte) ([]*unstructured.Unstructured, error) {
	values, err := splitJSON(doc)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		value, err := utilyaml.YAMLToJSON(doc)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}

	var objs []*unstructured.Unstructured
	for _, value := range values {
		if string(bytes.TrimSpace(value)) == "null" {
			continue
		}
		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(value); err != nil {
			return nil, err
		}
		objs = append(objs, obj)
	}
	return objs, nil
}

// splitJSON returns the JSON objects that follow each other, or none if the data does not start with one.
func splitJSON(data []byte) ([]json.RawMessage, error) {
	// JSON would replace invalid characters, while YAML refuses them.
	if !utf8.Valid(data) {
		return nil, nil
	}
	var values []json.RawMessage
	for data = skipComments(data); len(data) != 0; data = skipComments(data) {
		if values == nil && data[0] != '{' {
			return nil, nil
		}
		var value json.RawMessage
		d := json.NewDecoder(bytes.NewReader(data))
		if err := d.Decode(&value); err != nil {
			if values == nil {
				// It can still be a flow mapping of YAML.
				return nil, nil
			}
			return nil, fmt.Errorf("invalid data after a JSON object: %w", err)
		}
		values = append(values, value)
		data = data[d.InputOffset():]
	}
	return values, nil
}

// skipComments returns the data without leading spaces, YAML comments and document markers.
func skipComments(data []byte) []byte {
	for {
		data = bytes.TrimSpace(data)
		if len(data) == 0 {
			return nil
		}
		line, rest, _ := bytes.Cut(data, []byte("\n"))
		content, _, _ := bytes.Cut(line, []byte("#"))
		switch string(bytes.TrimSpace(content)) {
		case "", "---", "...":
		default:
			return data
		}
		data = rest
	}
}
