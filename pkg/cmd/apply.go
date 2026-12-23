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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/jsonmergepatch"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
)

type applyFlagpole struct {
	Namespace string
	Output    string
	Prefix    string
	Filenames []string
	Validate  bool
}

// applyFunc returns what to store for the object of the input. old is nil if it is not stored yet.
type applyFunc func(obj, old *unstructured.Unstructured) (*unstructured.Unstructured, error)

func newCtlApplyCommand() *cobra.Command {
	return newFilesCommand("apply", "Applies the resources of files to k8s in etcd, creating those that do not exist", applyObject)
}

func newCtlCreateCommand() *cobra.Command {
	return newFilesCommand("create", "Creates the resources of files in etcd, fails if they already exist", createObject)
}

func newCtlReplaceCommand() *cobra.Command {
	return newFilesCommand("replace", "Replaces the resources in etcd by those of files, fails if they do not exist", replaceObject)
}

func newFilesCommand(use, short string, fn applyFunc) *cobra.Command {
	flags := &applyFlagpole{}

	cmd := &cobra.Command{
		Args:  cobra.NoArgs,
		Use:   use + " -f [file]",
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			etcdclient, err := clientFromCmd(cmd)
			if err != nil {
				return err
			}
			return applyCommand(cmd.Context(), etcdclient, flags, fn)
		},
	}

	cmd.Flags().StringVarP(&flags.Output, "output", "o", "key", "output format. One of: (json, yaml, key, none).")
	cmd.Flags().StringVarP(&flags.Namespace, "namespace", "n", "", "namespace of the resources that do not specify one")
	cmd.Flags().StringVar(&flags.Prefix, "prefix", "/registry", "prefix to prepend to the resource")
	cmd.Flags().StringSliceVarP(&flags.Filenames, "filename", "f", nil, "path of the files with the resources, - for stdin")
	cmd.Flags().BoolVar(&flags.Validate, "validate", true, "validate custom resources against their custom resource definition")
	_ = cmd.MarkFlagRequired("filename")

	return cmd
}

func applyCommand(ctx context.Context, etcdclient client.Client, flags *applyFlagpole, fn applyFunc) error {
	p, err := printer.NewPrinter(os.Stdout, flags.Output)
	if err != nil {
		return err
	}

	readers := make([]io.Reader, 0, 2*len(flags.Filenames))
	for _, name := range flags.Filenames {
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

	registry := customresource.NewRegistry(etcdclient, flags.Prefix)
	s := newStore(etcdclient, registry, p, flags.Prefix, flags.Validate)

	return visitResources(ctx, registry, io.MultiReader(readers...), func(obj *unstructured.Unstructured, custom *customresource.Resource) error {
		kind, name := obj.GetKind(), obj.GetName()
		if name == "" {
			return fmt.Errorf("%s: resource name must not be empty", kind)
		}
		gr := setTarget(obj, custom, flags.Namespace)
		if ns := obj.GetNamespace(); flags.Namespace != "" && ns != "" && ns != flags.Namespace {
			return fmt.Errorf("%s %q: the namespace %q does not match the namespace %q that is asked for", kind, name, ns, flags.Namespace)
		}
		cleanInput(obj)

		err := s.update(ctx, gr, name, obj.GetNamespace(), func(old *unstructured.Unstructured) (*unstructured.Unstructured, error) {
			return fn(obj.DeepCopy(), old)
		})
		if err != nil {
			return fmt.Errorf("%s %q: %w", kind, name, err)
		}
		return nil
	})
}

// cleanInput removes the metadata that is not meant to be stored.
func cleanInput(obj *unstructured.Unstructured) {
	obj.SetResourceVersion("")
	obj.SetSelfLink("")
	// Generated manifests often have a null timestamp, which would remove the existing one.
	if t := obj.GetCreationTimestamp(); t.IsZero() {
		unstructured.RemoveNestedField(obj.Object, "metadata", "creationTimestamp")
	}
}

func createObject(obj, old *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	if old != nil {
		return nil, errors.New("resource already exists")
	}
	setCreationMetadata(obj, time.Now())
	return obj, nil
}

func replaceObject(obj, old *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	if old == nil {
		return nil, errNotFound
	}
	keepCreationMetadata(obj, old)
	// The status is not part of a manifest.
	if _, ok := obj.Object["status"]; !ok {
		if status, ok := old.Object["status"]; ok {
			obj.Object["status"] = status
		}
	}
	return obj, nil
}

// applyObject merges the changes since the object was last applied, like the client-side apply of kubectl.
func applyObject(obj, old *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	if err := setLastApplied(obj); err != nil {
		return nil, err
	}
	if old == nil {
		return createObject(obj, nil)
	}

	gvk := old.GroupVersionKind()
	if gvk != obj.GroupVersionKind() {
		return nil, fmt.Errorf("can not apply %s, as it is stored as %s", obj.GroupVersionKind(), gvk)
	}

	original := []byte(old.GetAnnotations()[corev1.LastAppliedConfigAnnotation])
	modified, err := obj.MarshalJSON()
	if err != nil {
		return nil, err
	}
	current, err := old.MarshalJSON()
	if err != nil {
		return nil, err
	}

	var patchData []byte
	if scheme.Scheme.Recognizes(gvk) {
		typed, err := scheme.Scheme.New(gvk)
		if err != nil {
			return nil, err
		}
		patchMeta, err := strategicpatch.NewPatchMetaFromStruct(typed)
		if err != nil {
			return nil, err
		}
		patchData, err = strategicpatch.CreateThreeWayMergePatch(original, modified, current, patchMeta, true)
		if err != nil {
			return nil, fmt.Errorf("failed to create patch: %w", err)
		}
	} else {
		patchData, err = jsonmergepatch.CreateThreeWayJSONMergePatch(original, modified, current)
		if err != nil {
			return nil, fmt.Errorf("failed to create patch: %w", err)
		}
	}

	merged, err := applyPatch("", gvk, current, patchData)
	if err != nil {
		return nil, err
	}
	keepCreationMetadata(merged, old)
	return merged, nil
}

// setLastApplied records the object in its own annotation, in the format of kubectl.
func setLastApplied(obj *unstructured.Unstructured) error {
	annotations := obj.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	delete(annotations, corev1.LastAppliedConfigAnnotation)
	// kubectl always records the annotations, even if there are none.
	if err := unstructured.SetNestedStringMap(obj.Object, annotations, "metadata", "annotations"); err != nil {
		return err
	}

	data, err := json.Marshal(obj.Object)
	if err != nil {
		return err
	}
	annotations[corev1.LastAppliedConfigAnnotation] = string(data) + "\n"
	obj.SetAnnotations(annotations)
	return nil
}

// keepCreationMetadata keeps the identity of the old object, unless it is changed on purpose.
func keepCreationMetadata(obj, old *unstructured.Unstructured) {
	if t := obj.GetCreationTimestamp(); t.IsZero() {
		obj.SetCreationTimestamp(old.GetCreationTimestamp())
	}
	if obj.GetUID() == "" {
		obj.SetUID(old.GetUID())
	}
}
