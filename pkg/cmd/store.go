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
	"slices"
	"time"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/customresource/validation"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/uuid"
)

// customResourceValidator validates custom resources before they are stored.
type customResourceValidator struct {
	// validators are kept per resource read from etcd, so that a changed definition gets a new one.
	validators map[*customresource.Resource]*validation.Validator
	warned     map[schema.GroupKind]bool
}

func newCustomResourceValidator() *customResourceValidator {
	return &customResourceValidator{
		validators: map[*customresource.Resource]*validation.Validator{},
		warned:     map[schema.GroupKind]bool{},
	}
}

// validate validates the object if it is a custom resource.
// custom is nil if there is no definition of it, old is nil if there is no previous object.
func (v *customResourceValidator) validate(ctx context.Context, custom *customresource.Resource, obj, old *unstructured.Unstructured) error {
	gk := obj.GroupVersionKind().GroupKind()
	if custom == nil {
		if scheme.IsCustomGroup(gk.Group) && !v.warned[gk] {
			v.warned[gk] = true
			fmt.Fprintf(os.Stderr, "warning: %s is not validated, as it has no custom resource definition\n", gk)
		}
		return nil
	}

	validator := v.validators[custom]
	if validator == nil {
		var err error
		validator, err = validation.NewValidator(custom.Definition)
		if err != nil {
			return err
		}
		v.validators[custom] = validator
	}
	if err := validator.Validate(ctx, obj, old); err != nil {
		return fmt.Errorf("%s %q is invalid, use --validate=false to store it anyway: %w", gk, obj.GetName(), err)
	}
	return nil
}

var errNotFound = errors.New("resource not found")

// maxUpdateAttempts is how often an update is tried if the object is changed at the same time.
const maxUpdateAttempts = 5

// store updates single objects.
type store struct {
	client          client.Client
	customResources *customresource.Cache
	validator       *customResourceValidator
	printer         printer.Printer
	prefix          string
	// dryRun prints the objects instead of storing them.
	dryRun bool
}

func newStore(c client.Client, customResources *customresource.Cache, p printer.Printer, prefix string, validate bool) *store {
	s := &store{
		client:          c,
		customResources: customResources,
		printer:         p,
		prefix:          prefix,
	}
	if validate {
		s.validator = newCustomResourceValidator()
	}
	return s
}

// update stores the object that change returns for the stored one, which is nil if there is none.
// It is called again if the object is modified by others in the meantime, so it must not change its input.
func (s *store) update(ctx context.Context, gr schema.GroupResource, name, namespace string, change func(old *unstructured.Unstructured) (*unstructured.Unstructured, error)) error {
	var err error
	for range maxUpdateAttempts {
		err = s.tryUpdate(ctx, gr, name, namespace, change)
		if !errors.Is(err, client.ErrConflict) {
			break
		}
	}
	return err
}

func (s *store) tryUpdate(ctx context.Context, gr schema.GroupResource, name, namespace string, change func(old *unstructured.Unstructured) (*unstructured.Unstructured, error)) error {
	target := []client.OpOption{
		client.WithName(name, namespace),
		client.WithGR(gr),
	}

	// The revision of an object that does not exist is 0.
	stored := &client.KeyValue{}
	_, err := s.client.Get(ctx, s.prefix, append(slices.Clone(target),
		client.WithResponse(func(kv *client.KeyValue) error {
			stored = kv
			return nil
		}),
	)...)
	if err != nil {
		return err
	}

	var mediaType string
	var old *unstructured.Unstructured
	if stored.Key == nil {
		mediaType, err = client.MediaTypeFromGR(gr)
		if err != nil {
			return err
		}
	} else {
		mediaType, err = encoding.DetectMediaType(stored.Value)
		if err != nil {
			return err
		}
		_, data, err := encoding.Convert(scheme.Codecs, mediaType, encoding.JSONMediaType, stored.Value)
		if err != nil {
			return err
		}
		old = &unstructured.Unstructured{}
		if err := old.UnmarshalJSON(data); err != nil {
			return err
		}
	}

	obj, err := change(old.DeepCopy())
	if err != nil {
		return err
	}
	if obj.GetName() != name || obj.GetNamespace() != namespace {
		return fmt.Errorf("the name and namespace can not be changed")
	}
	if old != nil && equality.Semantic.DeepEqual(obj.Object, old.Object) {
		return s.printer.Print(stored)
	}

	gk := obj.GroupVersionKind().GroupKind()
	if s.validator != nil {
		var custom *customresource.Resource
		if scheme.IsCustomGroup(gk.Group) {
			custom, err = s.customResources.FindKind(ctx, gk)
			if err != nil {
				return err
			}
		}
		if err := s.validator.validate(ctx, custom, obj, old); err != nil {
			return err
		}
	}

	data, err := encodeForStorage(obj, mediaType)
	if err != nil {
		return err
	}
	if s.dryRun {
		return s.printer.Print(&client.KeyValue{Key: stored.Key, Value: data})
	}
	err = s.client.Put(ctx, s.prefix, data, append(slices.Clone(target),
		client.WithModRevision(stored.ModRevision),
		client.WithResponse(s.printer.Print),
	)...)
	if err != nil {
		return err
	}
	if customresource.IsDefinition(gk) {
		s.customResources.Invalidate()
	}
	return nil
}

// setCreationMetadata sets what kube-apiserver sets on creation, unless it is already set.
func setCreationMetadata(obj *unstructured.Unstructured, now time.Time) {
	if t := obj.GetCreationTimestamp(); t.IsZero() {
		obj.SetCreationTimestamp(metav1.Time{Time: now})
	}
	if obj.GetUID() == "" {
		obj.SetUID(uuid.NewUUID())
	}
}

// encodeForStorage returns the object as it is stored in etcd.
func encodeForStorage(obj *unstructured.Unstructured, mediaType string) ([]byte, error) {
	obj.SetResourceVersion("")
	obj.SetSelfLink("")

	data, err := obj.MarshalJSON()
	if err != nil {
		return nil, err
	}
	_, data, err = encoding.Convert(scheme.Codecs, encoding.JSONMediaType, mediaType, data)
	return data, err
}
