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

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/patch"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// maxPatchAttempts is how often a patch is tried if the object is changed at the same time.
const maxPatchAttempts = 5

var patchTypes = map[string]types.PatchType{
	"":          "",
	"json":      types.JSONPatchType,
	"merge":     types.MergePatchType,
	"strategic": types.StrategicMergePatchType,
}

type patchFlagpole struct {
	Namespace string
	Output    string
	Prefix    string
	Type      string
	Patch     string
	PatchFile string
	Validate  bool
}

func newCtlPatchCommand() *cobra.Command {
	flags := &patchFlagpole{}

	cmd := &cobra.Command{
		Args:  cobra.ExactArgs(2),
		Use:   "patch [resource] [name]",
		Short: "Patches the resource of k8s in etcd",
		RunE: func(cmd *cobra.Command, args []string) error {
			etcdclient, err := clientFromCmd(cmd)
			if err != nil {
				return err
			}
			err = patchCommand(cmd.Context(), etcdclient, flags, args)

			if err != nil {
				return fmt.Errorf("%v: %w", args, err)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&flags.Output, "output", "o", "key", "output format. One of: (json, yaml, key, none).")
	cmd.Flags().StringVarP(&flags.Namespace, "namespace", "n", "", "namespace of resource")
	cmd.Flags().StringVar(&flags.Prefix, "prefix", "/registry", "prefix to prepend to the resource")
	cmd.Flags().StringVar(&flags.Type, "type", "", "type of the patch. One of: (json, merge, strategic). Defaults to strategic for built-in resources and to merge for custom resources, which do not support strategic.")
	cmd.Flags().StringVarP(&flags.Patch, "patch", "p", "", "patch in JSON or YAML")
	cmd.Flags().StringVar(&flags.PatchFile, "patch-file", "", "path of the file with the patch, - for stdin")
	cmd.Flags().BoolVar(&flags.Validate, "validate", true, "validate custom resources against their custom resource definition")
	cmd.MarkFlagsOneRequired("patch", "patch-file")
	cmd.MarkFlagsMutuallyExclusive("patch", "patch-file")

	return cmd
}

func patchCommand(ctx context.Context, etcdclient client.Client, flags *patchFlagpole, args []string) error {
	patchType, ok := patchTypes[flags.Type]
	if !ok {
		return fmt.Errorf("unsupported patch type %q, use one of: json, merge, strategic", flags.Type)
	}
	name := args[1]
	if name == "" {
		return fmt.Errorf("resource name must not be empty")
	}
	patchData, err := readPatch(flags)
	if err != nil {
		return err
	}
	p, err := printer.NewPrinter(os.Stdout, flags.Output)
	if err != nil {
		return err
	}

	registry := customresource.NewRegistry(etcdclient, flags.Prefix)
	gr, namespace, err := resolveResource(ctx, registry, args[0], flags.Namespace, false)
	if err != nil {
		return err
	}
	target := []client.OpOption{
		client.WithName(name, namespace),
		client.WithGR(gr),
	}

	patchOnce := func() error {
		var stored *client.KeyValue
		_, err := etcdclient.Get(ctx, flags.Prefix, append(target[:len(target):len(target)],
			client.WithResponse(func(kv *client.KeyValue) error {
				stored = kv
				return nil
			}),
		)...)
		if err != nil {
			return err
		}
		if stored == nil {
			return fmt.Errorf("resource not found")
		}

		mediaType, err := encoding.DetectMediaType(stored.Value)
		if err != nil {
			return err
		}
		_, original, err := encoding.Convert(scheme.Codecs, mediaType, encoding.JSONMediaType, stored.Value)
		if err != nil {
			return err
		}
		old := &unstructured.Unstructured{}
		if err := old.UnmarshalJSON(original); err != nil {
			return err
		}

		modified, err := patch.Apply(scheme.Scheme, patchType, old.GroupVersionKind(), original, patchData)
		if err != nil {
			return err
		}
		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(modified); err != nil {
			return fmt.Errorf("the patched object is invalid: %w", err)
		}
		// These are part of the key or decide how the object is stored.
		if obj.GroupVersionKind() != old.GroupVersionKind() ||
			obj.GetName() != old.GetName() ||
			obj.GetNamespace() != old.GetNamespace() {
			return fmt.Errorf("the apiVersion, kind, name and namespace can not be patched")
		}

		if flags.Validate {
			var custom *customresource.Resource
			if gk := obj.GroupVersionKind().GroupKind(); scheme.IsCustomGroup(gk.Group) {
				custom, err = registry.FindKind(ctx, gk)
				if err != nil {
					return err
				}
			}
			if err := newCustomResourceValidator().validate(ctx, custom, obj, old); err != nil {
				return err
			}
		}

		data, err := encodeForStorage(obj, mediaType)
		if err != nil {
			return err
		}
		return etcdclient.Put(ctx, flags.Prefix, data, append(target[:len(target):len(target)],
			client.WithModRevision(stored.ModRevision),
			client.WithResponse(p.Print),
		)...)
	}

	for range maxPatchAttempts {
		err = patchOnce()
		if !errors.Is(err, client.ErrConflict) {
			break
		}
	}
	return err
}

// readPatch returns the JSON of the patch.
func readPatch(flags *patchFlagpole) ([]byte, error) {
	data := []byte(flags.Patch)
	var err error
	switch flags.PatchFile {
	case "":
	case "-":
		data, err = io.ReadAll(os.Stdin)
	default:
		data, err = os.ReadFile(flags.PatchFile)
	}
	if err != nil {
		return nil, err
	}
	data, err = yaml.YAMLToJSON(data)
	if err != nil {
		return nil, fmt.Errorf("failed to decode patch: %w", err)
	}
	if string(data) == "null" {
		return nil, fmt.Errorf("the patch must not be empty")
	}
	return data, nil
}
