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
	"os"
	"strings"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/patch"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

var patchTypes = map[string]types.PatchType{
	"json":      types.JSONPatchType,
	"merge":     types.MergePatchType,
	"strategic": types.StrategicMergePatchType,
}

type patchFlagpole struct {
	Namespace string
	Output    string
	Prefix    string
	Filenames []string
	Type      string
	Patch     string
	PatchFile string
	DryRun    string
	Validate  bool
}

func newCtlPatchCommand() *cobra.Command {
	flags := &patchFlagpole{}

	cmd := &cobra.Command{
		Use:                   "patch (-f FILENAME | TYPE NAME | TYPE/NAME) [-p PATCH|--patch-file FILE]",
		DisableFlagsInUseLine: true,
		Short:                 "Update fields of a resource of k8s in etcd",
		Long: `Update fields of a resource using strategic merge patch, a JSON merge patch, or a JSON patch.

JSON and YAML formats are accepted.

Note: Strategic merge patch is not supported for custom resources.`,
		Example: `  # Partially update a node using a strategic merge patch, specifying the patch as JSON
  kectl patch node k8s-node-1 -p '{"spec":{"unschedulable":true}}'

  # Partially update a node identified by the type and name specified in "node.json"
  kectl patch -f node.json -p '{"spec":{"unschedulable":true}}'

  # Update a container's image using a JSON patch with positional arrays
  kectl patch pod/valid-pod --type=json -p='[{"op":"replace","path":"/spec/containers/0/image","value":"new image"}]'

  # Update a custom resource using a JSON merge patch
  kectl patch foos.example.com my-foo --type=merge -p '{"spec":{"size":2}}'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			etcdclient, err := clientFromCmd(cmd)
			if err != nil {
				return err
			}
			return patchCommand(cmd.Context(), etcdclient, flags, args)
		},
	}

	cmd.Flags().StringVarP(&flags.Output, "output", "o", "key", "output format. One of: (json, yaml, key, none).")
	cmd.Flags().StringVarP(&flags.Namespace, "namespace", "n", "", "namespace of resource")
	cmd.Flags().StringVar(&flags.Prefix, "prefix", "/registry", "prefix to prepend to the resource")
	cmd.Flags().StringSliceVarP(&flags.Filenames, "filename", "f", nil, "files identifying the resource to update, - for stdin")
	cmd.Flags().StringVar(&flags.Type, "type", "strategic", "the type of patch being provided; one of [json merge strategic]")
	cmd.Flags().StringVarP(&flags.Patch, "patch", "p", "", "the patch to be applied to the resource")
	cmd.Flags().StringVar(&flags.PatchFile, "patch-file", "", "a file containing a patch to be applied to the resource")
	cmd.Flags().StringVar(&flags.DryRun, "dry-run", "none", `must be "none" or "client". If client, only print the object that would be stored, without storing it`)
	cmd.Flags().BoolVar(&flags.Validate, "validate", true, "validate custom resources against their custom resource definition")

	return cmd
}

func patchCommand(ctx context.Context, etcdclient client.Client, flags *patchFlagpole, args []string) error {
	patchType, ok := patchTypes[strings.ToLower(flags.Type)]
	if !ok {
		return fmt.Errorf("--type must be one of [json merge strategic], not %q", flags.Type)
	}
	dryRun, err := parseDryRun(flags.DryRun)
	if err != nil {
		return err
	}
	patchData, err := readPatch(flags)
	if err != nil {
		return err
	}
	p, err := printer.NewPrinter(os.Stdout, flags.Output)
	if err != nil {
		return err
	}

	customResources := customresource.NewCache(etcdclient, flags.Prefix)
	targets, err := resolveTargets(ctx, customResources, flags.Filenames, args, flags.Namespace)
	if err != nil {
		return err
	}

	s := newStore(etcdclient, customResources, p, flags.Prefix, flags.Validate)
	s.dryRun = dryRun

	// Like kubectl, go on with the other objects if one fails.
	var errs []error
	for _, t := range targets {
		err := s.update(ctx, t.GroupResource, t.name, t.namespace, func(old *unstructured.Unstructured) (*unstructured.Unstructured, error) {
			if old == nil {
				return nil, errNotFound
			}
			original, err := old.MarshalJSON()
			if err != nil {
				return nil, err
			}
			return applyPatch(patchType, old.GroupVersionKind(), original, patchData)
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s %q: %w", t.GroupResource, t.name, err))
		}
	}
	return errors.Join(errs...)
}

// parseDryRun reports whether nothing is to be stored.
func parseDryRun(value string) (bool, error) {
	switch value {
	case "", "none":
		return false, nil
	case "client":
		return true, nil
	case "server":
		return false, errors.New(`--dry-run=server is not supported, as there is no server involved, use --dry-run=client`)
	default:
		return false, fmt.Errorf(`invalid dry-run value (%v). Must be "none" or "client"`, value)
	}
}

func applyPatch(patchType types.PatchType, gvk schema.GroupVersionKind, original, patchData []byte) (*unstructured.Unstructured, error) {
	modified, err := patch.Apply(scheme.Scheme, patchType, gvk, original, patchData)
	if err != nil {
		return nil, err
	}
	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON(modified); err != nil {
		return nil, fmt.Errorf("the patched object is invalid: %w", err)
	}
	// The object has to stay decodable as what it is stored as.
	if obj.GroupVersionKind() != gvk {
		return nil, fmt.Errorf("the apiVersion and kind can not be patched")
	}
	return obj, nil
}

// readPatch returns the JSON of the patch.
func readPatch(flags *patchFlagpole) ([]byte, error) {
	data := []byte(flags.Patch)
	switch {
	case flags.Patch != "" && flags.PatchFile != "":
		return nil, errors.New("cannot specify --patch and --patch-file together")
	case flags.Patch == "" && flags.PatchFile == "":
		return nil, errors.New("must specify --patch or --patch-file containing the contents of the patch")
	case flags.PatchFile != "":
		var err error
		data, err = os.ReadFile(flags.PatchFile)
		if err != nil {
			return nil, fmt.Errorf("unable to read patch file: %w", err)
		}
	}
	data, err := yaml.YAMLToJSON(data)
	if err != nil {
		return nil, fmt.Errorf("unable to parse the patch: %w", err)
	}
	if string(data) == "null" {
		return nil, errors.New("the patch must not be empty")
	}
	return data, nil
}
