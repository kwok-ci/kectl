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

// Package customresource looks up custom resources from the CustomResourceDefinitions stored in etcd.
package customresource

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/kwok-ci/kectl/pkg/client"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	definitionGroup = "apiextensions.k8s.io"
	definitionKind  = "CustomResourceDefinition"
)

// definition is the part of a CustomResourceDefinition needed to locate its objects.
// It is the same in all versions of the CustomResourceDefinition.
type definition struct {
	Spec struct {
		Group string `json:"group"`
		Scope string `json:"scope"`
		Names struct {
			Plural     string   `json:"plural"`
			Singular   string   `json:"singular"`
			Kind       string   `json:"kind"`
			ShortNames []string `json:"shortNames"`
		} `json:"names"`
	} `json:"spec"`
}

// Resource is a custom resource.
type Resource struct {
	schema.GroupResource
	Kind       string
	Namespaced bool
	// Definition is the JSON of the CustomResourceDefinition.
	Definition []byte

	singular   string
	shortNames []string
}

// Registry holds the known custom resources.
// The definitions stored in etcd are only read once they are needed.
type Registry struct {
	client    client.Client
	prefix    string
	loaded    bool
	resources map[schema.GroupResource]*Resource
}

// NewRegistry creates a Registry of the custom resources defined under the prefix.
func NewRegistry(c client.Client, prefix string) *Registry {
	return &Registry{
		client:    c,
		prefix:    prefix,
		resources: map[schema.GroupResource]*Resource{},
	}
}

// IsDefinition reports whether the kind is CustomResourceDefinition.
func IsDefinition(gk schema.GroupKind) bool {
	return gk.Group == definitionGroup && gk.Kind == definitionKind
}

// Add adds the custom resource defined by the JSON of a CustomResourceDefinition.
func (r *Registry) Add(data []byte) error {
	res, err := parse(data)
	if err != nil {
		return err
	}
	r.resources[res.GroupResource] = res
	return nil
}

func parse(data []byte) (*Resource, error) {
	var d definition
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("failed to decode custom resource definition: %w", err)
	}
	names := d.Spec.Names
	if d.Spec.Group == "" || names.Plural == "" || names.Kind == "" {
		return nil, fmt.Errorf("incomplete custom resource definition")
	}
	return &Resource{
		GroupResource: schema.GroupResource{Group: d.Spec.Group, Resource: names.Plural},
		Kind:          names.Kind,
		Namespaced:    d.Spec.Scope == "Namespaced",
		Definition:    data,
		singular:      names.Singular,
		shortNames:    names.ShortNames,
	}, nil
}

func (r *Registry) load(ctx context.Context) error {
	if r.loaded {
		return nil
	}
	_, err := r.client.Get(ctx, r.prefix,
		client.WithGR(schema.GroupResource{Group: definitionGroup, Resource: "customresourcedefinitions"}),
		client.WithResponse(func(kv *client.KeyValue) error {
			res, err := parse(kv.Value)
			if err != nil {
				return fmt.Errorf("%s: %w", kv.Key, err)
			}
			// What has been added explicitly is more recent.
			if _, ok := r.resources[res.GroupResource]; !ok {
				r.resources[res.GroupResource] = res
			}
			return nil
		}),
	)
	if err != nil {
		return fmt.Errorf("failed to get custom resource definitions: %w", err)
	}
	r.loaded = true
	return nil
}

// Find returns the custom resource with the given plural, singular, kind or short name,
// or nil if there is none. The group may be omitted if the name is unambiguous.
func (r *Registry) Find(ctx context.Context, gr schema.GroupResource) (*Resource, error) {
	if err := r.load(ctx); err != nil {
		return nil, err
	}

	name := strings.ToLower(gr.Resource)
	var byName, byShortName []*Resource
	for _, res := range r.resources {
		if gr.Group != "" && gr.Group != res.Group {
			continue
		}
		switch {
		case name == res.Resource, name == res.singular, name == strings.ToLower(res.Kind):
			byName = append(byName, res)
		case slices.Contains(res.shortNames, name):
			byShortName = append(byShortName, res)
		}
	}

	found := byName
	if len(found) == 0 {
		found = byShortName
	}
	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		return found[0], nil
	}

	candidates := make([]string, 0, len(found))
	for _, res := range found {
		candidates = append(candidates, res.String())
	}
	slices.Sort(candidates)
	return nil, fmt.Errorf("resource %q is ambiguous, use one of: %s", gr, strings.Join(candidates, ", "))
}

// FindKind returns the custom resource of the given kind, or nil if there is none.
func (r *Registry) FindKind(ctx context.Context, gk schema.GroupKind) (*Resource, error) {
	find := func() *Resource {
		for _, res := range r.resources {
			if res.Group == gk.Group && res.Kind == gk.Kind {
				return res
			}
		}
		return nil
	}
	if res := find(); res != nil {
		return res, nil
	}
	if err := r.load(ctx); err != nil {
		return nil, err
	}
	return find(), nil
}
