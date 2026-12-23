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

	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/customresource/validation"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// customResourceValidator validates custom resources before they are stored.
type customResourceValidator struct {
	validators map[schema.GroupResource]*validation.Validator
	warned     map[schema.GroupKind]bool
}

func newCustomResourceValidator() *customResourceValidator {
	return &customResourceValidator{
		validators: map[schema.GroupResource]*validation.Validator{},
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

	validator := v.validators[custom.GroupResource]
	if validator == nil {
		var err error
		validator, err = validation.NewValidator(custom.Definition)
		if err != nil {
			return err
		}
		v.validators[custom.GroupResource] = validator
	}
	if err := validator.Validate(ctx, obj, old); err != nil {
		return fmt.Errorf("%s %q is invalid, use --validate=false to store it anyway: %w", gk, obj.GetName(), err)
	}
	return nil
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
