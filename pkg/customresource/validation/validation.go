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

// Package validation validates custom resources against their CustomResourceDefinition.
package validation

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/listtype"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/objectmeta"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
)

var codecs = func() serializer.CodecFactory {
	scheme := runtime.NewScheme()
	install.Install(scheme)
	return serializer.NewCodecFactory(scheme)
}()

// Validator validates the custom resources of a CustomResourceDefinition.
type Validator struct {
	crd      *apiextensions.CustomResourceDefinition
	versions map[string]*versionValidator
}

type versionValidator struct {
	schema     validation.SchemaValidator
	structural *structuralschema.Structural
	cel        *cel.Validator
	prune      bool
}

// NewValidator creates a Validator from the JSON of a CustomResourceDefinition.
func NewValidator(definition []byte) (*Validator, error) {
	crd := &apiextensions.CustomResourceDefinition{}
	if err := runtime.DecodeInto(codecs.UniversalDecoder(apiextensions.SchemeGroupVersion), definition, crd); err != nil {
		return nil, fmt.Errorf("failed to decode custom resource definition: %w", err)
	}
	return &Validator{crd: crd, versions: map[string]*versionValidator{}}, nil
}

func (v *Validator) version(name string) (*versionValidator, error) {
	if vv, ok := v.versions[name]; ok {
		return vv, nil
	}

	if !slices.ContainsFunc(v.crd.Spec.Versions, func(version apiextensions.CustomResourceDefinitionVersion) bool {
		return version.Name == name
	}) {
		return nil, fmt.Errorf("version %q is not defined by %s", name, v.crd.Name)
	}

	vv := &versionValidator{}
	crv, err := apiextensions.GetSchemaForVersion(v.crd, name)
	if err != nil {
		return nil, err
	}
	if crv != nil && crv.OpenAPIV3Schema != nil {
		vv.schema, _, err = validation.NewSchemaValidator(crv.OpenAPIV3Schema)
		if err != nil {
			return nil, fmt.Errorf("invalid schema of %s: %w", v.crd.Name, err)
		}
		// Definitions created with v1beta1 can have a schema that is not structural,
		// which only supports the validation above.
		if s, err := structuralschema.NewStructural(crv.OpenAPIV3Schema); err == nil {
			vv.structural = s
			vv.cel = cel.NewValidator(s, true, celconfig.PerCallLimit)
			vv.prune = v.crd.Spec.PreserveUnknownFields == nil || !*v.crd.Spec.PreserveUnknownFields
		}
	}
	v.versions[name] = vv
	return vv, nil
}

// Validate validates the object like kube-apiserver does on creation, without changing it.
// Fields that are not part of the schema are errors, unless they are already in old, which can be nil.
//
// The rules that compare with the previous object are not checked,
// as changing what is immutable is a purpose of accessing etcd directly.
func (v *Validator) Validate(ctx context.Context, obj, old *unstructured.Unstructured) error {
	vv, err := v.version(obj.GroupVersionKind().Version)
	if err != nil {
		return err
	}

	var errs field.ErrorList
	meta, found, err := objectmeta.GetObjectMeta(obj.Object, false)
	switch {
	case err != nil:
		errs = append(errs, field.Invalid(field.NewPath("metadata"), "", err.Error()))
	case !found:
		errs = append(errs, field.Required(field.NewPath("metadata"), ""))
	default:
		namespaced := v.crd.Spec.Scope == apiextensions.NamespaceScoped
		errs = append(errs, apivalidation.ValidateObjectMeta(meta, namespaced, apivalidation.NameIsDNSSubdomain, field.NewPath("metadata"))...)
	}

	content := obj.DeepCopy().Object
	if vv.structural != nil {
		if vv.prune {
			var known []string
			if old != nil {
				known = unknownFields(old.DeepCopy().Object, vv.structural)
			}
			for _, path := range unknownFields(content, vv.structural) {
				if !slices.Contains(known, path) {
					errs = append(errs, field.Forbidden(field.NewPath(path), "unknown field"))
				}
			}
		}
		// The defaults are not part of what is stored in etcd, but are applied when it is read.
		defaulting.PruneNonNullableNullsWithoutDefaults(content, vv.structural)
		defaulting.Default(content, vv.structural)
	}

	var schemaErrs field.ErrorList
	if vv.schema != nil {
		schemaErrs = append(schemaErrs, validation.ValidateCustomResource(nil, content, vv.schema)...)
	}
	if vv.structural != nil {
		schemaErrs = append(schemaErrs, objectmeta.Validate(ctx, nil, content, vv.structural, false)...)
		schemaErrs = append(schemaErrs, listtype.ValidateListSetsAndMaps(nil, vv.structural, content)...)
		// The rules rely on the types being right.
		if vv.cel != nil && len(schemaErrs) == 0 {
			celErrs, _ := vv.cel.Validate(ctx, nil, vv.structural, content, nil, celconfig.RuntimeCELCostBudget)
			schemaErrs = append(schemaErrs, celErrs...)
		}
	}
	return append(errs, schemaErrs...).ToAggregate()
}

// unknownFields removes the fields that are not part of the schema and returns their paths.
func unknownFields(content map[string]any, s *structuralschema.Structural) []string {
	return pruning.PruneWithOptions(content, s, true, structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true})
}
