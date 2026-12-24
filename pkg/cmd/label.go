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
	"os"
	"strings"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

type labelFlagpole struct {
	Namespace string
	Output    string
	Prefix    string
	Overwrite bool
	Validate  bool
}

// metadataMap is a map in the metadata of objects that can be changed by key.
type metadataMap struct {
	name          string
	get           func(obj *unstructured.Unstructured) map[string]string
	set           func(obj *unstructured.Unstructured, values map[string]string)
	validateKey   func(key string) []string
	validateValue func(value string) []string
}

var (
	labels = metadataMap{
		name:          "label",
		get:           (*unstructured.Unstructured).GetLabels,
		set:           (*unstructured.Unstructured).SetLabels,
		validateKey:   validation.IsQualifiedName,
		validateValue: validation.IsValidLabelValue,
	}
	annotations = metadataMap{
		name: "annotation",
		get:  (*unstructured.Unstructured).GetAnnotations,
		set:  (*unstructured.Unstructured).SetAnnotations,
		// Unlike for labels, the case does not matter.
		validateKey:   func(key string) []string { return validation.IsQualifiedName(strings.ToLower(key)) },
		validateValue: func(string) []string { return nil },
	}
)

func newCtlLabelCommand() *cobra.Command {
	return newMetadataCommand("label", "Updates the labels of the resource of k8s in etcd", labels)
}

func newCtlAnnotateCommand() *cobra.Command {
	return newMetadataCommand("annotate", "Updates the annotations of the resource of k8s in etcd", annotations)
}

func newMetadataCommand(use, short string, m metadataMap) *cobra.Command {
	flags := &labelFlagpole{}

	cmd := &cobra.Command{
		Args:  cobra.MinimumNArgs(3),
		Use:   use + " [resource] [name] [key=value | key-]...",
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			etcdclient, err := clientFromCmd(cmd)
			if err != nil {
				return err
			}
			err = metadataCommand(cmd.Context(), etcdclient, flags, m, args)
			if err != nil {
				return fmt.Errorf("%v: %w", args, err)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&flags.Output, "output", "o", "key", "output format. One of: (json, yaml, key, none).")
	cmd.Flags().StringVarP(&flags.Namespace, "namespace", "n", "", "namespace of resource")
	cmd.Flags().StringVar(&flags.Prefix, "prefix", "/registry", "prefix to prepend to the resource")
	cmd.Flags().BoolVar(&flags.Overwrite, "overwrite", false, "allow to change the value of existing keys")
	cmd.Flags().BoolVar(&flags.Validate, "validate", true, "validate custom resources against their custom resource definition")

	return cmd
}

func metadataCommand(ctx context.Context, etcdclient client.Client, flags *labelFlagpole, m metadataMap, args []string) error {
	name := args[1]
	if name == "" {
		return fmt.Errorf("resource name must not be empty")
	}
	set, remove, err := m.parse(args[2:])
	if err != nil {
		return err
	}
	p, err := printer.NewPrinter(os.Stdout, flags.Output)
	if err != nil {
		return err
	}

	customResources := customresource.NewCache(etcdclient, flags.Prefix)
	gr, namespace, err := resolveResource(ctx, customResources, args[0], flags.Namespace, false)
	if err != nil {
		return err
	}

	return newStore(etcdclient, customResources, p, flags.Prefix, flags.Validate).update(ctx, gr, name, namespace, func(old *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		if old == nil {
			return nil, errNotFound
		}
		values := m.get(old)
		if values == nil {
			values = map[string]string{}
		}
		for key, value := range set {
			if current, ok := values[key]; ok && current != value && !flags.Overwrite {
				return nil, fmt.Errorf("%s %q already has the value %q, use --overwrite to change it", m.name, key, current)
			}
			values[key] = value
		}
		for key := range remove {
			delete(values, key)
		}
		if len(values) == 0 {
			values = nil
		}
		m.set(old, values)
		return old, nil
	})
}

// parse returns the values to set and the keys to remove.
func (m metadataMap) parse(args []string) (set map[string]string, remove map[string]bool, err error) {
	set, remove = map[string]string{}, map[string]bool{}
	for _, arg := range args {
		key, value, isSet := strings.Cut(arg, "=")
		if !isSet {
			var ok bool
			key, ok = strings.CutSuffix(arg, "-")
			if !ok {
				return nil, nil, fmt.Errorf("invalid %s %q, want key=value or key-", m.name, arg)
			}
		}
		if msgs := m.validateKey(key); len(msgs) != 0 {
			return nil, nil, fmt.Errorf("invalid %s key %q: %s", m.name, key, strings.Join(msgs, "; "))
		}
		if isSet {
			if msgs := m.validateValue(value); len(msgs) != 0 {
				return nil, nil, fmt.Errorf("invalid %s value %q: %s", m.name, value, strings.Join(msgs, "; "))
			}
			set[key] = value
		} else {
			remove[key] = true
		}
		if _, ok := set[key]; ok && remove[key] {
			return nil, nil, fmt.Errorf("can not both set and remove %s %q", m.name, key)
		}
	}
	return set, remove, nil
}
