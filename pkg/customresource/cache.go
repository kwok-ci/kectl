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

// Package customresource provides access to the custom resources defined in etcd.
package customresource

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/kwok-ci/kectl/pkg/client"
	apiextensionsv1 "k8s.io/apiextensions-api/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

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

// Cache reads CustomResourceDefinitions from etcd when they are asked for, and keeps them.
// A single definition is read if its name can be told, otherwise all of them.
type Cache struct {
	client    client.Client
	prefix    string
	resources map[schema.GroupResource]*Resource
	// complete means that resources holds all definitions.
	complete bool
}

// NewCache creates a Cache of the CustomResourceDefinitions stored under the prefix.
func NewCache(c client.Client, prefix string) *Cache {
	return &Cache{
		client:    c,
		prefix:    prefix,
		resources: map[schema.GroupResource]*Resource{},
	}
}

// IsDefinition reports whether the kind is CustomResourceDefinition.
func IsDefinition(gk schema.GroupKind) bool {
	return gk == apiextensionsv1.Kind("CustomResourceDefinition")
}

// Invalidate drops what has been read. It has to be called after a definition is changed.
func (c *Cache) Invalidate() {
	clear(c.resources)
	c.complete = false
}

// Find returns the custom resource with the given plural, singular, kind or short name,
// or nil if there is none. The group may be omitted if the name is unambiguous.
func (c *Cache) Find(ctx context.Context, gr schema.GroupResource) (*Resource, error) {
	gr.Resource = strings.ToLower(gr.Resource)
	if gr.Group != "" {
		if res, err := c.get(ctx, gr); res != nil || err != nil {
			return res, err
		}
	}
	if err := c.list(ctx); err != nil {
		return nil, err
	}

	var byName, byShortName []*Resource
	for _, res := range c.resources {
		if gr.Group != "" && gr.Group != res.Group {
			continue
		}
		switch {
		case gr.Resource == res.Resource, gr.Resource == res.singular, gr.Resource == strings.ToLower(res.Kind):
			byName = append(byName, res)
		case slices.Contains(res.shortNames, gr.Resource):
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
func (c *Cache) FindKind(ctx context.Context, gk schema.GroupKind) (*Resource, error) {
	find := func() *Resource {
		for _, res := range c.resources {
			if res.Group == gk.Group && res.Kind == gk.Kind {
				return res
			}
		}
		return nil
	}
	if res := find(); res != nil {
		return res, nil
	}

	// Most plurals are regular, which saves reading all definitions.
	guess, _ := meta.UnsafeGuessKindToResource(gk.WithVersion(""))
	if res, err := c.get(ctx, guess.GroupResource()); err != nil || (res != nil && res.Kind == gk.Kind) {
		return res, err
	}
	if err := c.list(ctx); err != nil {
		return nil, err
	}
	return find(), nil
}

// get returns the custom resource with the given plural, or nil if there is none.
func (c *Cache) get(ctx context.Context, gr schema.GroupResource) (*Resource, error) {
	if res := c.resources[gr]; res != nil || c.complete {
		return res, nil
	}
	// The name of a definition is always <plural>.<group>.
	if err := c.read(ctx, client.WithName(gr.String(), "")); err != nil {
		return nil, err
	}
	return c.resources[gr], nil
}

// list reads all definitions.
func (c *Cache) list(ctx context.Context) error {
	if c.complete {
		return nil
	}
	if err := c.read(ctx); err != nil {
		return err
	}
	c.complete = true
	return nil
}

func (c *Cache) read(ctx context.Context, opts ...client.OpOption) error {
	_, err := c.client.Get(ctx, c.prefix, append(opts,
		client.WithGR(apiextensionsv1.Resource("customresourcedefinitions")),
		client.WithResponse(func(kv *client.KeyValue) error {
			res, err := parse(kv.Value)
			if err != nil {
				return fmt.Errorf("%s: %w", kv.Key, err)
			}
			c.resources[res.GroupResource] = res
			return nil
		}),
	)...)
	if err != nil {
		return fmt.Errorf("failed to get custom resource definitions: %w", err)
	}
	return nil
}

// parse returns the custom resource defined by the JSON of a CustomResourceDefinition.
func parse(data []byte) (*Resource, error) {
	// The fields used here are the same in v1beta1, which older clusters store.
	var crd apiextensionsv1.CustomResourceDefinition
	if err := json.Unmarshal(data, &crd); err != nil {
		return nil, fmt.Errorf("failed to decode custom resource definition: %w", err)
	}
	names := crd.Spec.Names
	if crd.Spec.Group == "" || names.Plural == "" || names.Kind == "" {
		return nil, fmt.Errorf("incomplete custom resource definition")
	}
	return &Resource{
		GroupResource: schema.GroupResource{Group: crd.Spec.Group, Resource: names.Plural},
		Kind:          names.Kind,
		Namespaced:    crd.Spec.Scope == apiextensionsv1.NamespaceScoped,
		Definition:    data,
		singular:      names.Singular,
		shortNames:    names.ShortNames,
	}, nil
}
